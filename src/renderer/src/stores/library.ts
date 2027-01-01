import { defineStore } from 'pinia'
import { i18n } from '@/i18n'
import { useLibraryFoldersStore } from './libraryFolders'
import { useLinkedServersStore } from './linkedServers'
import { followSongFields, pickRaw, rawList } from '@/services/library/rawPass'
import { SpellingCounter, genreKey, genresOf } from '@/services/library/songGenres'
import type { Album, Artist, Genre, Playlist, Song, SongCredit } from '@/types/library'
import {
  artistNameKey,
  creditedNames,
  isVariousArtists,
  splitCredit,
  type CreditPart,
} from '@/services/artistCredits'
import {
  artistStatsByName,
  artistStatsKey,
  type ArtistStats,
  type ArtistStatsOf,
} from '@/services/library/artistStats'
import {
  guestsAmong,
  mergeArtists,
  namesakesAmong,
  type Namesakes,
} from '@/services/library/mergeArtists'
import { mergeByName } from '@/services/library/mergeServers'
import { isMapped, scopeFilter, type Coverage } from '@/services/library/folderScope'
import { serverOf } from '@/services/serverIds'
import { soundsLikeYouPool } from '@/services/library/soundsLikeYou'
import { exactMatchingEnabled } from '@/services/textSearch'
import { coreActions } from './library/core'
import { linkedActions } from './library/linked'
import { folderActions } from './library/folders'
import { scanActions } from './library/scan'
import { catalogActions } from './library/catalog'
import { playlistActions } from './library/playlists'
import { searchActions } from './library/search'
import { favoriteActions } from './library/favorites'
import { radioActions } from './library/radio'
import type { LibraryContext } from './library/context'
import type { LibraryState, PlaylistChoice } from './library/state'

// Kept importable from here, where they have always been.
export { TOP_SONGS_LIMIT } from './library/catalog'
export { clearLibraryCache } from '@/services/library/libraryCache'
export type { FolderMembership } from '@/services/library/folderScope'
export type { PlaylistChoice } from './library/state'

// Up to four columns of five on Home, on an ultrawide; TopSongsList shows
// fewer on a narrower window.
export const HOME_TOP_SONGS = 20

export const useLibraryStore = defineStore('library', {
  state: (): LibraryState => ({
    artists: [],
    albums: [],
    allSongs: [],
    allSongsLoaded: false,
    folderMembership: [],
    songScanProgress: null,
    scanning: false,
    scanFolder: null,
    scanServer: '',
    linkedArrivals: 0,
    scanCount: null,
    scanPercent: null,
    scansFinished: 0,
    playsNoted: 0,
    playlists: [],
    radioStations: [],
    starred: { artists: [], albums: [], songs: [] },
    searchResults: { artists: [], albums: [], songs: [] },
    searchExact: exactMatchingEnabled(),
    albumCache: {},
    artistCache: {},
    loadingCount: 0,
    error: null,
  }),

  getters: {
    /** Changes whenever what the scoped getters let through changes: another
     * choice of libraries, or the membership map arriving for the current
     * one - until then they let everything through, so whatever was drawn
     * from them in the first seconds after a start has to be drawn again. */
    scopeKey(): string {
      const folders = useLibraryFoldersStore()
      const mapped = isMapped(this.folderMembership, folders.coverage(folders.active))
      const key = folders.active.join(',') + (this.albumInScope && mapped ? '' : '?')
      return this.linkedArrivals ? `${key}#${this.linkedArrivals}` : key
    },
    /** Whether an album is in the selected libraries; null when all are
     * shown. */
    albumInScope(state): ((albumId: string) => boolean) | null {
      return scopeFilter(
        state.folderMembership,
        useLibraryFoldersStore(),
        (entry) => entry.albumIds,
      )
    },
    artistInScope(state): ((artistId: string) => boolean) | null {
      return scopeFilter(
        state.folderMembership,
        useLibraryFoldersStore(),
        (entry) => entry.artistIds,
      )
    },
    /** The catalogue as browsing shows it: only the selected libraries. */
    visibleSongs(state): Song[] {
      const inScope = this.albumInScope
      if (!inScope) return state.allSongs
      return pickRaw(state.allSongs, (songs) => songs.filter((song) => inScope(song.albumId)))
    },
    visibleAlbums(state): Album[] {
      const inScope = this.albumInScope
      const albums = inScope ? state.albums.filter((album) => inScope(album.id)) : state.albums
      return useLinkedServersStore().servers.length ? mergeByName(albums) : albums
    },
    visibleArtists(state): Artist[] {
      const inScope = this.artistInScope
      return this.asOneList(
        inScope ? state.artists.filter((artist) => inScope(artist.id)) : state.artists,
      )
    },
    /** The playlists of the servers whose libraries are shown. A playlist
     * belongs to a server, not to one of its libraries: picking some of a
     * server's libraries keeps all of its playlists. */
    visiblePlaylists(state): Playlist[] {
      const folders = useLibraryFoldersStore()
      if (!folders.active.length) return state.playlists
      const shown = new Set(folders.sources.map((source) => source.server))
      return state.playlists.filter((playlist) => shown.has(serverOf(playlist.id)))
    },
    /** Every artist once, whatever libraries are selected. */
    mergedArtists(state): Artist[] {
      return this.asOneList(state.artists)
    },
    starredArtists(state): Artist[] {
      return this.asOneList(state.starred.artists)
    },
    /** Artists of several servers, each once and by name. */
    asOneList(): (artists: Artist[]) => Artist[] {
      const several = useLinkedServersStore().servers.length > 0
      return (artists) => (several ? mergeByName(mergeArtists(artists)) : artists)
    },
    /** For party guests: only albums in the given libraries, and strictly -
     * an album no library claims is not let through, nor is anything while
     * the map is missing. None given is all of the main server's and never a
     * linked one's: linking a private server must not open it to everybody
     * with the invite. Null with nothing to keep out. */
    albumInFolders(state): (folders: string[]) => ((albumId: string) => boolean) | null {
      return (ids) => {
        const folders = useLibraryFoldersStore()
        if (!ids.length) {
          return folders.groups.length > 1 ? (albumId) => !serverOf(albumId) : null
        }
        const covered: Coverage = folders.coverage(ids)
        const allowed = new Set<string>()
        for (const entry of state.folderMembership) {
          if (ids.includes(entry.id)) for (const id of entry.albumIds) allowed.add(id)
        }
        // With one server "all of it" still goes by the map, as ever.
        const whole = (albumId: string) =>
          folders.groups.length > 1 && covered.get(serverOf(albumId)) === 'all'
        return (albumId) => whole(albumId) || allowed.has(albumId)
      }
    },
    /** An artist's own albums, narrowed to the selected libraries - or all
     * of them when none is in there, which is how a page opened from
     * somewhere unfiltered (a playlist, the queue) stays useful. */
    albumsInScope(): (albums: Album[]) => Album[] {
      return (albums) => {
        const inScope = this.albumInScope
        const scoped = inScope ? albums.filter((album) => inScope(album.id)) : albums
        return scoped.length ? scoped : albums
      }
    },
    /** The name of the library an album is in, for its header while every
     * library is shown; null when there is nothing to tell apart. */
    albumLibraryName(state): (albumId: string) => string | null {
      const folders = useLibraryFoldersStore()
      return (albumId) => {
        if (!folders.choosable || folders.active.length === 1) return null
        const group = folders.groups.find((entry) => entry.server === serverOf(albumId))
        if (group?.folders.length === 1) return group.folders[0]!.name
        const entry = state.folderMembership.find((membership) =>
          membership.albumIds.includes(albumId),
        )
        const name = folders.labelledFolders.find((folder) => folder.id === entry?.id)?.name
        return name ?? (group?.name || null)
      }
    },
    /**
     * What the artist list shows about each artist beyond what the server
     * sends: how many tracks they are credited on, plays, years and so on.
     * See services/library/artistStats.ts; artistStatsOf() looks one up.
     *
     * Counted here rather than read off the server, because no server we
     * speak to reports it: Subsonic's ArtistID3 carries albumCount and
     * nothing more, and albums are exactly what the artists this is for do
     * not have. The catalogue is already in memory (App.vue asks for it on
     * startup, and it is cached in IndexedDB), so this costs one pass over
     * it and no request at all - and unlike a server count it includes the
     * compilations and guest spots, which is the whole reason anyone wants
     * the number.
     */
    artistStatsByName(): Map<string, ArtistStats> {
      const compilations = rawList(this.albums).filter(({ artist }) =>
        creditedNames(artist).some(isVariousArtists),
      )
      return artistStatsByName(
        this.visibleSongs,
        this.namesakes,
        new Set(compilations.map(({ id }) => id)),
      )
    },
    namesakes(state): Namesakes {
      return namesakesAmong([...state.artists, ...guestsAmong(state.allSongs, state.artists)])
    },
    /** Whether the name alone may find somebody else. The server's word for
     * it counts too: a page opened by its address is ahead of the lists. */
    sharesName(): (artist: Artist) => boolean {
      return (artist) => !!artist.disambiguation || this.namesakes.has(artistNameKey(artist.name))
    },
    /** The MusicBrainz id of an artist who shares the name with another, for
     * asking other services about the right one. Undefined for everybody
     * else, whom they find by name. */
    namesakeMbid(state): (artistId: string | null | undefined) => string | undefined {
      return (artistId) => {
        const artist = state.artists.find(({ id }) => id === artistId)
        return artist && this.namesakes.has(artistNameKey(artist.name))
          ? artist.musicBrainzId
          : undefined
      }
    },
    /** An artist's figures. Null until the catalogue is loaded, so that "not
     * counted yet" is not shown as zero, and for one no song credits.
     * The figures are read inside the function: counting them goes over every
     * song, which a view that only hands this on should not pay for. */
    artistStatsOf(state): ArtistStatsOf {
      if (!state.allSongsLoaded) return () => null
      return (artist) => this.artistStatsByName.get(artistStatsKey(artist, this.namesakes)) ?? null
    },
    /** Every artist's id by name, for splitCredit() - how a credit on a
     * song turns into one link per performer. By server: a song's artists
     * are the ones on its own. */
    artistIdsByServer(state): Map<string, Map<string, string>> {
      const servers = new Map<string, Map<string, string>>()
      for (const artist of state.artists) {
        const server = serverOf(artist.id)
        let ids = servers.get(server)
        if (!ids) servers.set(server, (ids = new Map()))
        ids.set(artistNameKey(artist.name), artist.id)
      }
      return servers
    },
    /** A song's artist line split into its performers - splitCredit()
     * against the loaded artist list. `credits` are the song's own. */
    artistCredit(): (
      credit: string,
      artistId?: string | null,
      credits?: readonly SongCredit[],
    ) => CreditPart[] {
      return (credit, artistId = null, credits = []) => {
        const ids = this.artistIdsByServer.get(serverOf(artistId)) ?? new Map<string, string>()
        // Of several artists of one name, the one the server means.
        const meant = new Map<string, string>()
        for (const name of creditedNames(credit)) {
          const people = this.namesakes.get(name)
          const id = [
            credits.find((entry) => artistNameKey(entry.name) === name)?.id,
            artistId,
          ].find((id) => id && people?.some((person) => person.ids.has(id)))
          if (id) meant.set(name, id)
        }
        if (!meant.size) return splitCredit(credit, ids, artistId)
        return splitCredit(
          credit,
          {
            has: (name) => meant.has(name) || ids.has(name),
            get: (name) => meant.get(name) ?? ids.get(name),
          },
          artistId,
        )
      }
    },
    /** Home's most played songs, from the catalogue rather than the
     * server. There is no "most played songs" endpoint, and the stand-in
     * this replaced - the songs on the twenty most played *albums* - cost
     * 21 requests and missed a favourite on an album that is otherwise
     * rarely played. notePlayed() counts a play here as it happens, so the
     * list moves while the music does. */
    mostPlayedSongs(): Song[] {
      followSongFields(['playCount'])
      return pickRaw(this.visibleSongs, (songs) =>
        songs
          .filter((song) => song.playCount > 0)
          .sort((a, b) => b.playCount - a.playCount)
          .slice(0, HOME_TOP_SONGS),
      )
    },
    /** What "Sounds like you" draws its seeds from, on Home and in the
     * playlist builder. The main server's: one mix compares the songs of
     * one server, and whether AudioMuse is there is asked for that one. */
    soundsLikeYouPool(): Song[] {
      return soundsLikeYouPool(
        pickRaw(this.visibleSongs, (songs) => songs.filter((song) => !serverOf(song.id))),
      )
    },
    loading: (state): boolean => state.loadingCount > 0,
    /** What "Add to playlist" offers. Not filtered by owner: Jellyfin and
     * Plex playlists carry none, and those are still the user's own. */
    playlistsAcceptingSongs: (state): Playlist[] =>
      state.playlists.filter((playlist) => !playlist.readonly),
    /** The same for songs on `server` (null for several): a playlist holds
     * only its own server's. Those that cannot take them come last. */
    playlistChoices(): (server: string | null) => PlaylistChoice[] {
      return (server) => {
        const fits = (playlist: Playlist) => serverOf(playlist.id) === server
        const others = this.playlistsAcceptingSongs.filter((playlist) => !fits(playlist))
        return [
          ...this.playlistsAcceptingSongs
            .filter(fits)
            .map((playlist) => ({ playlist, note: null })),
          ...others.map((playlist) => ({
            playlist,
            note: i18n.global.t('playlists.otherServer', {
              server: useLinkedServersStore().nameOf(serverOf(playlist.id)),
            }),
          })),
        ]
      }
    },
    /** Derived from allSongs rather than its own fetch — every field a
     * Genre needs (name, songCount, distinct albumCount) is already right
     * there on each song, so a whole separate getGenres.view round trip
     * (and cache entry) would just be duplicating data we're loading
     * anyway. See fetchGenres(), which just makes sure allSongs is
     * populated first. */
    genres(): Genre[] {
      const counter = new SpellingCounter()
      const albumIds = new Map<string, Set<string>>()
      for (const song of rawList(this.visibleSongs)) {
        for (const name of genresOf(song)) {
          counter.add(name)
          const key = genreKey(name)
          const albums = albumIds.get(key)
          if (albums) albums.add(song.albumId)
          else albumIds.set(key, new Set([song.albumId]))
        }
      }
      return counter.totals().map(({ key, name, count }) => ({
        name,
        albumCount: albumIds.get(key)!.size,
        songCount: count,
      }))
    },
  },

  actions: {
    ...coreActions,
    ...linkedActions,
    ...folderActions,
    ...scanActions,
    ...catalogActions,
    ...playlistActions,
    ...searchActions,
    ...favoriteActions,
    ...radioActions,
  },
})

// The action files type `this` from LibraryContext, written out by hand
// (see stores/library/context.ts). This keeps it honest: the store Pinia
// builds has to still be one, or type-check fails here.
type MustBeTrue<T extends true> = T
export type StoreMatchesContext = MustBeTrue<
  ReturnType<typeof useLibraryStore> extends LibraryContext ? true : false
>
