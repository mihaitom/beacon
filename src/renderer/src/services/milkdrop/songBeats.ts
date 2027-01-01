/** The playing song's beats for Milkdrop, from connect's analysis of it -
 * the same beats the room lights land on, so picture and lights flash
 * together. A song still being analysed, one without a beat to follow and
 * radio have none, and the preset goes by its own detection then. */

import { getSongAnalysis } from '@/services/connect/lights'
import { analysedSong, playbackClock, type PreviewSong } from '@/services/lights/stagePreview'
import type { BeatNow } from './beatSignal'

// connect takes 1-2 s for a pop song; asked again this often meanwhile.
const ANALYSIS_POLL_MS = 1000
// The reported position corrects itself by less than this; further back is
// a seek.
const STEP_BACK_SECONDS = 0.25
// How long the last hit of the drums coming in still counts as one.
const ENTRY_RINGS_SECONDS = 0.3
// What connect asks of a hush at least, for one too old to say when it began.
const LEAST_HUSH_SECONDS = 12
// No beat heard for this long is a rest. A fill is mostly 2-4 s: of 46 songs
// taken at random each had 5.9 gaps over 2 s, but only 1.7 over 5 s.
const LEAST_REST_SECONDS = 5
// Beats heard for less than this between two rests are strays in one.
const STRAY_SECONDS = 4
// The last beat before a rest still counts for this long.
const REST_BEGINS_AFTER_SECONDS = 1.5

interface Followed {
  songId: string
  song: PreviewSong | null
  heardFrom: number
  entries: number[][]
  /** When the hush before each entry began. */
  hushes: number[]
  rests: [number, number][]
}

/** From when to when the beat of a song rests, for good rather than for a
 * bar. What follows the last beat is not known to end, so it is left out. */
export function restsIn(
  times: readonly number[],
  hits: readonly number[],
  heardFrom: number,
): [number, number][] {
  const heard = times.filter((_, i) => (hits[i] ?? 0) >= heardFrom)
  const rests: [number, number][] = []
  heard.forEach((until, i) => {
    const from = heard[i - 1] ?? 0
    if (until - from < LEAST_REST_SECONDS) return
    const last = rests.at(-1)
    if (last && from - last[1] < STRAY_SECONDS) last[1] = until
    else rests.push([from, until])
  })
  return rests.map(([from, until]) => [from + REST_BEGINS_AFTER_SECONDS, until])
}

export class SongBeats {
  private followed: Followed | null = null
  private timer: ReturnType<typeof setTimeout> | undefined
  private clock = playbackClock()
  private position = -Infinity

  /** The song to follow; null for none. */
  follow(songId: string | null): void {
    if (songId === (this.followed?.songId ?? null)) return
    clearTimeout(this.timer)
    this.clock = playbackClock()
    this.position = -Infinity
    this.followed = songId
      ? { songId, song: null, heardFrom: 1, entries: [], hushes: [], rests: [] }
      : null
    if (songId) void this.load(songId)
  }

  stop(): void {
    this.follow(null)
  }

  /** The beat at the song's `position` (seconds), run on smoothly between
   * the steps the app reports it in. */
  at(now: number, position: number, playing: boolean): BeatNow | null {
    const followed = this.followed
    if (!followed?.song) return null
    // Stepping back over a beat would play it twice.
    const heard = this.clock(now, position, playing)
    const corrected = heard < this.position && this.position - heard < STEP_BACK_SECONDS
    if (!corrected) this.position = heard
    const beat = followed.song.beatAt(this.position)
    if (!beat) return null
    const hit = followed.song.hit(beat[0])
    const heardBeat: BeatNow = { index: beat[0], strength: hit >= followed.heardFrom ? hit : 0 }
    if (followed.rests.some(([from, until]) => this.position >= from && this.position < until)) {
      heardBeat.rest = true
    }
    const entry = this.entryHits(followed.entries)
    if (entry) return { ...heardBeat, entry }
    const hush = this.hush(followed)
    return hush ? { ...heardBeat, hush } : heardBeat
  }

  private entryHits(entries: number[][]): number {
    const at = this.position
    const entry = entries.find((hits) => at >= hits[0]! && at < hits.at(-1)! + ENTRY_RINGS_SECONDS)
    return entry?.filter((hit) => hit <= at).length ?? 0
  }

  private hush({ entries, hushes }: Followed): BeatNow['hush'] {
    const at = this.position
    const i = entries.findIndex((hits, n) => at >= hushes[n]! && at < hits[0]!)
    return i < 0 ? undefined : { since: at - hushes[i]!, left: entries[i]![0]! - at }
  }

  /** When the beats between two positions of the song fall. */
  between(from: number, to: number): number[] {
    const song = this.followed?.song
    const beats: number[] = []
    // Finer than any two beats are apart.
    for (let t = from; song && t <= to; t += 0.1) {
      const beat = song.beatAt(t)
      if (!beat) break
      const time = t - beat[1]
      if (time >= from && time - (beats.at(-1) ?? -Infinity) > 0.05) beats.push(time)
    }
    return beats
  }

  private async load(songId: string): Promise<void> {
    let reply: Awaited<ReturnType<typeof getSongAnalysis>> | null = null
    try {
      reply = await getSongAnalysis(songId)
    } catch (error) {
      console.error('[milkdrop] Could not load the beats:', error)
    }
    const followed = this.followed
    if (followed?.songId !== songId) return
    if (reply?.status === 'ready') {
      followed.song = reply.beats ? analysedSong(reply) : null
      followed.heardFrom = reply.heard_from
      followed.entries = reply.drum_entries ?? []
      followed.rests =
        reply.beats && reply.hits ? restsIn(reply.beats.times, reply.hits, reply.heard_from) : []
      followed.hushes =
        reply.drum_hushes ?? followed.entries.map((hits) => hits[0]! - LEAST_HUSH_SECONDS)
    } else if (reply?.status === 'pending') {
      this.timer = setTimeout(() => void this.load(songId), ANALYSIS_POLL_MS)
    }
  }
}
