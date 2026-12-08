/** Songs for a radio from a media server that does not know its seed. */
import { artistNameKey, creditedNames } from '@/services/artistCredits'
import { interleave } from '@/services/library/mergeServers'
import { shuffled } from '@/services/shuffle'
import type { Song } from '@/types/library'

// A radio is a mix: without this, the one artist both servers have would
// fill it.
const SONGS_PER_ARTIST = 5

/** The same recording on two servers, as far as tags can tell. */
export function recordingKey(song: Song): string {
  return `${artistNameKey(song.artist)}|${song.title.trim().toLowerCase()}`
}

/** Songs by the artists `names` (artistNameKey()), closest first and the
 * artists in turns. Adds what it picks to `taken`, and picks nothing that is
 * in there. */
export function pickByArtists(
  songs: readonly Song[],
  names: ReadonlySet<string>,
  taken: Set<string>,
): Song[] {
  const byArtist = new Map<string, Song[]>([...names].map((name) => [name, []]))
  for (const song of songs) {
    const name = creditedNames(song.artist).find((credited) => names.has(credited))
    if (name !== undefined) byArtist.get(name)!.push(song)
  }
  const picked = [...byArtist.values()].map((own) => {
    const fresh: Song[] = []
    for (const song of shuffled(own)) {
      if (fresh.length === SONGS_PER_ARTIST) break
      const key = recordingKey(song)
      if (taken.has(key)) continue
      taken.add(key)
      fresh.push(song)
    }
    return fresh
  })
  return interleave(picked)
}
