/** The library store's state - see stores/library.ts. */
import type { Album, Artist, Playlist, RadioStation, Song } from '@/types/library'
import type { FolderMembership } from '@/services/library/folderScope'

export interface LibraryState {
  // The whole catalogue, whatever libraries are selected - lookups by id
  // (the queue, a playlist, a link) must find a song from any of them.
  // Browsing reads the visible* getters instead.
  artists: Artist[]
  albums: Album[]
  allSongs: Song[]
  allSongsLoaded: boolean
  folderMembership: FolderMembership[]
  /** Ticks when a linked server's songs, albums or artists have arrived. */
  linkedArrivals: number
  // Non-null only while refreshLibrary()'s manual "rescan" is actively
  // paging through the song catalog — drives SettingsView's progress bar.
  // `total` stays null on a real Subsonic/Navidrome server (no such
  // concept there — see SubsonicClient.search3()), so the UI falls back to
  // an indeterminate bar in that case.
  songScanProgress: { loaded: number; total: number | null } | null
  /** A server-side library scan this app started, and how far it has got:
   * Navidrome counts processed items, the Jellyfin and Plex bridges report
   * a percentage, and a server may report neither (see SettingsView's own
   * label). Kept here rather than in the view that starts it because a
   * scan outlives that view - a Plex scan runs for minutes, and nobody
   * stays on the settings page for it. */
  scanning: boolean
  /** The one library this app asked to scan, null for all of them or for
   * a scan it did not start. */
  scanFolder: string | null
  /** The server the scan runs on, '' for the main one. */
  scanServer: string
  scanCount: number | null
  scanPercent: number | null
  /** Ticks when a scan has finished and when a play has reached the
   * server - the two moments Home's lists can have changed under it, for
   * it to watch. */
  scansFinished: number
  playsNoted: number
  playlists: Playlist[]
  radioStations: RadioStation[]
  starred: { artists: Artist[]; albums: Album[]; songs: Song[] }
  searchResults: { artists: Artist[]; albums: Album[]; songs: Song[] }
  /** Whether search() matches whole words only — the search page's own
   * switch, mirrored from services/textSearch.ts's app-wide mode. */
  searchExact: boolean
  // Per-album cache for fetchAlbum() — list-level Album entries (from
  // fetchAlbums()/getAlbumList2) don't carry a full song list, so opening
  // a single album always needs its own getAlbum(id) call regardless.
  albumCache: Record<string, Album>
  artistCache: Record<string, Artist>
  // Count of in-flight withLoading() calls rather than a plain boolean —
  // several independent fetches commonly run concurrently (e.g. HomeView's
  // created() fires 4+ of them at once), and a shared boolean would flip to
  // false as soon as the *first* one finishes even though others are still
  // in flight. See the `loading` getter in stores/library.ts.
  loadingCount: number
  error: string | null
}

/** A playlist as "Add to playlist" lists it. `note` says why it cannot take
 * the songs in question, null when it can. */
export interface PlaylistChoice {
  playlist: Playlist
  note: string | null
}
