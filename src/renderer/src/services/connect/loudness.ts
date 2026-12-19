import { fetchConnect } from './http'
import { rememberMeasured } from '@/services/replayGain'
import type { Song } from '@/types/library'

const inFlight = new Map<string, Promise<void>>()

/** Has connect measure a song that comes without ReplayGain
 * (connect/routes/loudness.py) and remembers the result for
 * calculateReplayGain(). A song asked for twice is measured once. */
export function loadMeasuredLoudness(songId: string): Promise<void> {
  let pending = inFlight.get(songId)
  if (!pending) {
    pending = fetchConnect<{ replayGain?: NonNullable<Song['replayGain']> }>(
      `/loudness/${encodeURIComponent(songId)}`,
    )
      .then((result) => {
        if (result.replayGain) rememberMeasured(songId, result.replayGain)
      })
      .catch((error) => console.warn('[loudness] Could not measure', songId, error))
      .finally(() => inFlight.delete(songId))
    inFlight.set(songId, pending)
  }
  return pending
}
