import { reactive } from 'vue'
import type { Song } from '@/types/library'
import { isExternalSong } from '@/services/playback/preview'
import { isExternalSourceSong } from '@/services/connect/externalSource'

export type ReplayGainMode = 'off' | 'song' | 'album'

export interface ReplayGainSettings {
  mode: ReplayGainMode
  /** dB raised on every song's gain alike. ReplayGain levels to -18 LUFS,
   * well below today's masters and the streaming services. */
  preamp: number
}

export const PREAMP_MIN = -6
export const PREAMP_MAX = 12

type ReplayGainData = NonNullable<Song['replayGain']>

// Loudness connect measured for songs that come without ReplayGain
// (connect/core/loudness.py). Reactive, so the playback store's gain
// follows a measurement that arrives after its song started.
const measured = reactive(new Map<string, ReplayGainData>())

export function rememberMeasured(songId: string, replayGain: ReplayGainData): void {
  measured.set(songId, replayGain)
}

/** Deezer previews and songs from an external source carry no ReplayGain;
 * connect measures them instead. */
export function isMeasurable(song: Pick<Song, 'id'>): boolean {
  return isExternalSong(song) || isExternalSourceSong(song)
}

function replayGainOf(song: Pick<Song, 'id' | 'replayGain'>): ReplayGainData | null {
  return song.replayGain ?? measured.get(song.id) ?? null
}

/** Whether `song` still waits for its loudness to be measured before its
 * gain is known. Its gain is the preamp alone until then. */
export function needsMeasuring(
  song: Pick<Song, 'id' | 'replayGain'>,
  settings: ReplayGainSettings,
): boolean {
  return settings.mode !== 'off' && !replayGainOf(song) && isMeasurable(song)
}

function factor(db: number): number {
  return 10 ** (db / 20)
}

/** Linear amplitude multiplier (1 = no change) to apply to `song` under
 * `settings` — fed straight into AudioEngine.setReplayGain()'s Web Audio
 * GainNode. Falls back to the other of song/album gain when the preferred
 * one is missing (same fallback OpenSubsonic/Jellyfin clients use — a lone
 * bonus song with no album context still has trackGain, and vice versa).
 * Clips the result against the song's peak (when known) so a quiet,
 * heavily-gained master can't be pushed past 0dBFS into audible clipping —
 * https://wiki.hydrogenaud.io/index.php?title=ReplayGain_1.0_specification#section=19
 * A song still to be measured gets the preamp alone. */
export function calculateReplayGain(
  song: Pick<Song, 'id' | 'replayGain'>,
  settings: ReplayGainSettings,
): number {
  if (settings.mode === 'off') return 1
  const replayGain = replayGainOf(song)
  if (!replayGain) return needsMeasuring(song, settings) ? factor(settings.preamp) : 1

  const { trackGain, albumGain, trackPeak, albumPeak } = replayGain
  const gain = settings.mode === 'song' ? (trackGain ?? albumGain) : (albumGain ?? trackGain)
  if (gain === undefined) return 1

  const multiplier = factor(gain + settings.preamp)
  if (!Number.isFinite(multiplier)) return 1

  const peak = settings.mode === 'song' ? (trackPeak ?? albumPeak) : (albumPeak ?? trackPeak)
  return peak ? Math.min(multiplier, 1 / peak) : multiplier
}
