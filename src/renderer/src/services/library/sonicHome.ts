import { getSonicMoods, sonicMix } from '@/services/connect/audiomuse'
import { pickSoundsLikeYouSeeds } from '@/services/library/soundsLikeYou'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import type { Song } from '@/types/library'

/** What Home shows out of AudioMuse-AI, for the app's own pages
 * (composables/sonicHomeShelves.ts) and for the Remote Control. */

// How many songs one "Sounds like you" draw blends, the recently played
// ones likelier. A blend of the whole pool would average out into the
// library's middle; a few keep it recognisably yours, and Reroll picks
// another few.
const SEEDS_PER_DRAW = 5
const SOUNDS_LIKE_YOU_LENGTH = 30

/** The moods Home offers, in this order. AudioMuse names its own; one this
 * list does not know has no label to show and is left out. */
export const MOODS = ['happy', 'relaxed', 'party', 'danceable', 'sad', 'aggressive'] as const
export type Mood = (typeof MOODS)[number]

export async function homeMoods(): Promise<Mood[]> {
  const known = new Set(await getSonicMoods())
  return MOODS.filter((mood) => known.has(mood))
}

/** The mix the queue was started from (homeMixKey()), while it is what
 * plays. */
export function homeMixPlaying(): string | null {
  const playback = usePlaybackStore()
  if (playback.radioStation || playback.preview || !playback.currentSong) return null
  return playback.homeMix
}

/** A fresh draw of "Sounds like you", empty while nothing has been played. */
export async function drawSoundsLikeYou(): Promise<Song[]> {
  const library = useLibraryStore()
  const mostPlayed = library.mostPlayedSongs
  if (!mostPlayed.length) return []
  const seeds = pickSoundsLikeYouSeeds(library.soundsLikeYouPool, { count: SEEDS_PER_DRAW })
  return sonicMix({
    method: 'blend',
    add: seeds.map((song) => ({ id: song.id })),
    n: SOUNDS_LIKE_YOU_LENGTH,
    // Top songs is its own row already.
    exclude: mostPlayed.map((song) => song.id),
  })
}
