/** Transitions for this device's own player.
 *
 * With transitions on, songs are not fetched one by one: connect mixes them
 * into one stream (connect/routes/local_mix.py) and the element plays that
 * as a single long source - an offset stream to the AudioEngine, which
 * reports stream time and reconnects from wherever it had got to. What
 * this adds on top is the timeline, fetched alongside, which says which
 * song plays at which stream time.
 *
 * Every manual change - a seek, a skip, picking a song - starts the mix
 * over (a new `epoch`); songs following each other on their own happen
 * inside the stream. See docs/plans/gapless-and-transitions.md.
 *
 * WebKit gets the run as a live HLS playlist instead (see prefersHls()):
 * the element's clock is stream time there too, from the run's start. */

import { getAudioEngine } from '@/services/audioEngine'
import {
  fadeLocalMix,
  fetchLocalMixTimeline,
  localMixAudioUrl,
  localMixHlsUrl,
  pauseLocalMix,
  resumeLocalMix,
  startLocalMix,
  startLocalPreview,
  stopLocalMix,
  updateLocalMixQueue,
  type LocalMixSong,
  type LocalMixState,
} from '@/services/connect/localMix'
import type { MixTransition } from '@/services/connect/types'
import { calculateReplayGain, needsMeasuring, type ReplayGainSettings } from '@/services/replayGain'
import { prefersHls, type LocalStreamQuality } from '@/services/streamQuality'
import type { Song } from '@/types/library'
import {
  heardAt,
  loadedThrough,
  nextSongAt,
  songFollows,
  songsAfter,
  type MixHeard,
  type MixTimelineEntry,
} from './mixTimeline'
import type { RepeatMode } from './types'
import type { TransitionsPayload } from '@/stores/transitions'

/** How often the timeline is asked for while playing. A song change is
 * rendered ~20s before it is heard, so this only has to be well inside
 * that. */
const TIMELINE_POLL_MS = 2000

/** How many songs past the current one the mix is told about. */
const SONGS_AHEAD = 10

/** A pause longer than this is resumed by starting the mix over from where
 * it stood: connect's decoders hold a connection to the media server each,
 * and one left idle that long may well have been dropped at the far end. */
export const STALE_PAUSE_MS = 120_000

/** The songs a mix should play from the current one on, in play order -
 * repeat-all's wrap included. Repeat-one needs only the current song: the
 * mix loops it by itself. */
export function upcomingSongs(
  queue: readonly Song[],
  currentIndex: number,
  repeatMode: RepeatMode,
  replayGain: ReplayGainSettings,
): LocalMixSong[] {
  if (currentIndex < 0 || currentIndex >= queue.length) return []
  const indices = [currentIndex]
  if (repeatMode !== 'one') {
    for (let step = 1; step <= SONGS_AHEAD; step++) {
      const index = currentIndex + step
      if (index < queue.length) indices.push(index)
      else if (repeatMode === 'all' && queue.length > 1) indices.push(index % queue.length)
      else break
    }
  }
  return indices.map((index) => mixSong(queue[index]!, index, replayGain))
}

/** `song` as connect's mix takes it, at `index` in whatever list it is
 * sent with. */
export function mixSong(song: Song, index: number, replayGain: ReplayGainSettings): LocalMixSong {
  return {
    id: song.id,
    queue_index: index,
    gain: calculateReplayGain(song, replayGain),
    measure: needsMeasuring(song, replayGain),
    duration: song.duration,
    album_id: song.albumId,
    disc: song.discNumber,
    track: song.trackNumber,
    bpm: song.bpm ?? null,
    artist: song.artist,
    title: song.title,
  }
}

function newPlayerId(): string {
  const random = crypto.getRandomValues(new Uint8Array(9))
  return `p${Array.from(random, (b) => b.toString(36).padStart(2, '0')).join('')}`.slice(0, 20)
}

export interface LocalMixStart {
  songs: LocalMixSong[]
  position: number
  repeatMode: RepeatMode
  transitions: TransitionsPayload
  quality: LocalStreamQuality
  autoplay: boolean
}

export class LocalMixPlayer {
  /** This tab's own key for its mix: a session is a login, shared by every
   * device on it, so connect tells tabs apart by this. */
  readonly player = newPlayerId()
  private epoch: string | null = null
  private timeline: MixTimelineEntry[] = []
  private end: number | null = null
  private nextCommitted = false
  private committedSongId: string | null = null
  private nextDue = 0
  private upcoming: MixTransition[] = []
  private pollTimer: ReturnType<typeof setInterval> | null = null
  private startSeq = 0
  /** The start connect is answering, or -1 - see `starting`. */
  private startingSeq = -1
  private pausedAt: number | null = null
  /** The stream time last asked about through heard(): where this tab is. */
  private heardTime = 0
  /** connect no longer has this mix (it was stopped, or connect restarted)
   * while this tab still played it. */
  onLost: (() => void) | null = null

  get active(): boolean {
    return this.epoch !== null
  }

  /** A new run is on its way. The element still plays the old one until
   * it arrives, and that one's song changes are no longer the queue's. */
  get starting(): boolean {
    return this.startingSeq !== -1
  }

  /** Starts a new run of the mix and hands it to the element. False when a
   * newer start or a stop took over while connect was answering. */
  async start(options: LocalMixStart): Promise<boolean> {
    const seq = this.beginStart(options.autoplay)
    const state = await this.endStart(
      seq,
      startLocalMix(this.player, {
        songs: options.songs,
        position: options.position,
        repeat_mode: options.repeatMode,
        transitions: options.transitions,
        // Loaded without playing: connect's clock waits for resume() too.
        paused: !options.autoplay,
      }),
    )
    if (!state) return false
    this.play(state, options.quality, options.autoplay)
    return true
  }

  /** Starts a preview (connect/core/preview.py) from songs[index] and
   * hands it to the element - a run like a mix's, of excerpts. False when
   * a newer start or a stop took over. */
  async startPreview(options: {
    songs: LocalMixSong[]
    index: number
    quality: LocalStreamQuality
  }): Promise<boolean> {
    const seq = this.beginStart(true)
    const state = await this.endStart(
      seq,
      startLocalPreview(this.player, {
        songs: options.songs,
        index: options.index,
      }),
    )
    if (!state) return false
    this.play(state, options.quality, true)
    return true
  }

  private beginStart(autoplay: boolean): number {
    this.pausedAt = autoplay ? null : Date.now()
    this.startingSeq = ++this.startSeq
    return this.startingSeq
  }

  /** What connect answered, or null where a newer start or a stop took over,
   * whose place a failure must not take either. */
  private async endStart(
    seq: number,
    request: Promise<LocalMixState>,
  ): Promise<LocalMixState | null> {
    try {
      const state = await request
      return seq === this.startSeq ? state : null
    } catch (error) {
      if (seq !== this.startSeq) return null
      throw error
    } finally {
      if (this.startingSeq === seq) this.startingSeq = -1
    }
  }

  /** `started` is how connect was asked to start the run; paused or resumed
   * since, it is told once the run is there. */
  private play(state: LocalMixState, quality: LocalStreamQuality, started: boolean): void {
    const autoplay = !this.paused
    this.adopt(state)
    const epoch = state.epoch
    const engine = getAudioEngine()
    // Gain is the mixer's (each song at its own); the element's stays flat.
    if (prefersHls()) {
      const url = localMixHlsUrl(this.player, epoch, quality)
      if (autoplay) engine.play(url, 0, 1, { hls: true, mix: true })
      else engine.load(url, 0, 1, { hls: true, mix: true })
      // A live playlist may start near its live edge; the run plays from
      // its start. The engine holds the seek until the player has media.
      engine.seek(0)
    } else {
      const urlFor = (from: number): string => localMixAudioUrl(this.player, epoch, from, quality)
      if (autoplay) engine.playFrom(urlFor, 0, 1, Number.POSITIVE_INFINITY)
      else engine.loadFrom(urlFor, 0, 1, Number.POSITIVE_INFINITY)
    }
    this.applyEnd()
    if (autoplay === started) this.startPolling()
    else if (autoplay) this.resume()
    else this.pause()
  }

  /** What is heard at stream time `streamTime`. */
  heard(streamTime: number): MixHeard | null {
    this.heardTime = streamTime
    return heardAt(this.timeline, streamTime)
  }

  /** Whether the song after the one last heard is settled in the mix -
   * rendered already, or blending in - so a queue edit can no longer
   * change it. */
  get nextLocked(): boolean {
    return this.active && (this.nextCommitted || songFollows(this.timeline, this.heardTime))
  }

  /** The songs nextLocked holds for, in the order they play - not always the
   * queue's next one: one whose server is away is passed over, and a very
   * short one is rendered whole, so the song after it is settled too. */
  get lockedSongIds(): string[] {
    if (!this.nextLocked) return []
    const rendered = songsAfter(this.timeline, this.heardTime)
    return this.committedSongId === null ? rendered : [...rendered, this.committedSongId]
  }

  /** How the songs around the one last heard blend into the next - see
   * MixTransition. */
  get transitions(): MixTransition[] {
    const passed = ({ at }: MixTransition) => at != null && at <= this.heardTime
    // Read on every tick: only a new list where something has changed.
    if (this.upcoming.some((t) => !!t.passed !== passed(t))) {
      this.upcoming = this.upcoming.map((t) => ({ ...t, passed: passed(t) }))
    }
    return this.upcoming
  }

  /** How far the song last heard is loaded, given the element holds the
   * stream up to `streamEnd` - see mixTimeline.ts's loadedThrough(). */
  loadedThrough(streamEnd: number): number | null {
    return loadedThrough(this.timeline, this.heardTime, streamEnd)
  }

  /** Which mix this tab plays and where in it, for a party's listen-along:
   * connect reads guests the same mix from there (core/party.py). */
  partyState(): { player: string; epoch: string; stream_time: number } | null {
    if (this.epoch === null) return null
    return { player: this.player, epoch: this.epoch, stream_time: this.heardTime }
  }

  /** Has songs[0] fade in within the run instead of starting a new one.
   * False when it cannot. */
  async fadeTo(
    songs: LocalMixSong[],
    repeatMode: RepeatMode,
    transitions: TransitionsPayload,
  ): Promise<boolean> {
    const epoch = this.epoch
    if (epoch === null || songs.length === 0) return false
    const state = await fadeLocalMix(this.player, {
      songs,
      repeat_mode: repeatMode,
      transitions,
      stream_time: this.heardTime,
    })
    if (this.epoch !== epoch || state.epoch !== epoch) return false
    this.adopt(state)
    return state.fading
  }

  /** Seconds until the song after the one last heard takes over. Before it
   * is rendered, connect's estimate. */
  get nextStartsIn(): number {
    const at = nextSongAt(this.timeline, this.heardTime) ?? this.nextDue
    return Math.max(0, at - this.heardTime)
  }

  syncQueue(songs: LocalMixSong[], repeatMode: RepeatMode): void {
    if (!this.active || songs.length === 0) return
    void updateLocalMixQueue(this.player, songs, repeatMode).catch((error) =>
      console.error('[local-mix] Failed to update the queue:', error),
    )
  }

  pause(): void {
    if (!this.active && !this.starting) return
    this.pausedAt = Date.now()
    this.stopPolling()
    // The new run is told once it is there - see play().
    if (this.starting) return
    void pauseLocalMix(this.player).catch(() => {})
  }

  resume(): void {
    if (!this.active && !this.starting) return
    this.pausedAt = null
    if (this.active) this.startPolling()
    if (this.starting) return
    void resumeLocalMix(this.player).catch(() => {})
  }

  /** Whether the mix is paused, or will be once it has started. */
  get paused(): boolean {
    return this.pausedAt !== null
  }

  /** How long the mix has been paused, in ms; 0 while it plays. */
  pausedFor(now = Date.now()): number {
    return this.pausedAt === null ? 0 : now - this.pausedAt
  }

  /** Ends the mix. Also cancels a start still waiting for connect. */
  stop(): void {
    this.startSeq++
    this.startingSeq = -1
    this.stopPolling()
    const wasActive = this.active
    this.epoch = null
    this.timeline = []
    this.end = null
    this.nextCommitted = false
    this.committedSongId = null
    this.upcoming = []
    this.pausedAt = null
    this.heardTime = 0
    if (wasActive) void stopLocalMix(this.player).catch(() => {})
  }

  private adopt(state: LocalMixState): void {
    if (state.epoch !== this.epoch) this.heardTime = 0
    this.epoch = state.epoch
    this.timeline = state.timeline
    this.end = state.end
    this.nextCommitted = state.next_committed
    this.committedSongId = state.committed_song_id ?? null
    this.nextDue = state.next_due
    this.upcoming = state.transitions ?? []
  }

  private applyEnd(): void {
    if (this.end !== null) getAudioEngine().setExpectedDuration(this.end)
  }

  private startPolling(): void {
    this.stopPolling()
    this.pollTimer = setInterval(() => void this.refresh(), TIMELINE_POLL_MS)
  }

  private stopPolling(): void {
    if (this.pollTimer === null) return
    clearInterval(this.pollTimer)
    this.pollTimer = null
  }

  private async refresh(): Promise<void> {
    const epoch = this.epoch
    if (epoch === null) return
    try {
      const state = await fetchLocalMixTimeline(this.player, epoch)
      if (this.epoch !== epoch) return
      this.adopt(state)
      this.applyEnd()
    } catch (error) {
      if (this.epoch !== epoch) return
      const detail = (error as { body?: { detail?: unknown } }).body?.detail
      if (detail === 'No such mix') {
        this.stopPolling()
        this.epoch = null
        this.onLost?.()
      }
    }
  }
}

let instance: LocalMixPlayer | null = null

export function getLocalMix(): LocalMixPlayer {
  if (!instance) {
    instance = new LocalMixPlayer()
    window.addEventListener('pagehide', onPageHide)
  }
  return instance
}

/** A reload is a new tab to connect, with a player id of its own: the old
 * one's mix would otherwise wait out connect's PAUSED_ORPHAN_SECONDS, decoders
 * running - 25 of them after a dozen reloads, 650 MB (measured 2026-12-09).
 * A page kept in the back-forward cache may come back, so it keeps its mix. */
function onPageHide(event: PageTransitionEvent): void {
  if (event.persisted || !instance?.active) return
  void stopLocalMix(instance.player, true).catch(() => {})
}
