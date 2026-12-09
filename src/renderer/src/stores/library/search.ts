/** The general search, and finding one song in the library. */
import { resolveTracks } from '@/services/library/lastfmMatcher'
import { interleave } from '@/services/library/mergeServers'
import { rankByMatch, setExactMatching, type MatchOptions } from '@/services/textSearch'
import type { Song } from '@/types/library'
import type { LibraryContext } from './context'

// How much of a local search the results page renders per kind. Songs get
// the larger share because that is the list people scan; albums and artists
// are a handful of tiles above it. Bounded because the whole answer is
// rendered at once - a common first name matches more than this in any real
// library, and nothing on the page says the list was cut short.
const SEARCH_SONG_LIMIT = 100
const SEARCH_ALBUM_LIMIT = 40
const SEARCH_ARTIST_LIMIT = 40

export interface SearchActions {
  search(query: string): Promise<void>
  setSearchExact(value: boolean): void
  findLibrarySong(artist: string, title: string): Promise<Song | null>
  searchSongs(query: string, limit: number): Promise<Song[]>
}

export const searchActions: SearchActions & ThisType<LibraryContext> = {
  /** The general search, run over the library this app already holds
   * rather than asked of the media server: only this side knows the
   * forgiving matching the filter fields use (services/textSearch.ts), so
   * a typo like "erth song" finds "Earth Song" - which the server's own
   * search cannot. The song catalog is loaded at login (App.vue) and the
   * album/artist lists are cached, so this is usually instant; allSettled
   * because one list failing to load must still search the others.
   *
   * Ranked by how well each hit answers the query (rankByMatch), not left
   * in catalog order: a search for "Players" has to put the song actually
   * called that above one that merely has the word in its title or artist.
   *
   * Deliberately no search3 fallback: mixing a server answer in would put
   * results in front of the reader that the matcher would not have chosen,
   * and bring back the inconsistency this replaces. */
  async search(query: string): Promise<void> {
    if (!query.trim()) {
      this.searchResults = { artists: [], albums: [], songs: [] }
      return
    }
    await this.withLoading(async () => {
      await Promise.allSettled([this.fetchAllSongs(), this.fetchAlbums(), this.fetchArtists()])
      const options: MatchOptions = { exact: this.searchExact }
      this.searchResults = {
        songs: rankByMatch(
          this.visibleSongs,
          query,
          (song) => [
            { text: song.title, weight: 2 },
            { text: song.artist },
            { text: song.album, weight: 0.5 },
          ],
          options,
        ).slice(0, SEARCH_SONG_LIMIT),
        albums: rankByMatch(
          this.visibleAlbums,
          query,
          (album) => [{ text: album.name, weight: 2 }, { text: album.artist }],
          options,
        ).slice(0, SEARCH_ALBUM_LIMIT),
        artists: rankByMatch(
          this.visibleArtists,
          query,
          (artist) => [{ text: artist.name }],
          options,
        ).slice(0, SEARCH_ARTIST_LIMIT),
      }
    })
  },

  /** Turns the general search's exact mode on or off and remembers it. The
   * caller re-runs the search; this only holds and stores the choice. Every
   * filter field follows it too (see services/textSearch.ts). */
  setSearchExact(value: boolean): void {
    this.searchExact = value
    setExactMatching(value)
  },

  /** The library's own song for a radio entry's artist and title, or null
   * when it has none close enough to be worth offering. Used by the radio
   * title log's click: the station's ICY spelling is not the file's, and a
   * plain text search on it either misses or buries the song, so the same
   * matcher the playlist builder uses picks it out first. */
  async findLibrarySong(artist: string, title: string): Promise<Song | null> {
    const [resolved] = await resolveTracks([{ title, artist, mbid: '' }], (query, limit) =>
      this.searchSongs(query, limit),
    )
    return resolved?.match?.song ?? null
  },

  /** The servers' own song search, over those whose libraries are shown. */
  async searchSongs(query: string, limit: number): Promise<Song[]> {
    const found = await this.askServers<Song[]>(
      async (client) => (await client.search3(query, limit, 0, 0)).songs,
      () => [],
    )
    return interleave(found)
  },
}
