/** Albums, artists and songs: the catalog and what Home and the artist
 * pages draw from it. */
import { toRaw } from 'vue'
import { useLinkedServersStore } from '../linkedServers'
import {
  cachedFetch,
  isFresh,
  readCacheField,
  saveLibraryCacheField,
} from '@/services/library/libraryCache'
import {
  albumPageSize,
  answerOr,
  fetchAlbumPages,
  fetchSongPages,
  songPageSize,
  withRetry,
} from '@/services/library/catalogFetch'
import {
  artistNameKey,
  creditedId,
  creditsArtist,
  isVariousArtists,
} from '@/services/artistCredits'
import { entriesOf, mergeArtist, type Namesakes } from '@/services/library/mergeArtists'
import { hasMain, mergeAlbumLists, type AlbumListType } from '@/services/library/mergeServers'
import { pickRediscoverSongs } from '@/services/library/rediscover'
import { sameItems } from '@/services/library/sameItems'
import { serverOf } from '@/services/serverIds'
import { mapLimited } from '@/services/mapLimited'
import { pickRaw, songFieldsChanged } from '@/services/library/rawPass'
import { genreKey, genresOf } from '@/services/library/songGenres'
import type { Album, Artist, Song } from '@/types/library'
import type { LibraryContext } from './context'

// Default cap for fetchTopSongsForArtist() below — exported so
// ArtistDetailView.vue's "Show all" toggle can tell whether an artist
// actually has more songs than that cap without duplicating the number.
export const TOP_SONGS_LIMIT = 10

// Dedupes concurrent fetchAllSongs() calls — fetchAlbum()'s derived path
// (and things that fan out into many fetchAlbum() calls at once, like
// fetchTopSongsForArtist()'s Promise.all) can all end up awaiting this at
// the same moment; without this they'd each see allSongsLoaded still false
// and kick off their own redundant parallel fetch of the whole catalog.
let fetchAllSongsPromise: Promise<void> | null = null

/** Tells the songs that credit `artist`. Of several artists of the name a
 * song says by id which of them it means. */
function ownSongTest(artist: Artist, namesakes: Namesakes): (song: Song) => boolean {
  const name = artistNameKey(artist.name)
  const person = namesakes.get(name)?.find(({ ids }) => ids.has(artist.id))
  return (song) => {
    if (!creditsArtist(song, artist)) return false
    const id = person && creditedId(song, name)
    return !id || person.ids.has(id)
  }
}

/** They go into an address, which must not grow with the library. */
const TELLING_TITLES = 40

/** Albums asked for at once where a view needs the songs of many. */
const ALBUM_REQUESTS = 6

export interface CatalogActions {
  fetchAlbums(force?: boolean): Promise<void>
  fetchAlbum(id: string): Promise<Album>
  fetchArtists(force?: boolean): Promise<void>
  fetchArtist(id: string): Promise<Artist>
  fetchArtistEntry(id: string): Promise<Artist>
  fetchAllSongsForArtist(artist: Artist): Promise<Song[]>
  fetchTopSongsForArtist(artist: Artist, limit?: number): Promise<Song[]>
  fetchTellingTitles(artist: Artist): Promise<string[]>
  fetchArtistsWithStats(): Promise<void>
  fetchFrequentAlbums(size?: number): Promise<Album[]>
  fetchRecentlyPlayedAlbums(size?: number): Promise<Album[]>
  fetchRandomAlbums(size?: number): Promise<Album[]>
  fetchNewestAlbums(size?: number): Promise<Album[]>
  fetchAlbumList(type: 'frequent' | 'recent' | 'random', size: number): Promise<Album[]>
  mergedAlbumList(type: AlbumListType, size: number): Promise<Album[]>
  fetchRediscoverSongs(size: number): Promise<Song[]>
  notePlayed(song: Song): void
  fetchGenres(): Promise<void>
  fetchSongsByGenre(genre: string): Promise<Song[]>
  fetchAllSongs(): Promise<void>
  fetchAllSongsNow(): Promise<void>
  refreshLibrary(): Promise<void>
}

export const catalogActions: CatalogActions & ThisType<LibraryContext> = {
  /** Own request, own cache field — same stale-while-revalidate pattern as
   * fetchArtists()/fetchPlaylists(), fetching the whole catalog page by
   * page via getAlbumList2 (see fetchAlbumPages()). Deliberately NOT
   * derived from allSongs: that would force AlbumsView to wait on the
   * entire song catalog just to render a grid of album cards.
   *
   * The true first-ever-launch case (no cache at all yet) bypasses
   * cachedFetch()'s generic all-or-nothing withLoading() wrapper —
   * see that branch's own comment for why. */
  async fetchAlbums(force = false): Promise<void> {
    const linked = this.fetchLinked('albums')
    if (!force && hasMain(this.albums)) return linked
    const ALBUM_PAGE_SIZE = albumPageSize()
    // Shown page by page as they arrive.
    let arrived: Album[] = []
    const showPage = (page: Album[]) => {
      arrived = arrived.concat(page)
      this.put('albums', '', arrived)
    }
    if (force) {
      await this.withLoading(async () => {
        this.put('albums', '', [])
        await fetchAlbumPages(this.client(), ALBUM_PAGE_SIZE, showPage)
        await saveLibraryCacheField('albums', arrived)
      })
      return
    }
    if (await readCacheField('albums')) {
      await cachedFetch(
        this,
        'albums',
        () => fetchAlbumPages(this.client(), ALBUM_PAGE_SIZE, undefined, [], 'background'),
        (albums) => this.put('albums', '', albums),
      )
      return linked
    }
    // No cache at all — a large library can mean several sequential
    // getAlbumList2 round trips (see fetchAlbumPages()'s comment, e.g. 12
    // for a 6000-album Subsonic library at 500/page); waiting on all of
    // them the way cachedFetch()'s withLoading() wrapper would leaves
    // AlbumsView's skeleton up for that whole combined time even though
    // one page is already enough to render something. Drops the loading
    // flag as soon as the first page is in instead; the rest fills in
    // reactively behind it, same as scrolling would load more anyway.
    let firstPageSeen = false
    this.loadingCount++
    this.error = null
    try {
      const fresh = await fetchAlbumPages(this.client(), ALBUM_PAGE_SIZE, (page) => {
        showPage(page)
        if (!firstPageSeen) {
          firstPageSeen = true
          this.loadingCount--
        }
      })
      await saveLibraryCacheField('albums', fresh)
    } catch (error) {
      if (!firstPageSeen) {
        this.error = error instanceof Error ? error.message : String(error)
        throw error
      }
      // Something's already rendered (earlier pages succeeded) — same
      // "log it, don't blow away what's showing" treatment cachedFetch()
      // gives a failed background refresh.
      console.error('[library] Album page fetch failed partway through:', error)
    } finally {
      if (!firstPageSeen) this.loadingCount--
    }
  },

  /** List-level Album entries (from fetchAlbums()) never carry a full
   * song list, so opening a single album always needs its own
   * getAlbum(id) request — cached in albumCache so revisiting the same
   * album (e.g. via back/forward navigation) doesn't re-fetch. */
  async fetchAlbum(id: string): Promise<Album> {
    if (this.albumCache[id]) return this.albumCache[id]
    return this.withLoading(async () => {
      const album = await this.client().getAlbum(id)
      this.albumCache[id] = album
      return album
    })
  },

  async fetchArtists(force = false): Promise<void> {
    const linked = this.fetchLinked('artists')
    if (!force && hasMain(this.artists)) return linked
    if (force) {
      await this.withLoading(async () => {
        const artists = await this.client().getArtists()
        this.put('artists', '', artists)
        await saveLibraryCacheField('artists', artists)
      })
      return
    }
    await cachedFetch(
      this,
      'artists',
      () => this.client().getArtists(),
      (artists) => this.put('artists', '', artists),
    )
    await linked
  },

  async fetchArtist(id: string): Promise<Artist> {
    if (!useLinkedServersStore().servers.length) return this.fetchArtistEntry(id)
    // Who the others are is in the lists, which a page opened by its
    // address may be ahead of.
    const [own] = await Promise.all([
      this.fetchArtistEntry(id),
      this.fetchArtists().catch(() => {}),
    ])
    const inScope = this.artistInScope
    const others = entriesOf(id, this.artists).filter(
      (entry) => entry.id !== id && (!inScope || inScope(entry.id)),
    )
    const entries = await Promise.all(
      others.map((entry) =>
        answerOr<Artist>(this.fetchArtistEntry(entry.id), {
          ...entry,
          albums: this.albums.filter((album) => album.artistId === entry.id),
        }),
      ),
    )
    return mergeArtist([own, ...entries])
  },

  /** An artist as one server has it. */
  async fetchArtistEntry(id: string): Promise<Artist> {
    if (this.artistCache[id]) return this.artistCache[id]
    return this.withLoading(async () => {
      this.artistCache[id] = await this.client().getArtist(id)
      return this.artistCache[id]
    })
  },

  /**
   * Every song this artist is on, not only the ones on albums that are
   * *theirs*.
   *
   * Walking `artist.albums` alone misses a whole category: a track on a
   * compilation belongs to an album whose artist is "Various Artists", so
   * the performer has no album of their own and their page came out
   * completely empty - no albums, and a song table that never rendered.
   * The same gap hid a guest appearance on somebody else's record.
   *
   * Both come from the loaded catalogue: the albums' songs by their album,
   * the rest sifted by creditsArtist(). Only an album the catalogue does
   * not have in full (added since it was loaded) is asked for: a "Various
   * Artists" with 2,257 albums was 2,257 requests otherwise.
   *
   * Deliberately not a search against the server: this client already
   * holds every track (App.vue asks for the catalogue on startup, and it
   * is cached in IndexedDB), so filtering locally costs no request, has
   * no result limit to overflow, and behaves the same on all three
   * backends - where a search would have cost seconds per artist page on
   * Jellyfin, whose bridge measures ~9ms per item it returns.
   */
  async fetchAllSongsForArtist(artist: Artist): Promise<Song[]> {
    // Deduped and cached - usually finished, or already in flight, long
    // before anyone opens an artist.
    await this.fetchAllSongs()
    const byAlbum = new Map<string, Song[]>(artist.albums.map((album) => [album.id, []]))
    const onAlbums = pickRaw(this.allSongs, (songs) =>
      songs.filter((song) => byAlbum.has(song.albumId)),
    )
    for (const song of onAlbums) byAlbum.get(song.albumId)!.push(song)
    const incomplete = artist.albums.filter(
      (album) => byAlbum.get(album.id)!.length < album.songCount,
    )
    const fetched = await mapLimited(incomplete, ALBUM_REQUESTS, (album) =>
      this.fetchAlbum(album.id),
    )
    for (const album of fetched) byAlbum.set(album.id, album.songs)
    const fromAlbums = [...byAlbum.values()].flat()
    // A server where somebody else has this name keeps its songs.
    const own = new Set(
      [artist, ...entriesOf(artist.id, this.artists)].map((entry) => serverOf(entry.id)),
    )
    const name = artistNameKey(artist.name)
    const strangers = new Set(
      this.artists
        .filter((entry) => artistNameKey(entry.name) === name)
        .map((entry) => serverOf(entry.id))
        .filter((server) => !own.has(server)),
    )
    const isOwn = ownSongTest(artist, this.namesakes)
    const credited = pickRaw(this.allSongs, (songs) =>
      songs.filter((song) => !strangers.has(serverOf(song.id)) && isOwn(song)),
    )
    // The album copy wins on a tie: it is the same song, and it came from
    // the album endpoint with whatever that fills in more completely.
    const byId = new Map(credited.map((song) => [song.id, song]))
    for (const song of fromAlbums) byId.set(song.id, song)
    const songs = [...byId.values()]
    // Narrowed to the selected libraries - unless the artist has nothing
    // there, which happens when the page was opened from somewhere
    // unfiltered (a playlist, the queue). A blank page helps nobody then.
    const inScope = this.albumInScope
    const scoped = inScope ? songs.filter((song) => inScope(song.albumId)) : songs
    return scoped.length ? scoped : songs
  },

  /** Top songs for an artist by local playCount, sorted descending. Only
   * those that credit the artist, as the page's count has it: a mix album is
   * the DJ's, its songs are other people's. "Various Artists", and whoever
   * has nothing but such albums, get their songs.
   * ArtistDetailView.vue's own "Show all" toggle passes Infinity to lift
   * this default cap once the artist has more than TOP_SONGS_LIMIT. */
  async fetchTopSongsForArtist(artist: Artist, limit = TOP_SONGS_LIMIT): Promise<Song[]> {
    const songs = await this.fetchAllSongsForArtist(artist)
    const own = isVariousArtists(artist.name)
      ? songs
      : songs.filter(ownSongTest(artist, this.namesakes))
    return (own.length ? own : songs).sort((a, b) => b.playCount - a.playCount).slice(0, limit)
  },

  /** The artists with what their figures are counted from besides the songs:
   * the albums say which of them are "Various Artists"'. Without the albums
   * only that one figure is short. */
  async fetchArtistsWithStats(): Promise<void> {
    await Promise.all([this.fetchArtists(), this.fetchAlbums().catch(() => {})])
  },

  /** Titles that say which artist of a shared name this is, for a service
   * that knows artists by name only. Empty for everybody else. */
  async fetchTellingTitles(artist: Artist): Promise<string[]> {
    if (!this.sharesName(artist)) return []
    const songs = await this.fetchTopSongsForArtist(artist, Infinity)
    // Without other people's, which an artist with no song of their own gets.
    const own = songs.filter((song) => creditsArtist(song, artist)).map(({ title }) => title)
    const titles = [...artist.albums.map(({ name }) => name).slice(0, TELLING_TITLES / 2), ...own]
    return [...new Set(titles)].slice(0, TELLING_TITLES)
  },

  /** For HomeView's shelves — each a thin wrapper over getAlbumList2's
   * different sort types. Asked afresh on every visit, since Home is meant
   * to feel current; stores/home.ts only keeps the last answer on screen
   * until the new one is in. */
  async fetchFrequentAlbums(size = 15): Promise<Album[]> {
    return this.fetchAlbumList('frequent', size)
  },
  async fetchRecentlyPlayedAlbums(size = 15): Promise<Album[]> {
    return this.fetchAlbumList('recent', size)
  },
  async fetchRandomAlbums(size = 15): Promise<Album[]> {
    return this.fetchAlbumList('random', size)
  },
  /** Without the loading flag, like the plain call it replaces. */
  async fetchNewestAlbums(size = 15): Promise<Album[]> {
    return this.mergedAlbumList('newest', size)
  },
  /** A server-sorted album list, narrowed by the server to the selected
   * libraries: sorting by plays or at random cannot be filtered after the
   * fact without coming up short. */
  async fetchAlbumList(type: 'frequent' | 'recent' | 'random', size: number): Promise<Album[]> {
    return this.withLoading(() => this.mergedAlbumList(type, size))
  },
  async mergedAlbumList(type: AlbumListType, size: number): Promise<Album[]> {
    const lists = await this.askServers<Album[]>(
      (client, folders) => client.getAlbumList2(type, size, 0, folders),
      () => [],
    )
    return mergeAlbumLists(type, lists, size)
  },

  /** Home's Rediscover shelf. From the full catalogue rather than a
   * server list: no Subsonic endpoint sorts by "played often, but long
   * ago", and allSongs carries both fields on all three backends. */
  async fetchRediscoverSongs(size: number): Promise<Song[]> {
    await this.fetchAllSongs()
    return pickRediscoverSongs(this.visibleSongs, { size })
  },

  /** A scrobble that went through, reflected locally until the next
   * catalogue refresh brings the server's own numbers. The catalogue's
   * copy is looked up separately because the one that was playing is
   * often not it (an album page's tracks come from the album endpoint) -
   * and without it a song just played from there would still be offered
   * on Rediscover as not heard in months. */
  notePlayed(song: Song): void {
    const playedAt = new Date().toISOString()
    const cataloged = this.allSongs.find((entry) => entry.id === song.id)
    // Compared raw: the same object reaches here through one store's
    // reactive proxy and sits in allSongs behind another.
    const entries = cataloged && toRaw(cataloged) !== toRaw(song) ? [song, cataloged] : [song]
    for (const entry of entries) {
      entry.playCount = (entry.playCount ?? 0) + 1
      entry.lastPlayed = playedAt
    }
    songFieldsChanged('playCount', 'lastPlayed')
    this.playsNoted++
  },

  /** genres is derived from allSongs (see the getter in stores/library.ts) — this just
   * makes sure that's actually loaded. */
  async fetchGenres(): Promise<void> {
    await this.fetchAllSongs()
  },

  /** Derived from allSongs, same as the genres getter — deliberately
   * NOT getSongsByGenre.view, which Navidrome silently caps at 500 and,
   * worse, keeps re-returning the last page instead of an empty one once
   * `offset` runs past the genre's real song count instead of stopping
   * (navidrome/navidrome#1640). That combination turns any genre over 500
   * songs into an infinite pagination loop that hammers the server until
   * it (or the proxy in front of it) falls over with a 502. */
  async fetchSongsByGenre(genre: string): Promise<Song[]> {
    await this.fetchAllSongs()
    const wanted = genreKey(genre)
    return pickRaw(this.visibleSongs, (songs) =>
      songs.filter((song) => genresOf(song).some((name) => genreKey(name) === wanted)),
    )
  },

  /** The complete song catalog — used by SongsView so filtering/sorting
   * (e.g. "most played") works across the whole library, not just
   * whatever page happened to be loaded. search3 with an empty query is
   * the pragmatic flat-song-browse stand-in (no dedicated endpoint
   * exists) and, unlike getSongsByGenre, doesn't hit a server-side cap
   * below the count requested (verified: 20k+ songs in one call).
   * Rendering still needs to be paginated client-side by the view.
   *
   * Two paths, because a 20k+-song library rarely changes between app
   * launches but takes several sequential requests to fetch in full:
   *  - Warm cache (localStorage, see loadSongsCache()): shown instantly,
   *    then quietly re-fetched in full underneath and swapped in one
   *    atomic replace once done — a no-op visually unless the library
   *    actually changed, so it never reshuffles what's already on screen.
   *  - Cold cache (first-ever load): fetched page by page instead, each
   *    page appended as it arrives — the first page runs inside
   *    withLoading() (drives SongsView's skeleton), the rest streams in
   *    quietly, so the view is usable almost immediately instead of
   *    blocking on the entire catalog. SongTable keeps this stretch in
   *    stable arrival order (see its defaultSortKey watcher) so rows
   *    don't jump around while more of it streams in. */
  async fetchAllSongs(): Promise<void> {
    const linked = this.fetchLinked('songs')
    if (this.allSongsLoaded) return linked
    // Dedupe concurrent callers (see fetchAllSongsPromise's comment) —
    // they all await the same in-flight fetch instead of each starting
    // their own.
    fetchAllSongsPromise ??= this.fetchAllSongsNow().finally(() => {
      fetchAllSongsPromise = null
    })
    await fetchAllSongsPromise
    await linked
  },

  async fetchAllSongsNow(): Promise<void> {
    const PAGE_SIZE = songPageSize()
    const client = this.client()

    const cached = await readCacheField('songs')
    if (cached) {
      this.put('songs', '', cached.items)
      this.allSongsLoaded = true
      if (isFresh('songs', cached.fetchedAt)) return
      withRetry(() => fetchSongPages(client, PAGE_SIZE, undefined, 'background'))
        .then((fresh) => {
          if (!sameItems(cached.items, fresh)) this.put('songs', '', fresh)
          saveLibraryCacheField('songs', fresh)
        })
        .catch((error) => {
          console.error('[library] Background song catalog refresh failed:', error)
        })
      return
    }

    let songs = (await this.withLoading(() => client.search3('', PAGE_SIZE, 0, 0, 0))).songs
    this.put('songs', '', songs)
    try {
      let complete = songs.length < PAGE_SIZE
      for (let offset = PAGE_SIZE; !complete; offset += PAGE_SIZE) {
        const page = (await client.search3('', PAGE_SIZE, 0, 0, offset)).songs
        songs = songs.concat(page)
        this.put('songs', '', songs)
        complete = page.length < PAGE_SIZE
      }
      this.allSongsLoaded = true
      await saveLibraryCacheField('songs', songs)
    } catch (error) {
      // Whatever loaded so far stays usable — allSongsLoaded stays false
      // so leaving and revisiting /songs retries from scratch instead of
      // being stuck with a silently incomplete catalog forever.
      console.error('[library] Failed to load the rest of the song catalog:', error)
    }
  },

  /** Manual "rescan library" trigger (see SettingsView.vue) — unlike the
   * automatic paths above, always actually refetches regardless of
   * CACHE_TTL_MS, and reports progress via songScanProgress so the UI
   * can show a real bar instead of an indeterminate spinner. Mainly
   * useful for Jellyfin: the automatic background refresh already keeps
   * data eventually current, but only notices new music after
   * CACHE_TTL_MS (or the next full cold load) — this is for "I just
   * added an album and want Beacon to see it now." Albums/artists are
   * refetched too (force=true), just without their own progress bar —
   * on any server tested so far they're fast enough not to need one. */
  async refreshLibrary(): Promise<void> {
    const client = this.client()
    const PAGE_SIZE = songPageSize()
    this.songScanProgress = { loaded: 0, total: null }
    try {
      const fresh = await fetchSongPages(client, PAGE_SIZE, (progress) => {
        this.songScanProgress = progress
      })
      this.put('songs', '', fresh)
      this.allSongsLoaded = true
      await saveLibraryCacheField('songs', fresh)
    } finally {
      this.songScanProgress = null
    }
    await Promise.all([this.fetchAlbums(true), this.fetchArtists(true)])
  },
}
