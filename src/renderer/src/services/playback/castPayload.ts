/** The two payloads this app sends connect when it starts or updates a
 * cast, built from playback state. Split out of stores/playback.ts because
 * both are pure derivations - they read state and the autoplay settings,
 * and change nothing - which also makes the queue-shape rules below
 * testable without standing up the whole store.
 *
 * Used by the getters of the same name in stores/playback.ts. */

import { AUTOPLAY_BATCH_SIZE, useAutoplayStore } from '@/stores/autoplay'
import { useTransitionsStore, type TransitionsPayload } from '@/stores/transitions'
import { calculateReplayGain, type ReplayGainMode } from '@/services/replayGain'
import type { StreamQuality, TranscodeFormat } from '@/services/streamQuality'
import type { Song } from '@/types/library'
import type { RepeatMode } from './types'

/** The cast quality ceiling in the shape connect's /play expects, or an
 * empty object when there is none — connect treats both fields missing
 * as "no ceiling" and behaves exactly as it did before they existed
 * (see resolve_output_format()), so spreading nothing is the correct
 * way to say "don't cap this". */
export function buildCastQualityPayload(castQuality: StreamQuality): {
  max_lossy_format?: TranscodeFormat
  max_lossy_bitrate_kbps?: number
} {
  if (castQuality.format === 'original') return {}
  return {
    max_lossy_format: castQuality.format,
    max_lossy_bitrate_kbps: castQuality.bitrate,
  }
}

/** The full queue (history included) + current index, plus the standing
 * shuffle/repeat/originalQueue preferences — everything
 * connectPlayback.play()/updateQueue() need to both drive connect's own
 * auto-advance, repeat included, and broadcast the same queue/now-playing/
 * toggle-state to every other client sharing this session (see
 * services/connect/playback.ts's own comments). */
export function buildCastQueuePayload(state: {
  queue: Song[]
  originalQueue: Song[]
  currentIndex: number
  shuffle: boolean
  repeatMode: RepeatMode
}): {
  fullQueue: string[]
  queueIndex: number
  originalQueue: string[]
  shuffle: boolean
  repeatMode: RepeatMode
  autoplayEnabled: boolean
  autoplayBatchSize: number
} {
  // Told to connect alongside shuffle/repeatMode (not read back from
  // status the way those are — see adoptCastQueue()) purely so
  // routes/stream.py's own fallback top-up (maybeAutoplay()'s backend-
  // side counterpart, for whenever no frontend client is around to run
  // this one) knows the current setting without needing a whole
  // separate sync channel for it.
  const autoplay = useAutoplayStore()
  return {
    fullQueue: state.queue.map((t) => t.id),
    queueIndex: state.currentIndex,
    originalQueue: state.originalQueue.map((t) => t.id),
    shuffle: state.shuffle,
    repeatMode: state.repeatMode,
    autoplayEnabled: autoplay.enabled,
    autoplayBatchSize: AUTOPLAY_BATCH_SIZE,
  }
}

/** How many songs past the current one connect is told about - enough to
 * cover every song a mix opens before the next /queue arrives. */
const SONG_HINTS_AHEAD = 10

export interface SongHint {
  gain: number
  album_id: string
  disc: number | null
  track: number | null
  bpm: number | null
}

/** Transitions and what a mix needs to know about the songs coming up
 * (their ReplayGain, their place on their album), or nothing at all with
 * transitions off - connect then plays one song at a time exactly as it
 * did before they existed. Named in connect's snake_case: the fields go
 * into /play's and /queue's bodies verbatim. */
export function buildCastMixPayload(state: {
  queue: Song[]
  currentIndex: number
  replayGainMode: ReplayGainMode
}): {
  transitions?: TransitionsPayload
  song_hints?: Record<string, SongHint>
} {
  const transitions = useTransitionsStore()
  if (!transitions.enabled) return {}
  const start = Math.max(state.currentIndex, 0)
  const songHints: Record<string, SongHint> = {}
  for (const song of state.queue.slice(start, start + SONG_HINTS_AHEAD + 1)) {
    songHints[song.id] = {
      gain: calculateReplayGain(song, state.replayGainMode),
      album_id: song.albumId,
      disc: song.discNumber,
      track: song.trackNumber,
      bpm: song.bpm ?? null,
    }
  }
  return { transitions: transitions.payload, song_hints: songHints }
}
