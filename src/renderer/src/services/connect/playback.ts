import { fetchConnect } from './http'
import type { LocalMixSong } from './localMix'
import type { ConnectDeviceRef, PlayResponse, QueueResponse } from './types'
import type { SongHint } from '@/services/playback/castPayload'
import type { TransitionsPayload } from '@/stores/transitions'
import type { EqualizerBand } from '@/services/equalizer'
import type { DeviceFormat } from '@/stores/deviceFormats'
import type { ReplayGainMode, ReplayGainSettings } from '@/services/replayGain'

/** Transitions and song hints for a mix - see buildCastMixPayload().
 * Absent means one song at a time, as before transitions existed. */
interface MixOptions {
  transitions?: TransitionsPayload
  song_hints?: Record<string, SongHint>
}

/** The ReplayGain setting `gain` was worked out with. connect needs it for
 * every song after the first, which it starts by itself (see
 * connect/core/replay_gain.py). */
interface ReplayGainOptions {
  replayGain?: ReplayGainSettings
}

function replayGainBody(options: ReplayGainOptions): {
  replay_gain_mode?: ReplayGainMode
  replay_gain_preamp?: number
} {
  const settings = options.replayGain
  return settings ? { replay_gain_mode: settings.mode, replay_gain_preamp: settings.preamp } : {}
}

interface PlayOptions extends MixOptions, ReplayGainOptions {
  targets?: ConnectDeviceRef[]
  gain?: number
  startPosition?: number
  force?: boolean
  /** Claim the targets and load the track without starting playback — for
   * picking a speaker while the listener is paused. None of these cast
   * protocols has a "load without playing" of its own, so this used to be
   * a /play followed straight by a /pause, which the speaker plays an
   * audible moment of. See connect/routes/playback.py's PlayRequest.paused.
   *
   * Only /play takes this. Radio (playUrl() below) still dispatches:
   * whether a station is even playable on a given device is only found out
   * by trying, and the automatic fall back to re-encoding it (see
   * retry_radio_via_proxy()) is part of that dispatch — deferring it to
   * /resume, which has no such fallback, would trade a moment of sound for
   * stations that no longer play at all. */
  paused?: boolean
  /** What this device already reported of the play-through it hands over in
   * the middle, for connect to count only the rest: "started" as playing
   * now, "counted" as played too. Left out for a song that begins. */
  heard?: 'started' | 'counted'
  /** The full queue — already-played history included, not just what's
   * upcoming — with `songId` at `fullQueue[queueIndex]` (caller's
   * responsibility to keep the two consistent). connect stores this
   * verbatim (see connect/core/state.py's AppState.queue) and:
   * - auto-advances through it on its own when each song ends, so casting
   *   keeps going even if the renderer that dispatched it is asleep/
   *   suspended (see connect/routes/stream.py's _advance_or_end()).
   * - broadcasts it over SSE so every other client sharing this session can
   *   mirror the same queue/now-playing in its own UI (see
   *   stores/playback.ts's queue-adoption logic).
   * Omit (or pass `[songId]`/0) to opt out of auto-advance. */
  fullQueue?: string[]
  queueIndex?: number
  /** Standing shuffle/repeat preferences + the unshuffled reference order
   * `fullQueue` was built from — see AppState.shuffle/repeat_mode/
   * original_queue's comments. Broadcast to other clients sharing this
   * session; of the three, connect itself acts only on repeatMode, when a
   * song ends (_advance_or_end()). */
  originalQueue?: string[]
  shuffle?: boolean
  repeatMode?: 'off' | 'all' | 'one'
  /** Autoplay's own standing preference (stores/autoplay.ts) — like
   * repeatMode above, connect *does* read this back: routes/
   * stream.py's own _advance_or_end() uses it as a fallback top-up for
   * exactly the case fullQueue's own doc comment describes (auto-advance
   * with no renderer awake to react) — see stores/playback.ts's
   * maybeAutoplay() for the primary, frontend-side implementation this
   * backs up rather than replaces. */
  autoplayEnabled?: boolean
  autoplayBatchSize?: number
  /** Each speaker's equalizer, keyed `type:name` - see
   * stores/equalizer.ts's castPayload. Left out, connect keeps what the
   * session already has. */
  equalizers?: Record<string, EqualizerBand[]>
  /** The formats ticked per speaker - see stores/deviceFormats.ts. Left
   * out, connect keeps what the session already has. */
  deviceFormats?: Record<string, DeviceFormat[]>
}

// Shared, strictly-increasing dispatch counter for /play and /play-url (both
// decide "what's current" for the connect session, so they share one
// sequence). The backend (routes/playback.py, SessionState.play_seq) drops
// any request whose seq is lower than one it's already accepted, so a
// slow-to-arrive-but-actually-older dispatch (rapid next/next, or a click
// while a previous switch is still in flight — see playback.ts's
// startCurrent()) can never end up as the one audibly playing just because
// its response happened to land last.
//
// Date.now() (wall-clock ms), not a simple per-device incrementing integer —
// this connect session can now be shared live by more than one device at
// once (a phone and the desktop app logged into the same account/server
// share it, see connect/core/session_keys.py), each with
// its own independent localStorage. A phone logging in for the first time
// starts its own counter at 0/1 regardless of how far the desktop's had
// already climbed for that same session — its very first, genuinely-newest
// dispatch then read as "stale" (seq too low) purely from the mismatched
// starting point, not any real out-of-order arrival — exactly what got
// reported as "Ignoring superseded request (seq=7 < 33)" logging a phone's
// play tap being silently dropped. A real timestamp is directly comparable
// across independent devices (their clocks are, in the overwhelming common
// case, both roughly synced to real time) without needing to coordinate a
// shared counter between them at all.
//
// Still persisted in localStorage, for the same reason as before: the
// backend's own play_seq lives on the session and survives a frontend
// reload (HMR, window reload, ...) untouched, so this needs to pick back up
// from at least where it left off rather than restarting.
const DISPATCH_SEQ_KEY = 'beacon.dispatchSeq'
let dispatchSeq = Number(localStorage.getItem(DISPATCH_SEQ_KEY)) || 0

/** The session's newest dispatch, from a status: connect numbers its own
 * moves of the queue by the server's clock (core/queue_jump.py), and a
 * device whose clock runs behind it would number every request below
 * that one until it caught up, each of them dropped as stale. A request
 * made after this status is newer than what it reports, so it is numbered
 * above it. */
export function noteSessionSeq(seq: number | undefined): void {
  if (typeof seq !== 'number' || seq <= dispatchSeq) return
  dispatchSeq = seq
  localStorage.setItem(DISPATCH_SEQ_KEY, String(dispatchSeq))
}

function nextSeq(): number {
  // max(), not a bare Date.now() — two dispatches from *this* device
  // landing in the same millisecond (back-to-back calls, no network delay
  // between them) still need to come out strictly increasing relative to
  // each other, same as the old counter guaranteed. Falls back to ticking
  // up by 1 only in that same-millisecond case; otherwise this is just the
  // current timestamp.
  dispatchSeq = Math.max(Date.now(), dispatchSeq + 1)
  localStorage.setItem(DISPATCH_SEQ_KEY, String(dispatchSeq))
  return dispatchSeq
}

export async function play(songId: string, options: PlayOptions = {}): Promise<PlayResponse> {
  return fetchConnect<PlayResponse>('/play', {
    method: 'POST',
    body: {
      song_ids: options.fullQueue ?? [songId],
      queue_index: options.queueIndex ?? 0,
      original_queue: options.originalQueue ?? [],
      shuffle: options.shuffle ?? false,
      repeat_mode: options.repeatMode ?? 'off',
      autoplay_enabled: options.autoplayEnabled ?? false,
      autoplay_batch_size: options.autoplayBatchSize ?? 10,
      targets: options.targets?.map((t) => ({ name: t.name, type: t.type })),
      gain: options.gain ?? 1.0,
      start_position: options.startPosition ?? 0,
      heard: options.heard ?? 'new',
      force: options.force ?? false,
      paused: options.paused ?? false,
      seq: nextSeq(),
      ...mixBody(options),
      ...replayGainBody(options),
      ...(options.equalizers ? { equalizers: options.equalizers } : {}),
      ...deviceFormatsBody(options.deviceFormats),
    },
  })
}

function deviceFormatsBody(formats?: Record<string, DeviceFormat[]>) {
  return formats ? { device_formats: formats } : {}
}

function mixBody(options: MixOptions): MixOptions {
  return options.transitions
    ? { transitions: options.transitions, song_hints: options.song_hints ?? {} }
    : {}
}

export async function playUrl(
  url: string,
  title: string,
  options: {
    targets?: ConnectDeviceRef[]
    force?: boolean
    castDirectly?: boolean
    /** As for play(): the relay is made for what the device was set to. */
    deviceFormats?: Record<string, DeviceFormat[]>
  } = {},
): Promise<PlayResponse> {
  return fetchConnect<PlayResponse>('/play-url', {
    method: 'POST',
    body: {
      url,
      title,
      targets: options.targets?.map((t) => ({ name: t.name, type: t.type })),
      force: options.force ?? false,
      seq: nextSeq(),
      // See connect/routes/playback.py's PlayUrlRequest.cast_directly —
      // omitted keeps the backend's own default (false, i.e. relayed)
      // rather than this call site needing to know it.
      ...(options.castDirectly !== undefined ? { cast_directly: options.castDirectly } : {}),
      ...deviceFormatsBody(options.deviceFormats),
    },
  })
}

export async function pause(): Promise<void> {
  await fetchConnect('/pause', { method: 'POST' })
}

export async function resume(): Promise<void> {
  await fetchConnect('/resume', { method: 'POST' })
}

/** Pick playback back up after a cast device dropped out on its own. Not
 * the same as resume(), which un-pauses: nothing here is paused, the stream
 * simply ended and the device stopped. */
export async function resumeInterrupted(): Promise<void> {
  await fetchConnect('/resume-interrupted', { method: 'POST' })
}

export async function seek(position: number): Promise<void> {
  await fetchConnect('/seek', { method: 'POST', body: { position } })
}

/** Previews songs on the speakers being cast to, from songs[index] on -
 * see connect/core/mix_cast.py's start_preview(). Also how a preview
 * moves to another of its excerpts. */
export async function startPreview(songs: LocalMixSong[], index: number): Promise<void> {
  const response = await fetchConnect<{ error?: string }>('/preview', {
    method: 'POST',
    body: { songs, index },
  })
  if (response.error) throw new Error(response.error)
}

/** Ends a preview: the queue's song back where it was, paused. */
export async function endPreview(): Promise<void> {
  await fetchConnect('/preview/end', { method: 'POST' })
}

/** Each speaker's equalizer, for whatever this session starts from here on
 * - see connect/routes/playback.py's /equalizers. */
export async function updateEqualizers(equalizers: Record<string, EqualizerBand[]>): Promise<void> {
  await fetchConnect('/equalizers', { method: 'POST', body: { equalizers } })
}

/** The formats ticked per speaker, for whatever this session starts from
 * here on - see connect/routes/playback.py's /device-formats. */
export async function updateDeviceFormats(
  deviceFormats: Record<string, DeviceFormat[]>,
): Promise<void> {
  await fetchConnect('/device-formats', {
    method: 'POST',
    body: { device_formats: deviceFormats },
  })
}

export async function stop(): Promise<void> {
  await fetchConnect('/stop', { method: 'POST' })
}

/** Re-sends the full queue (same convention as play()'s `fullQueue`/
 * `queueIndex` — history included, not just what's upcoming) after a queue
 * edit made mid-play (reorder/add/remove/shuffle), so connect's own
 * auto-advance keeps following it, and every other client sharing this
 * session picks up the edit too — see stores/playback.ts's
 * syncCastQueue(). `status: 'superseded'` means a newer dispatch (this
 * device or another client) already won and this edit never applied — the
 * caller doesn't need to do anything about it, the next real SSE status
 * tick already reflects whichever one did (see routes/playback.py's
 * /queue). */
export async function updateQueue(
  songIds: string[],
  queueIndex: number,
  options: MixOptions &
    ReplayGainOptions & {
      originalQueue?: string[]
      shuffle?: boolean
      repeatMode?: 'off' | 'all' | 'one'
      autoplayEnabled?: boolean
      autoplayBatchSize?: number
      autoplayTopUp?: boolean
    } = {},
): Promise<QueueResponse> {
  return fetchConnect<QueueResponse>('/queue', {
    method: 'POST',
    body: {
      song_ids: songIds,
      queue_index: queueIndex,
      original_queue: options.originalQueue ?? [],
      shuffle: options.shuffle ?? false,
      repeat_mode: options.repeatMode ?? 'off',
      autoplay_enabled: options.autoplayEnabled ?? false,
      autoplay_batch_size: options.autoplayBatchSize ?? 10,
      autoplay_topup: options.autoplayTopUp ?? false,
      seq: nextSeq(),
      ...(options.song_hints ? { song_hints: options.song_hints } : {}),
      ...replayGainBody(options),
    },
  })
}
