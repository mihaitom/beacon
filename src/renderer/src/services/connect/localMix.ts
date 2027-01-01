import { fetchConnect } from './http'
import { useAuthStore } from '@/stores/auth'
import type { MixTimelineEntry } from '@/services/playback/mixTimeline'
import type { MixTransition } from './types'
import type { TransitionsPayload } from '@/stores/transitions'

/** One song as connect's mix takes it - see connect/routes/local_mix.py's
 * MixSong. */
export interface LocalMixSong {
  id: string
  queue_index: number
  gain: number
  /** The song has no ReplayGain: `gain` is the preamp alone, and connect
   * measures the song itself (connect/core/loudness.py). */
  measure: boolean
  duration: number
  album_id: string | null
  disc: number | null
  track: number | null
  bpm: number | null
  /** For connect's log. */
  artist: string
  title: string
}

export interface LocalMixState {
  epoch: string
  timeline: MixTimelineEntry[]
  /** Stream seconds at which the mix ends, once that is known. */
  end: number | null
  /** The song after the one being rendered is blending in already - see
   * connect's MixEngine.next_committed. */
  next_committed: boolean
  /** Which song that is, while the timeline does not hold it yet. */
  committed_song_id?: string | null
  /** When the next song takes over, in stream seconds: an estimate, for as
   * long as the timeline does not have it. */
  next_due: number
  transitions: MixTransition[]
}

type RepeatMode = 'off' | 'all' | 'one'

function path(player: string, rest = ''): string {
  return `/stream/local/mix/${encodeURIComponent(player)}${rest}`
}

export function startLocalMix(
  player: string,
  body: {
    songs: LocalMixSong[]
    position: number
    repeat_mode: RepeatMode
    transitions: TransitionsPayload
    paused: boolean
  },
): Promise<LocalMixState> {
  return fetchConnect<LocalMixState>(path(player), { method: 'POST', body })
}

/** A preview instead of a mix (connect/core/preview.py): an excerpt of
 * each of `songs`, from songs[index] on. Each song's queue_index is its
 * place in `songs`. Served, paused and stopped like a mix. */
export function startLocalPreview(
  player: string,
  body: { songs: LocalMixSong[]; index: number },
): Promise<LocalMixState> {
  return fetchConnect<LocalMixState>(`/stream/local/preview/${encodeURIComponent(player)}`, {
    method: 'POST',
    body,
  })
}

export function updateLocalMixQueue(
  player: string,
  songs: LocalMixSong[],
  repeatMode: RepeatMode,
): Promise<unknown> {
  return fetchConnect(path(player, '/queue'), {
    method: 'PUT',
    body: { songs, repeat_mode: repeatMode },
  })
}

/** songs[0], picked by hand, fades in within the run (`fading`), or cannot
 * and needs a new one. */
export function fadeLocalMix(
  player: string,
  body: {
    songs: LocalMixSong[]
    repeat_mode: RepeatMode
    transitions: TransitionsPayload
    stream_time: number
  },
): Promise<LocalMixState & { fading: boolean }> {
  return fetchConnect(path(player, '/fade'), { method: 'POST', body })
}

export function pauseLocalMix(player: string): Promise<unknown> {
  return fetchConnect(path(player, '/pause'), { method: 'POST' })
}

export function resumeLocalMix(player: string): Promise<unknown> {
  return fetchConnect(path(player, '/resume'), { method: 'POST' })
}

export function stopLocalMix(player: string, keepalive = false): Promise<unknown> {
  return fetchConnect(path(player), { method: 'DELETE', keepalive })
}

export function fetchLocalMixTimeline(player: string, epoch: string): Promise<LocalMixState> {
  return fetchConnect<LocalMixState>(
    `${path(player, '/timeline')}?epoch=${encodeURIComponent(epoch)}`,
  )
}

/** The audio of `epoch` from stream second `from` on - an `<audio src>`,
 * so token and session travel as query parameters (see streamUrl() in
 * services/subsonic/client.ts). */
export function localMixAudioUrl(
  player: string,
  epoch: string,
  from: number,
  quality: { format: string; bitrate: number },
): string {
  const auth = useAuthStore()
  const params = new URLSearchParams({ epoch, from: from.toFixed(3), fmt: quality.format })
  if (quality.format !== 'flac') params.set('br', String(quality.bitrate))
  if (auth.connectToken) params.set('token', auth.connectToken)
  if (auth.sessionId) params.set('session', auth.sessionId)
  return `${auth.apiUrl}${path(player, '/audio')}?${params.toString()}`
}

/** The same run as a live HLS playlist, for WebKit (connect/core/mix_hls.py):
 * Safari cannot play a stream that declares no length. */
export function localMixHlsUrl(
  player: string,
  epoch: string,
  quality: { format: string; bitrate: number },
): string {
  const auth = useAuthStore()
  const params = new URLSearchParams({ epoch, fmt: quality.format })
  if (quality.format !== 'flac') params.set('br', String(quality.bitrate))
  if (auth.connectToken) params.set('token', auth.connectToken)
  if (auth.sessionId) params.set('session', auth.sessionId)
  return `${auth.apiUrl}${path(player, '/hls/index.m3u8')}?${params.toString()}`
}
