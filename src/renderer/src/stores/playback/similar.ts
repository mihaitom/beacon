/** What Song Radio, Artist Radio and Autoplay play on with. */
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLibraryStore } from '../library'
import { useRecommendationsStore } from '../recommendations'
import { songsInScope } from './shared'
import { artistNameKey, creditedNames } from '@/services/artistCredits'
import { getSimilarArtists } from '@/services/connect/recommendations'
import { pickByArtists, recordingKey } from '@/services/library/similarElsewhere'
import { interleave } from '@/services/library/mergeServers'
import { serverOf } from '@/services/serverIds'
import type { Song } from '@/types/library'

// The first lookup of an artist goes through MusicBrainz and can take
// seconds; connect keeps the answer for the next time.
const RELATED_PATIENCE_MS = 3000

// As many as a server sends when nobody says how many.
const RADIO_LENGTH = 100

export interface SimilarSongs {
  /** In the selected libraries only. */
  songs: Song[]
  /** There were some, all of them outside the selected libraries. */
  outsideOnly: boolean
  /** Why there are none. */
  plexPassRequired: boolean
}

async function relatedArtists(name: string): Promise<string[]> {
  if (!useRecommendationsStore().enabled) return []
  let timer: ReturnType<typeof setTimeout> | undefined
  const patience = new Promise<string[]>((resolve) => {
    timer = setTimeout(() => resolve([]), RELATED_PATIENCE_MS)
  })
  try {
    const found = getSimilarArtists([name]).then((artists) => artists.map((artist) => artist.name))
    return await Promise.race([found, patience])
  } catch (error) {
    console.warn('[playback] Looking up similar artists failed:', error)
    return []
  } finally {
    clearTimeout(timer)
  }
}

/**
 * Songs similar to `seed`, a song or an artist. Its own server says which.
 * The other servers shown do not know the seed, so they add songs by the
 * artists of that answer and by those ListenBrainz calls similar. `known`
 * is what need not come again.
 */
export async function similarSongs(
  seed: { id: string; artist: string },
  known: readonly Song[],
  count = RADIO_LENGTH,
): Promise<SimilarSongs> {
  const library = useLibraryStore()
  const own = library.client().getSimilarSongs2(seed.id, count)
  const others = useLibraryFoldersStore()
    .sources.map(({ server }) => server)
    .filter((server) => server !== serverOf(seed.id))
  if (!others.length) {
    const { songs, plexPassRequired } = await own
    const scoped = songsInScope(songs)
    return { songs: scoped, outsideOnly: !!songs.length && !scoped.length, plexPassRequired }
  }

  const [answer, related] = await Promise.all([
    own.catch((error: unknown) => ({ songs: [] as Song[], plexPassRequired: false, error })),
    relatedArtists(seed.artist),
  ])
  const scoped = songsInScope(answer.songs)
  const names = new Set([
    ...creditedNames(seed.artist),
    ...related.map(artistNameKey),
    ...answer.songs.flatMap((song) => creditedNames(song.artist)),
  ])
  const taken = new Set([...known, ...scoped].map(recordingKey))
  const added = others.map((server) =>
    pickByArtists(
      library.visibleSongs.filter((song) => serverOf(song.id) === server),
      names,
      taken,
    ),
  )
  const songs = interleave([scoped, ...added]).slice(0, count)
  if (!songs.length && 'error' in answer) throw answer.error
  return {
    songs,
    outsideOnly: !!answer.songs.length && !songs.length,
    plexPassRequired: answer.plexPassRequired && !songs.length,
  }
}
