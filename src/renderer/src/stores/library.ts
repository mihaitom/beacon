import { defineStore } from 'pinia'
import { toRaw } from 'vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { useAuthStore } from './auth'
import { useLibraryFoldersStore } from './libraryFolders'
import { useLinkedServersStore } from './linkedServers'
import { SubsonicClient, type PlaylistChanges } from '@/services/subsonic/client'
import { accountScopedKey, getAccountKey } from '@/services/accountKey'
import {
  clearLibraryFields,
  LEGACY_CACHE_KEY,
  readLibraryField,
  writeLibraryField,
  type StoredLibraryField,
} from '@/services/library/libraryCacheStore'
import type { Album, Artist, Genre, Playlist, RadioStation, Song } from '@/types/library'
import {
  artistNameKey,
  creditsArtist,
  splitCredit,
  type CreditPart,
} from '@/services/artistCredits'
import { resolveTracks } from '@/services/library/lastfmMatcher'
import { overlapOf, type Overlap } from '@/services/library/duplicates'
import {
  artistStatsByName,
  artistStatsKey,
  type ArtistStats,
  type ArtistStatsOf,
} from '@/services/library/artistStats'
import {
  artistIds,
  entriesOf,
  mergeArtist,
  mergeArtists,
  namesakesAmong,
  type Namesakes,
} from '@/services/library/mergeArtists'
import {
  interleave,
  mergeAlbumLists,
  mergeByName,
  serverPart,
  withServerPart,
  type AlbumListType,
} from '@/services/library/mergeServers'
import { serverOf } from '@/services/serverIds'
import { pickRediscoverSongs } from '@/services/library/rediscover'
import { soundsLikeYouPool } from '@/services/library/soundsLikeYou'
import {
  exactMatchingEnabled,
  rankByMatch,
  setExactMatching,
  type MatchOptions,
} from '@/services/textSearch'

// Default cap for fetchTopSongsForArtist() below — exported so
// ArtistDetailView.vue's "Show all" toggle can tell whether an artist
// actually has more songs than that cap without duplicating the number.
export const TOP_SONGS_LIMIT = 10

// Up to four columns of five on Home, on an ultrawide; TopSongsList shows
// fewer on a narrower window.
export const HOME_TOP_SONGS = 20

// Dedupes concurrent fetchAllSongs() calls — fetchAlbum()'s derived path
// (and things that fan out into many fetchAlbum() calls at once, like
// fetchTopSongsForArtist()'s Promise.all) can all end up awaiting this at
// the same moment; without this they'd each see allSongsLoaded still false
// and kick off their own redundant parallel fetch of the whole catalog.
let fetchAllSongsPromise: Promise<void> | null = null

// How much of a local search the results page renders per kind. Songs get
// the larger share because that is the list people scan; albums and artists
// are a handful of tiles above it. Bounded because the whole answer is
// rendered at once - a common first name matches more than this in any real
// library, and nothing on the page says the list was cut short.
const SEARCH_SONG_LIMIT = 100
const SEARCH_ALBUM_LIMIT = 40
const SEARCH_ARTIST_LIMIT = 40

// Whether the top-bar search matches whole words only, remembered across
// visits. The mode itself lives in services/textSearch.ts, since every filter
// field follows it too; this is only the copy the search page's switch binds
// to. Not account-scoped: it is a property of the search box, not of who is
// signed in.

// The library data that's expensive to fetch in full but rarely changes
// between app launches. One record per kind (see
// services/library/libraryCacheStore.ts for why it is IndexedDB and no
// longer one localStorage blob), keyed per account.
type LibraryCacheField = 'songs' | 'artists' | 'albums' | 'playlists' | 'folders'

const CACHE_FIELDS: LibraryCacheField[] = ['songs', 'artists', 'albums', 'playlists', 'folders']

/** Which albums and artists one library holds. No server says which library
 * a song or album is in, so this is asked library by library and kept
 * beside the catalogue, which itself stays whole. */
export interface FolderMembership {
  id: string
  albumIds: string[]
  artistIds: string[]
}

interface LibraryCacheTypes {
  songs: Song
  artists: Artist
  albums: Album
  playlists: Playlist
  folders: FolderMembership
}

// How long a cached field is used without a background refresh behind it.
//
// An hour for a Subsonic/Navidrome server, where re-fetching the catalog is
// a handful of quick calls. Far longer for Jellyfin, where it is not: a
// 20k-track catalog is ~18s of scanning there against ~2s for Navidrome
// (see fetchAllSongsNow()) — paid on every app start outside the window, in
// the background, while the user is trying to browse. Jellyfin 12 cut that
// down from minutes, but the gap is still wide enough to keep the day. A library's contents do
// not change hourly, and the parts that do have their own paths: the manual
// rescan in Settings (reloadAfterScan()) and a forced fetchAlbums(true).
const CACHE_TTL_MS = 60 * 60 * 1000
const JELLYFIN_CACHE_TTL_MS = 24 * 60 * 60 * 1000

/** Playlists do not belong under the TTL above, and inheriting it is what
 * made one created, renamed or deleted anywhere else keep showing its old
 * self for an hour (a day on Jellyfin). That TTL is priced for the
 * catalog: re-reading 20k tracks is seconds of paging. A playlist list is
 * one call returning a few dozen rows, and it is the collection that
 * actually changes - from this app, from a phone, from the server's own
 * web UI.
 *
 * Not zero, though. Every track context menu warms its playlist picker
 * with an unforced fetchPlaylists() (see SongRow.vue), so zero would put a
 * request behind every right-click. Half a minute is short enough that a
 * change made elsewhere appears while you are still looking at the page,
 * and long enough that browsing does not drum on the server. Your own
 * changes never wait for it: every mutation writes both the list and its
 * cache itself. */
const PLAYLISTS_TTL_MS = 30 * 1000

const FIELD_TTL_MS: Partial<Record<LibraryCacheField, number>> = {
  playlists: PLAYLISTS_TTL_MS,
}

/** Bumped when the *shape* of a field's cached items changes, so data
 * written by an older Beacon is refetched instead of being read by code
 * expecting a field it does not carry. Only the listed fields are
 * invalidated, and only once — a record with no schema was written before
 * this existed. Artists and albums went to 2 together, both gaining the sort
 * name the A-Z jump bar files by; albums to 3 for `created`, which the album
 * list's "recently added" order sorts by. */
const CACHE_SCHEMA: Partial<Record<LibraryCacheField, number>> = {
  artists: 2,
  albums: 3,
}
const BASE_CACHE_SCHEMA = 1

function cacheSchema(field: LibraryCacheField): number {
  return CACHE_SCHEMA[field] ?? BASE_CACHE_SCHEMA
}

function cacheTtl(field: LibraryCacheField, server: string): number {
  const perField = FIELD_TTL_MS[field]
  if (perField !== undefined) return perField
  return useLinkedServersStore().typeOf(server) === 'jellyfin'
    ? JELLYFIN_CACHE_TTL_MS
    : CACHE_TTL_MS
}

/** Per-account record key — song and album ids are only unique within one
 * media server, same reasoning as every other account-scoped store. Each
 * linked server (`server`) has records of its own. */
function fieldKey(field: LibraryCacheField, server = ''): string {
  const account = getAccountKey()
  const name = server ? `${server}::${field}` : field
  return account ? `${account}::${name}` : name
}

function isFresh(field: LibraryCacheField, fetchedAt: number, server = ''): boolean {
  return Date.now() - fetchedAt < cacheTtl(field, server)
}

async function readCacheField<K extends LibraryCacheField>(
  field: K,
  server = '',
): Promise<StoredLibraryField<LibraryCacheTypes[K]> | null> {
  await migrateLegacyCache()
  const record = await readLibraryField<LibraryCacheTypes[K]>(fieldKey(field, server))
  // Written by an older Beacon, before the items carried the fields this
  // version reads — see CACHE_SCHEMA. Treated as no cache at all, so the
  // caller refetches it.
  if (record && (record.schema ?? BASE_CACHE_SCHEMA) < cacheSchema(field)) return null
  return record
}

/** IndexedDB structured-clones what it stores, and a reactive proxy cannot be
 * cloned - so the store's own state (or an item read out of it) has to go in
 * raw. Otherwise the write fails quietly and the cache keeps the old list. */
function saveLibraryCacheField<K extends LibraryCacheField>(
  field: K,
  value: LibraryCacheTypes[K][],
  server = '',
): Promise<void> {
  const raw = toRaw(value).map((item) => toRaw(item))
  return writeLibraryField(fieldKey(field, server), raw, Date.now(), cacheSchema(field))
}

/** Moves an existing localStorage blob into the store, once per account per
 * app run, and takes the old key with it — without this, upgrading would
 * throw away a cache that costs minutes to rebuild on a Jellyfin server.
 * Each field keeps its real age, so one that was already stale still gets
 * its background refresh rather than looking freshly fetched. */
let migrationInFlight: Promise<void> | null = null

function migrateLegacyCache(): Promise<void> {
  // Deduped only while it is actually running, not remembered afterwards:
  // a finished migration leaves no key behind, so a later call is one
  // localStorage read that finds nothing. Remembering it instead would
  // mean the *next account* to log in never gets its own blob carried
  // over, since that key is account-scoped and this store outlives any one
  // login.
  if (!migrationInFlight) {
    migrationInFlight = runLegacyMigration().finally(() => {
      migrationInFlight = null
    })
  }
  return migrationInFlight
}

async function runLegacyMigration(): Promise<void> {
  const key = accountScopedKey(LEGACY_CACHE_KEY)
  let legacy: Record<string, unknown>
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return
    legacy = JSON.parse(raw) as Record<string, unknown>
  } catch {
    return
  }
  const fetchedAt = (legacy.fetchedAt ?? {}) as Partial<Record<LibraryCacheField, number>>
  for (const field of CACHE_FIELDS) {
    const items = legacy[field]
    if (Array.isArray(items)) writeLibraryField(fieldKey(field), items, fetchedAt[field] ?? 0)
  }
  try {
    localStorage.removeItem(key)
  } catch {
    // Storage disabled between the read and now — a later run would simply
    // copy the same fields again, which costs nothing.
  }
}

function clearServerCache(server: string): Promise<void> {
  return clearLibraryFields(CACHE_FIELDS.map((field) => fieldKey(field, server)))
}

/** Called from authStore.logout() — a different account's library shouldn't
 * leak into whoever logs in next, same reasoning as clearPersistedPlayback(). */
export function clearLibraryCache(): Promise<void> {
  const servers = useLinkedServersStore().keys
  const cleared = Promise.all(servers.map(clearServerCache)).then(() => {})
  try {
    localStorage.removeItem(accountScopedKey(LEGACY_CACHE_KEY))
  } catch {
    // Nothing to clean up if storage isn't available in the first place.
  }
  return cleared
}

/** Song catalogue pages go out one after another, so the size trades how
 * fast the first tracks appear against how long the whole catalog takes.
 * Measured on Jellyfin 12.0.0, 20k tracks: 200 puts data on screen after
 * 0.3s but needs 33s in total, 1000 needs 0.9s and 18s. On the ~7x slower
 * 10.11.11 that same 1000 costs about 9s before anything shows, which is
 * what 200 was picked to avoid — knowingly given up here rather than
 * branching on the server version, since 12 is where this is measured and
 * 10.x is on its way out. */
function songPageSize(server = ''): number {
  return useLinkedServersStore().typeOf(server) === 'jellyfin' ? 1000 : 3000
}

/** Smaller pages for Jellyfin mean a faster first paint. Deliberately not
 * raised alongside songPageSize(): these pages go out
 * ALBUM_PAGE_CONCURRENCY at a time rather than one after another, so the
 * per-request overhead a bigger page would save is already overlapped away
 * here. */
function albumPageSize(server = ''): number {
  return useLinkedServersStore().typeOf(server) === 'jellyfin' ? 200 : 500
}

/** Fetches every page of the flat song catalog (search3 with an empty
 * query) and returns it as one array — used for the cache-refresh path in
 * fetchAllSongs(), where nothing should touch reactive state until the
 * whole thing is done (see that method's comment for why). `onProgress`,
 * given, fires after each page — only refreshLibrary()'s manual "rescan"
 * trigger actually uses it (to drive a progress bar); the routine
 * background refresh ignores it, same as it ignores loaded/total either
 * way. `totalRecordCount` is only ever non-null when a Jellyfin bridge
 * answered (see SubsonicClient.search3()'s comment) — a real Subsonic/
 * Navidrome server leaves total unknown throughout. */
async function fetchSongPages(
  client: SubsonicClient,
  pageSize: number,
  onProgress?: (progress: { loaded: number; total: number | null }) => void,
): Promise<Song[]> {
  let all: Song[] = []
  let offset = 0
  while (true) {
    const page = await client.search3('', pageSize, 0, 0, offset)
    if (page.songs.length === 0) break
    all = all.concat(page.songs)
    onProgress?.({ loaded: all.length, total: page.totalRecordCount })
    if (page.songs.length < pageSize) break
    offset += pageSize
  }
  return all
}

/** Fetches the full album catalog page by page via getAlbumList2 — its own
 * request, deliberately not derived from allSongs. Deriving would mean
 * AlbumsView (a plain browse grid) has to wait for the entire song catalog
 * just to show album cards, which is a needless latency regression for
 * something getAlbumList2 already answers directly and quickly.
 *
 * `onPage`, given, fires after each page arrives — fetchAlbums() uses it to
 * render (and drop its loading skeleton for) the first page as soon as it's
 * in, instead of blocking on the whole catalog first. getAlbumList2 has no
 * total-count field to fan pages out in parallel, so this stays sequential
 * — on a large library (say 6000 albums / 12 pages at Subsonic's 500-item
 * page size), that used to mean the grid sat on a skeleton for as long as
 * *all twelve* round trips combined took, even though only the first page's
 * worth is needed to show anything at all. */
// How many album pages to have in flight at once, after the first.
//
// getAlbumList2 caps out at 500 albums per call, so a large library is a
// fixed number of round trips no matter what — 12 of them for 6000 albums.
// Waiting for each before asking for the next made that 12 times the
// latency of one: every page crosses the reverse proxy, connect, and the
// media server, and on a remote deployment that is a few hundred
// milliseconds each, all of it spent idle rather than working.
//
// Four, not more: this is the API, not artwork, so the burst is nothing
// like the one CoverArt.vue's own limit exists for (a dozen image fetches
// per screenful) — but it still crosses the same proxy, and four wide turns
// those 12 trips into 3 waves, which is most of the win. The cost of
// guessing wrong is bounded and small: the last wave asks for up to three
// pages past the end of the library, and an empty getAlbumList2 is the
// cheapest answer the server has.
const ALBUM_PAGE_CONCURRENCY = 4

async function fetchAlbumPages(
  client: SubsonicClient,
  pageSize: number,
  onPage?: (page: Album[]) => void,
  folders: string[] = [],
): Promise<Album[]> {
  // The first page on its own: it is what paints the view (see
  // fetchAlbums()'s no-cache branch), so nothing else should be competing
  // with it, and until it comes back there is no way to know whether there
  // is a second one at all.
  const first = await client.getAlbumList2('alphabeticalByName', pageSize, 0, folders)
  onPage?.(first)
  if (first.length < pageSize) return first

  const all = [...first]
  let offset = pageSize
  for (;;) {
    const wave = await Promise.all(
      Array.from({ length: ALBUM_PAGE_CONCURRENCY }, (_, index) =>
        client.getAlbumList2('alphabeticalByName', pageSize, offset + index * pageSize, folders),
      ),
    )
    // Emitted in page order, not completion order — the list is
    // alphabetical, and the view appends what it is handed.
    for (const page of wave) {
      if (page.length === 0) return all
      all.push(...page)
      onPage?.(page)
      if (page.length < pageSize) return all
    }
    offset += ALBUM_PAGE_CONCURRENCY * pageSize
  }
}

/** Retries `fetcher` on failure, waiting `delayMs` between attempts — covers
 * transient failures right at app start (server/network/local proxy not
 * fully up yet), exactly the window cachedFetch()'s and fetchAllSongsNow()'s
 * background refresh run in. Without this, a single early failure leaves
 * whatever's already showing (stale cache, or nothing) stuck for the rest of
 * the session, since neither of those callers gets another chance to retry
 * on their own — see both functions below. */
async function withRetry<T>(fetcher: () => Promise<T>, attempts = 3, delayMs = 2000): Promise<T> {
  let lastError: unknown
  for (let attempt = 0; attempt < attempts; attempt++) {
    try {
      return await fetcher()
    } catch (error) {
      lastError = error
      if (attempt < attempts - 1) await new Promise((resolve) => setTimeout(resolve, delayMs))
    }
  }
  throw lastError
}

const SEEN_FOLDERS_KEY = 'beacon.library-folders-seen'

/** Whether the server lists other libraries than at the last start, and
 * remembers the new list. An empty list says nothing - the server does not
 * know the call, or it failed - so it neither counts nor is kept. */
function foldersChangedSinceLastStart(ids: string[]): boolean {
  if (!ids.length) return false
  const now = [...ids].sort().join(',')
  try {
    const key = accountScopedKey(SEEN_FOLDERS_KEY)
    const before = localStorage.getItem(key)
    localStorage.setItem(key, now)
    return before !== null && before !== now
  } catch {
    return false
  }
}

/** One library's albums and artists, for the membership map. */
async function fetchMembership(client: SubsonicClient, folder: string): Promise<FolderMembership> {
  const [albums, artists] = await Promise.all([
    fetchAlbumPages(client, albumPageSize(serverOf(folder)), undefined, [folder]),
    client.getArtists([folder]),
  ])
  return {
    id: folder,
    albumIds: albums.map((album) => album.id),
    artistIds: artists.map((artist) => artist.id),
  }
}

type Coverage = Map<string, 'all' | Set<string>>

/** A filter over ids for the active selection, or null when nothing is
 * filtered. An id no library claims passes: the map is fetched separately
 * from the catalogue and can be older than it, and an album scanned in
 * since is better shown than missing until the next refresh. A server none
 * of whose libraries is selected needs no map: its ids say where they are. */
function scopeFilter(
  membership: FolderMembership[],
  ids: (entry: FolderMembership) => string[],
): ((id: string) => boolean) | null {
  const folders = useLibraryFoldersStore()
  if (!folders.active.length) return null
  const covered = folders.coverage(folders.active)
  const hidden = folders.groups.some((group) => !covered.has(group.server))
  if (!hidden && !isMapped(membership, covered)) return null
  const inSelection = new Set<string>()
  const claimed = new Set<string>()
  for (const entry of membership) {
    const chosen = covered.get(serverOf(entry.id))
    if (!(chosen instanceof Set)) continue
    for (const id of ids(entry)) {
      claimed.add(id)
      if (chosen.has(entry.id)) inSelection.add(id)
    }
  }
  return (id) => covered.has(serverOf(id)) && (inSelection.has(id) || !claimed.has(id))
}

/** Whether it is known what the libraries of each partly selected server
 * hold. */
function isMapped(membership: FolderMembership[], covered: Coverage): boolean {
  return [...covered].every(
    ([server, chosen]) =>
      chosen === 'all' || membership.some((entry) => serverOf(entry.id) === server),
  )
}

// Home waits for every server's answer. One that is switched off must not
// hold up the others' for as long as it takes to give up on it.
const LINKED_PATIENCE_MS = 4000

/** A linked server's answer, or `fallback` if it fails or takes too long. */
async function answerOr<T>(answer: Promise<T>, fallback: T): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const patience = new Promise<T>((resolve) => {
    timer = setTimeout(() => resolve(fallback), LINKED_PATIENCE_MS)
  })
  try {
    return await Promise.race([answer, patience])
  } catch (error) {
    console.warn('[library] A linked server did not answer:', error)
    return fallback
  } finally {
    clearTimeout(timer)
  }
}

/** The lists that exist once per server. Which of them have been asked for
 * at all, so that a server linked later brings the same ones. */
const wantedFields = new Set<LibraryCacheField>()
/** A linked server's lists on their way, and those that have arrived (by
 * fieldKey()). A failed one is neither, and tried again on the next visit. */
const linkedLoads = new Map<string, { shown: Promise<void>; done: Promise<void> }>()
const linkedLoaded = new Set<string>()

/** Whether the main server's part of a list is there; it always comes first. */
function hasMain(list: readonly { id: string }[]): boolean {
  return list.length > 0 && !serverOf(list[0]!.id)
}

/** Shows a cached value instantly (if there is one) while `fetcher` refreshes
 * it in the background — unless the cache is still within CACHE_TTL_MS, in
 * which case it's shown as-is with no refetch at all (see
 * LibraryCacheSnapshot.fetchedAt's comment for why this matters). Updates
 * both state (via `onResult`) and the cache once a refresh actually runs —
 * a no-op visually unless something actually changed since. Falls back to a
 * plain withLoading()-wrapped fetch (drives the caller's usual loading
 * spinner/skeleton) when there's no cache yet. */
async function cachedFetch<K extends LibraryCacheField>(
  store: { withLoading<R>(fn: () => Promise<R>): Promise<R> },
  field: K,
  fetcher: () => Promise<LibraryCacheTypes[K][]>,
  onResult: (value: LibraryCacheTypes[K][]) => void,
): Promise<void> {
  const cached = await readCacheField(field)
  if (cached) {
    onResult(cached.items)
    if (isFresh(field, cached.fetchedAt)) return
    withRetry(fetcher)
      .then((fresh) => {
        onResult(fresh)
        saveLibraryCacheField(field, fresh)
      })
      .catch((error) => {
        console.error(`[library] Background refresh failed for ${field}:`, error)
      })
    return
  }
  await store.withLoading(async () => {
    const fresh = await fetcher()
    onResult(fresh)
    await saveLibraryCacheField(field, fresh)
  })
}

interface LibraryState {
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
  // in flight. See the `loading` getter below.
  loadingCount: number
  error: string | null
}

// How often the running scan is asked about. Frequent enough that the
// figure beside the button moves, sparse enough that a scan running for
// several minutes (a large Plex library) does not hammer the server.
const SCAN_POLL_INTERVAL_MS = 2000

// How many polls in a row may fail before the app gives up on a scan it
// knows is running. A scan takes minutes, and over that span a single
// hiccup - a proxy timeout, a moment of server load - is ordinary; giving
// up on the first one used to leave the button looking idle with the scan
// still going.
const SCAN_POLL_FAILURES_ALLOWED = 3

// The poll timer lives outside the store: it belongs to the scan, not to
// any component, and must survive every navigation while the scan runs
// (which is the whole point of this living here at all).
let scanTimer: ReturnType<typeof setTimeout> | null = null
let scanPollFailures = 0

/** Says a playlist change went through, for the places that cannot show it
 * themselves. A playlist you are looking at reports its own changes — the
 * rows move, the heading counts them (see PlaylistNotice.vue) — but every
 * other way into these actions leaves you on a page where nothing visibly
 * happens: the queue drawer, a track's context menu, an album tile, the
 * phone's action sheet. Emitted here rather than in each of those, because
 * four copies of one sentence drift apart. */
function announce(message: string): void {
  emitter.emit('toast', {
    level: 'success',
    title: i18n.global.t('playlists.title'),
    message,
  })
}

/** A playlist as "Add to playlist" lists it. `note` says why it cannot take
 * the songs in question, null when it can. */
export interface PlaylistChoice {
  playlist: Playlist
  note: string | null
}

/** The highest personal rating, five stars. */
const TOP_RATING = 5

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
      return scopeFilter(state.folderMembership, (entry) => entry.albumIds)
    },
    artistInScope(state): ((artistId: string) => boolean) | null {
      return scopeFilter(state.folderMembership, (entry) => entry.artistIds)
    },
    /** The catalogue as browsing shows it: only the selected libraries. */
    visibleSongs(state): Song[] {
      const inScope = this.albumInScope
      return inScope ? state.allSongs.filter((song) => inScope(song.albumId)) : state.allSongs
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
      return artistStatsByName(this.visibleSongs, this.namesakes)
    },
    /** With one server there is only the name to go by. */
    namesakes(state): Namesakes {
      return useLinkedServersStore().servers.length ? namesakesAmong(state.artists) : new Map()
    },
    /** An artist's figures. Null until the catalogue is loaded, so that "not
     * counted yet" is not shown as zero, and for one no song credits. */
    artistStatsOf(state): ArtistStatsOf {
      if (!state.allSongsLoaded) return () => null
      const stats = this.artistStatsByName
      const namesakes = this.namesakes
      return (artist) => stats.get(artistStatsKey(artist, namesakes)) ?? null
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
     * against the loaded artist list. */
    artistCredit(): (credit: string, artistId?: string | null) => CreditPart[] {
      return (credit, artistId = null) =>
        splitCredit(
          credit,
          this.artistIdsByServer.get(serverOf(artistId)) ?? new Map<string, string>(),
          artistId,
        )
    },
    /** Home's most played songs, from the catalogue rather than the
     * server. There is no "most played songs" endpoint, and the stand-in
     * this replaced - the songs on the twenty most played *albums* - cost
     * 21 requests and missed a favourite on an album that is otherwise
     * rarely played. notePlayed() counts a play here as it happens, so the
     * list moves while the music does. */
    mostPlayedSongs(): Song[] {
      return this.visibleSongs
        .filter((song) => song.playCount > 0)
        .sort((a, b) => b.playCount - a.playCount)
        .slice(0, HOME_TOP_SONGS)
    },
    /** What "Sounds like you" draws its seeds from, on Home and in the
     * playlist builder. The main server's: one mix compares the songs of
     * one server, and whether AudioMuse is there is asked for that one. */
    soundsLikeYouPool(): Song[] {
      return soundsLikeYouPool(this.visibleSongs.filter((song) => !serverOf(song.id)))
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
      const byName = new Map<string, { albumIds: Set<string>; songCount: number }>()
      for (const song of this.visibleSongs) {
        if (!song.genre) continue
        let entry = byName.get(song.genre)
        if (!entry) {
          entry = { albumIds: new Set(), songCount: 0 }
          byName.set(song.genre, entry)
        }
        entry.albumIds.add(song.albumId)
        entry.songCount++
      }
      return Array.from(byName.entries()).map(([name, { albumIds, songCount }]) => ({
        name,
        albumCount: albumIds.size,
        songCount,
      }))
    },
  },

  actions: {
    /** `server` is for calls that name no item: a linked server's lists. */
    client(server = ''): SubsonicClient {
      const auth = useAuthStore()
      return new SubsonicClient(
        auth.connectUrl,
        auth.credential,
        auth.connectToken,
        auth.sessionId,
        server,
      )
    },

    /** Replaces one server's part of a list. */
    put<K extends LibraryCacheField>(
      field: K,
      server: string,
      items: LibraryCacheTypes[K][],
    ): void {
      const servers = useLinkedServersStore().keys
      const merged = <T extends { id: string }>(all: T[]): T[] =>
        withServerPart(all, server, items as unknown as T[], servers)
      if (field === 'songs') this.allSongs = merged(this.allSongs)
      else if (field === 'albums') this.albums = merged(this.albums)
      else if (field === 'artists') this.artists = merged(this.artists)
      else if (field === 'playlists') this.playlists = merged(this.playlists)
      else this.folderMembership = merged(this.folderMembership)
    },

    /** Writes a list's part of one server back to its cache, after a change
     * made here. */
    savePart(field: 'songs' | 'albums' | 'artists' | 'playlists', server: string): Promise<void> {
      const all = field === 'songs' ? this.allSongs : this[field]
      return saveLibraryCacheField(
        field,
        serverPart<LibraryCacheTypes[typeof field]>(all, server),
        server,
      )
    },

    /** Asks every server whose libraries are shown. One that is linked and
     * does not answer counts as `fallback`, unless it is the only one. */
    async askServers<T>(
      ask: (client: SubsonicClient, folders: string[], server: string) => Promise<T>,
      fallback: (server: string) => T,
    ): Promise<T[]> {
      const { sources } = useLibraryFoldersStore()
      return Promise.all(
        sources.map(({ server, folders }) => {
          const answer = ask(this.client(server), folders, server)
          return server && sources.length > 1 ? answerOr(answer, fallback(server)) : answer
        }),
      )
    },

    /** Brings a list of every linked server: from its cache at once, from
     * the server behind that. Resolves when the cached ones are in, so that
     * a server that is off holds nobody up. */
    async fetchLinked(field: LibraryCacheField): Promise<void> {
      wantedFields.add(field)
      const { servers } = useLinkedServersStore()
      await Promise.all(servers.map(({ key }) => this.loadLinked(field, key).shown))
    },

    loadLinked(
      field: LibraryCacheField,
      server: string,
      force = false,
    ): { shown: Promise<void>; done: Promise<void> } {
      const key = fieldKey(field, server)
      const running = linkedLoads.get(key)
      if (running) return running
      if (!force && linkedLoaded.has(key)) {
        return { shown: Promise.resolve(), done: Promise.resolve() }
      }
      // Both the account and the server can be gone by the time it answers.
      const current = () =>
        fieldKey(field, server) === key && useLinkedServersStore().byKey.has(server)
      const apply = (items: LibraryCacheTypes[typeof field][]) => {
        this.put(field, server, items)
        if (field !== 'playlists') this.linkedArrivals++
      }
      const cached = this.readLinkedCache(field, server).then((record) => {
        if (record && current()) apply(record.items)
        return record
      })
      const done = cached
        .then(async (record) => {
          if (!record || force || !isFresh(field, record.fetchedAt, server)) {
            const items = await withRetry(() => this.fetchFromLinked(field, server))
            if (!current()) return
            // A server that lists nothing where it had a library has lost
            // its disk far more often than its music.
            if (!items.length && record?.items.length && field !== 'playlists') {
              console.warn(`[library] Keeping the known ${field} of a server that lists none`)
              return
            }
            apply(items)
            await saveLibraryCacheField(field, items, server)
          }
          if (current() && field !== 'playlists' && field !== 'folders') linkedLoaded.add(key)
        })
        .catch((error) => {
          console.error(`[library] Loading ${field} of a linked server failed:`, error)
        })
        .finally(() => linkedLoads.delete(key))
      const load = { shown: cached.then(() => {}), done }
      linkedLoads.set(key, load)
      return load
    },

    /** How much of a linked server's library the others have. */
    async overlapWith(server: string): Promise<Overlap> {
      await Promise.all([this.fetchAlbums(), this.loadLinked('albums', server).done])
      return overlapOf(server, this.albums)
    },

    async readLinkedCache(
      field: LibraryCacheField,
      server: string,
    ): Promise<StoredLibraryField<LibraryCacheTypes[LibraryCacheField]> | null> {
      const record = await readCacheField(field, server)
      if (!record || field !== 'folders') return record
      const ids = (useLibraryFoldersStore().linked[server] ?? []).map((folder) => folder.id)
      const matches =
        record.items.length === ids.length && record.items.every((entry) => ids.includes(entry.id))
      return matches ? record : null
    },

    async fetchFromLinked(
      field: LibraryCacheField,
      server: string,
    ): Promise<LibraryCacheTypes[LibraryCacheField][]> {
      const client = this.client(server)
      if (field === 'songs') return fetchSongPages(client, songPageSize(server))
      if (field === 'albums') return fetchAlbumPages(client, albumPageSize(server))
      if (field === 'artists') return client.getArtists()
      if (field === 'playlists') return client.getPlaylists()
      const folders = useLibraryFoldersStore().linked[server] ?? []
      return Promise.all(folders.map((folder) => fetchMembership(client, folder.id)))
    },

    /** The list of linked servers has been read or changed: what is no
     * longer linked goes, what is new brings the lists in use. */
    followLinkedServers(): void {
      const { servers, byKey } = useLinkedServersStore()
      const gone = new Set(
        [this.allSongs, this.albums, this.artists, this.playlists, this.folderMembership].flatMap(
          (list) => [...new Set(toRaw(list).map((entry) => serverOf(toRaw(entry).id)))],
        ),
      )
      for (const server of gone) {
        if (!server || byKey.has(server)) continue
        for (const field of CACHE_FIELDS) {
          this.put(field, server, [])
          linkedLoaded.delete(fieldKey(field, server))
        }
        void clearServerCache(server)
        this.linkedArrivals++
      }
      if (!useAuthStore().authenticated) return
      for (const { key } of servers) {
        for (const field of wantedFields) if (field !== 'folders') this.loadLinked(field, key)
        if (wantedFields.has('folders')) void this.fetchLinkedFolders(key)
      }
    },

    /** Reads a server's library again, now: after a scan, or by hand. */
    async reloadServer(server: string): Promise<void> {
      if (!server) return this.reloadAfterScan()
      this.albumCache = {}
      this.artistCache = {}
      const fields = [...wantedFields].filter((field) => field !== 'folders')
      await Promise.all([
        ...fields.map((field) => this.loadLinked(field, server, true).done),
        this.fetchLinkedFolders(server, true),
      ])
    },

    async fetchLinkedFolders(server: string, force = false): Promise<void> {
      const folders = useLibraryFoldersStore()
      try {
        folders.setLinkedFolders(server, await this.client(server).listMusicFolders())
      } catch (error) {
        // The last known list stays, see stores/libraryFolders.ts.
        console.warn('[library] A linked server did not list its libraries:', error)
      }
      if ((folders.linked[server] ?? []).length > 1) {
        await this.loadLinked('folders', server, force).done
      } else {
        this.put('folders', server, [])
      }
    },

    async withLoading<T>(fn: () => Promise<T>): Promise<T> {
      this.loadingCount++
      try {
        return await this.withErrorReported(fn)
      } finally {
        this.loadingCount--
      }
    },

    /** withLoading() without the loading flag, for writes made from a list
     * that stays on screen: the flag swaps SongTable for its skeleton rows,
     * and the scroll position goes with them. */
    async withErrorReported<T>(fn: () => Promise<T>): Promise<T> {
      this.error = null
      try {
        return await fn()
      } catch (error) {
        this.error = error instanceof Error ? error.message : String(error)
        throw error
      }
    },

    /** Forgets the library this app holds, for the next visit to each view
     * to fetch afresh - Settings' "clear cache". Per-item caches go too,
     * since an album's or artist's own song list can be just as out of
     * date. */
    invalidateCache(): Promise<void> {
      const cleared = clearLibraryCache()
      this.artists = []
      this.albums = []
      this.allSongs = []
      this.allSongsLoaded = false
      this.albumCache = {}
      this.artistCache = {}
      this.folderMembership = []
      linkedLoaded.clear()
      return cleared
    },

    /** Asks the server for its libraries, and with more than one, which
     * albums and artists each holds. The list itself is asked afresh on every
     * start: it is one cheap call, and a library unshared since must not be
     * sent to the server again. */
    async fetchMusicFolders(): Promise<void> {
      const folders = useLibraryFoldersStore()
      wantedFields.add('folders')
      for (const { key } of useLinkedServersStore().servers) void this.fetchLinkedFolders(key)
      folders.setFolders(await this.client().getMusicFolders())
      // A library shared with or taken from this user since the last start
      // changes the catalogue itself: what was taken would otherwise stay
      // listed, and unplayable, until the next refresh.
      if (foldersChangedSinceLastStart(folders.main.map((folder) => folder.id))) {
        await this.reloadAfterScan()
      }
      if (folders.main.length > 1) await this.fetchFolderMembership()
      else this.put('folders', '', [])
    },

    async fetchFolderMembership(force = false): Promise<void> {
      const ids = useLibraryFoldersStore().main.map((folder) => folder.id)
      const fetcher = () => {
        const client = this.client()
        return Promise.all(ids.map((id) => fetchMembership(client, id)))
      }
      const cached = force ? null : await readCacheField('folders')
      // A library added or removed since the map was cached: the map has to
      // match the list, or a new library's albums count as unclaimed.
      const matches =
        cached &&
        cached.items.length === ids.length &&
        cached.items.every((entry) => ids.includes(entry.id))
      if (cached && matches) {
        this.put('folders', '', cached.items)
        if (isFresh('folders', cached.fetchedAt)) return
      }
      try {
        const fresh = await withRetry(fetcher)
        this.put('folders', '', fresh)
        await saveLibraryCacheField('folders', fresh)
      } catch (error) {
        // Without a map everything stays visible, which is the safe side.
        console.error('[library] Fetching what each library holds failed:', error)
      }
    },

    /** Brings everything a finished scan may have changed up to date.
     *
     * The lists already in memory are fetched whole and swapped in one step,
     * because a page may be showing them: emptying them first blanked the
     * page and refilled it page by page, with Home's top songs reshuffling
     * at every one. What was never loaded is left for its first reader,
     * which the emptied cache sends to the server. If a list cannot be
     * read, it is emptied after all so that the next visit tries again
     * rather than the old one standing until a restart. */
    async reloadAfterScan(): Promise<void> {
      await clearServerCache('')
      this.albumCache = {}
      this.artistCache = {}
      const client = this.client()

      const reload = async <K extends LibraryCacheField>(
        field: K,
        loaded: boolean,
        fetcher: () => Promise<LibraryCacheTypes[K][]>,
        apply: (items: LibraryCacheTypes[K][]) => void,
      ): Promise<void> => {
        if (!loaded) return
        try {
          const fresh = await withRetry(fetcher)
          apply(fresh)
          await saveLibraryCacheField(field, fresh)
        } catch (error) {
          console.error(`[library] Reloading ${field} after a scan failed:`, error)
          apply([])
        }
      }

      await Promise.all([
        reload(
          'songs',
          this.allSongsLoaded,
          () => fetchSongPages(client, songPageSize()),
          (songs) => {
            this.put('songs', '', songs)
            this.allSongsLoaded = songs.length > 0
          },
        ),
        reload(
          'albums',
          hasMain(this.albums),
          () => fetchAlbumPages(client, albumPageSize()),
          (albums) => this.put('albums', '', albums),
        ),
        reload(
          'artists',
          hasMain(this.artists),
          () => client.getArtists(),
          (artists) => this.put('artists', '', artists),
        ),
        hasMain(this.folderMembership) ? this.fetchFolderMembership(true) : undefined,
      ])
    },

    /** Starts a scan on the media server and follows it to the end, no
     * matter where the person goes in the meantime.
     *
     * Everything about a scan used to live in SettingsView: its state, its
     * poll timer, and the reload at the end. Leaving that page
     * cleared the timer, so a scan longer than the visit simply stopped
     * being watched - the button read as idle on the way back (a second
     * click would have started a second scan), and, worse, the
     * reload that makes the scan's results actually show up never ran. That is the very complaint the feature exists for.
     *
     * Rejects only when the scan could not be *started*; a scan that is
     * running is then followed by pollScanStatus() below.
     *
     * A library's id says which server scans; null is all of the main
     * server's. */
    async startScan(folderId: string | null = null): Promise<void> {
      this.scanning = true
      this.scanFolder = folderId
      this.scanServer = serverOf(folderId)
      this.scanCount = null
      this.scanPercent = null
      scanPollFailures = 0
      try {
        const status = await this.client(this.scanServer).startScan(false, folderId)
        this.scanCount = status.count
        this.scanPercent = status.percent
      } catch (error) {
        this.scanning = false
        throw error
      }
      void this.pollScanStatus()
    },

    /** Picks a scan back up that is already running on the server - one
     * this app started and then forgot across a restart, or one somebody
     * kicked off elsewhere. Asked once, by whoever shows the scan control.
     * Silent about failure: not knowing whether a scan is running is not
     * worth telling anyone about. */
    async resumeScanIfRunning(): Promise<void> {
      if (this.scanning) return
      try {
        const status = await this.client().getScanStatus()
        // One started here while this was being asked is followed already.
        if (!status.scanning || this.scanning) return
        this.scanServer = ''
        this.scanning = true
        this.scanCount = status.count
        this.scanPercent = status.percent
        scanPollFailures = 0
        scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_POLL_INTERVAL_MS)
      } catch {
        // No scan control on this account, server unreachable, ... - the
        // button simply stays as it is.
      }
    },

    /** Asks how the running scan is doing and either schedules the next
     * ask or finishes up: the library is read again (a scan can add, remove
     * or re-tag songs, and without this Beacon keeps serving what it already
     * had) and the person is told, wherever they happen to be by then. */
    async pollScanStatus(): Promise<void> {
      let status
      try {
        status = await this.client(this.scanServer).getScanStatus()
        scanPollFailures = 0
      } catch (error) {
        scanPollFailures += 1
        console.error('[library] Failed to poll library scan status:', error)
        if (scanPollFailures < SCAN_POLL_FAILURES_ALLOWED) {
          scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_POLL_INTERVAL_MS)
          return
        }
        this.stopScanTracking()
        emitter.emit('toast', {
          level: 'error',
          title: i18n.global.t('settings.rescanLibrary'),
          message: i18n.global.t('settings.scanFailed'),
        })
        return
      }

      this.scanCount = status.count
      this.scanPercent = status.percent
      if (status.scanning) {
        scanTimer = setTimeout(() => void this.pollScanStatus(), SCAN_POLL_INTERVAL_MS)
        return
      }

      this.stopScanTracking()
      this.scansFinished++
      void this.reloadServer(this.scanServer)
      emitter.emit('toast', {
        level: 'success',
        title: i18n.global.t('settings.rescanLibrary'),
        message: i18n.global.t('settings.scanComplete', {
          count: i18n.global.n(this.scanCount ?? 0),
        }),
      })
    },

    /** Stops following a scan — on logout as well as at the end of one, so
     * a poll cannot outlive the account it was started under. */
    stopScanTracking(): void {
      if (scanTimer) clearTimeout(scanTimer)
      scanTimer = null
      scanPollFailures = 0
      this.scanning = false
      this.scanFolder = null
    },

    /** Called from authStore.logout() — without this, a different account
     * signing in afterwards would see the previous account's playlists,
     * radio stations, starred items, and search results, not just its
     * artists/albums/songs (which reloadAfterScan() above already
     * replaces for the narrower "same-account rescan" case). This store is
     * a singleton for the app's whole lifetime, so nothing else clears it
     * between accounts. */
    resetForLogout(): void {
      // Before the reset: $reset() clears the flag but not the timer that
      // keeps setting it, and a poll left running would ask the next
      // account's server about the previous account's scan.
      this.stopScanTracking()
      clearLibraryCache()
      wantedFields.clear()
      linkedLoaded.clear()
      linkedLoads.clear()
      this.$reset()
    },

    /** Own request, own cache field — same stale-while-revalidate pattern as
     * fetchArtists()/fetchPlaylists(), fetching the whole catalog page by
     * page via getAlbumList2 (see fetchAlbumPages()). Deliberately NOT
     * derived from allSongs: that would force AlbumsView to wait on the
     * entire song catalog just to render a grid of album cards.
     *
     * The true first-ever-launch case (no cache at all yet) bypasses
     * cachedFetch()'s generic all-or-nothing withLoading() wrapper below —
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
          () => fetchAlbumPages(this.client(), ALBUM_PAGE_SIZE),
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

    /** Every song by `artist`, across all their albums. `artist.albums` only
     * has real content when `artist` came from fetchArtist() (getArtist.view
     * nests full album summaries) — getArtists()' index/list form leaves it
     * empty, so a caller starting from a plain list-view Artist (e.g.
     * ArtistsView.vue's play-random) needs to fetchArtist() first. Fetches
     * each album's full song list via the same cache as fetchAlbum(), since
     * neither Subsonic endpoint returns song-level data for an artist
     * directly. */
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
     * The second source is the loaded catalogue, sifted by creditsArtist().
     * Deliberately not a search against the server: this client already
     * holds every track (App.vue asks for the catalogue on startup, and it
     * is cached in IndexedDB), so filtering locally costs no request, has
     * no result limit to overflow, and behaves the same on all three
     * backends - where a search would have cost seconds per artist page on
     * Jellyfin, whose bridge measures ~9ms per item it returns.
     */
    async fetchAllSongsForArtist(artist: Artist): Promise<Song[]> {
      const [fromAlbums] = await Promise.all([
        Promise.all(artist.albums.map((album) => this.fetchAlbum(album.id))).then((albums) =>
          albums.flatMap((album) => album.songs),
        ),
        // Deduped and cached - usually finished, or already in flight,
        // long before anyone opens an artist.
        this.fetchAllSongs(),
      ])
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
      const credited = this.allSongs.filter(
        (song) => !strangers.has(serverOf(song.id)) && creditsArtist(song, artist),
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

    /** Top songs for an artist by local playCount, sorted descending.
     * ArtistDetailView.vue's own "Show all" toggle passes Infinity to lift
     * this default cap once the artist has more than TOP_SONGS_LIMIT. */
    async fetchTopSongsForArtist(artist: Artist, limit = TOP_SONGS_LIMIT): Promise<Song[]> {
      const songs = await this.fetchAllSongsForArtist(artist)
      return songs.sort((a, b) => b.playCount - a.playCount).slice(0, limit)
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
      this.playsNoted++
    },

    /** genres is derived from allSongs (see the getter above) — this just
     * makes sure that's actually loaded. */
    async fetchGenres(): Promise<void> {
      await this.fetchAllSongs()
    },

    /** Derived from allSongs, same as the genres getter above — deliberately
     * NOT getSongsByGenre.view, which Navidrome silently caps at 500 and,
     * worse, keeps re-returning the last page instead of an empty one once
     * `offset` runs past the genre's real song count instead of stopping
     * (navidrome/navidrome#1640). That combination turns any genre over 500
     * songs into an infinite pagination loop that hammers the server until
     * it (or the proxy in front of it) falls over with a 502. */
    async fetchSongsByGenre(genre: string): Promise<Song[]> {
      await this.fetchAllSongs()
      return this.visibleSongs.filter((song) => song.genre === genre)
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
        withRetry(() => fetchSongPages(client, PAGE_SIZE))
          .then((fresh) => {
            this.put('songs', '', fresh)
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

    /** `force` skips the cache entirely — used right after a mutation
     * (createPlaylist()) that needs the real, current list back, not
     * whatever was last cached. Without the loading flag: the list being
     * replaced is already on screen. */
    async fetchPlaylists(force = false): Promise<void> {
      if (force) {
        const { servers } = useLinkedServersStore()
        await Promise.all([
          this.refetchPlaylists(''),
          ...servers.map(({ key }) => this.loadLinked('playlists', key, true).shown),
        ])
        return
      }
      const linked = this.fetchLinked('playlists')
      await cachedFetch(
        this,
        'playlists',
        () => this.client().getPlaylists(),
        (playlists) => this.put('playlists', '', playlists),
      )
      await linked
    },

    /** One server's playlists as they are now. */
    async refetchPlaylists(server: string): Promise<void> {
      await this.withErrorReported(async () => {
        const playlists = await this.client(server).getPlaylists()
        this.put('playlists', server, playlists)
        await saveLibraryCacheField('playlists', playlists, server)
      })
    },

    async fetchPlaylist(id: string): Promise<Playlist> {
      return this.withLoading(async () => this.client().getPlaylist(id))
    },

    async createPlaylist(
      name: string,
      songIds: string[] = [],
      details: PlaylistChanges = {},
    ): Promise<void> {
      const id = await this.withErrorReported(() => this.client().createPlaylist(name, songIds))
      // A second call: creating takes only a name and songs. Its failure is
      // not the creation's, or trying again would make a second playlist.
      if (id && Object.keys(details).length) {
        await this.client()
          .updatePlaylist(id, details)
          .catch((error) => console.error('[library] Could not save the details:', error))
      }
      await this.refreshPlaylistCache(serverOf(songIds[0]))
      announce(i18n.global.t('playlists.created', { name }))
    },

    async addToPlaylist(playlistId: string, songIds: string[]): Promise<void> {
      await this.withErrorReported(() => this.client().addToPlaylist(playlistId, songIds))
      // Without this, PlaylistsView's list (and its cached songCount)
      // silently goes stale until something else happens to force a
      // refetch — same reasoning as createPlaylist()'s identical call.
      await this.refreshPlaylistCache(serverOf(playlistId))
      // Named after the refetch above, so a playlist created moments ago is
      // already in the list to look up.
      const name = this.playlists.find((playlist) => playlist.id === playlistId)?.name ?? ''
      announce(
        songIds.length === 1
          ? i18n.global.t('playlists.addedOne', { name })
          : i18n.global.t('playlists.addedMany', { count: songIds.length, name }),
      )
    },

    /** Persists a new song order (see the client's setPlaylistSongs()).
     * Deliberately outside withLoading(): the view has already moved the
     * row and reverts it itself if this throws, so flipping the shared
     * loading flag would only make the page it's on flash a loader over a
     * change that's already visible. Nothing cached needs updating either
     * — reordering changes neither songCount nor duration, and the songs
     * themselves are fetched fresh per visit (fetchPlaylist()). */
    async reorderPlaylist(playlistId: string, songIds: string[]): Promise<void> {
      await this.client().setPlaylistSongs(playlistId, songIds)
    },

    /** Drops the entries at these positions (see the client's
     * removeFromPlaylist()). Outside withLoading() for the same reason as
     * reorderPlaylist() above — but unlike a reorder this does change
     * songCount, so PlaylistsView's cached list has to be refreshed the
     * way addToPlaylist() does it. */
    async removeFromPlaylist(playlistId: string, songIndexes: number[]): Promise<void> {
      await this.client().removeFromPlaylist(playlistId, songIndexes)
      await this.refreshPlaylistCache(serverOf(playlistId))
    },

    /** Puts a playlist back to exactly this list of songs — the undo path
     * for removeFromPlaylist(). setPlaylistSongs() re-adds what is missing
     * rather than only reordering (see its own comment, and the bridges'
     * _set_playlist_songs), so a removed entry really does come back. */
    async restorePlaylistSongs(playlistId: string, songIds: string[]): Promise<void> {
      await this.client().setPlaylistSongs(playlistId, songIds)
      await this.refreshPlaylistCache(serverOf(playlistId))
    },

    /** Re-reads the playlist list after a write that changed a songCount.
     * Its own failure is not the write's failure: the entry really is gone
     * (or back), and passing this on would report a removal that worked as
     * one that didn't — and offer to undo it. */
    async refreshPlaylistCache(server: string): Promise<void> {
      try {
        await this.refetchPlaylists(server)
      } catch (error) {
        console.error('[library] Could not refresh the playlist list after a write:', error)
      }
    },

    async updatePlaylist(id: string, updates: PlaylistChanges): Promise<void> {
      await this.withLoading(async () => {
        await this.client().updatePlaylist(id, updates)
        const cached = this.playlists.find((p) => p.id === id)
        if (cached) {
          if (updates.name !== undefined) cached.name = updates.name
          if (updates.public !== undefined) cached.public = updates.public
          if (updates.comment !== undefined) cached.comment = updates.comment
          await this.savePart('playlists', serverOf(id))
        }
      })
    },

    async deletePlaylist(id: string): Promise<void> {
      await this.withLoading(async () => {
        await this.client().deletePlaylist(id)
        this.playlists = this.playlists.filter((p) => p.id !== id)
        // Without this, PlaylistsView's next mount (e.g. right after this
        // same delete navigates back to it) reads the cache-first path in
        // cachedFetch() — which, within CACHE_TTL_MS, serves the stale
        // cached list straight back over this in-memory update, bringing
        // the just-deleted playlist right back until the cache happens to
        // go stale. createPlaylist()/updatePlaylist() already avoid this
        // (via fetchPlaylists(true) / their own saveLibraryCacheField
        // call); this was the one mutation missing it.
        await this.savePart('playlists', serverOf(id))
      })
    },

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

    async fetchStarred(): Promise<void> {
      await this.withLoading(async () => {
        const known = this.starred
        const answers = await this.askServers(
          (client, folders) => client.getStarred2(folders),
          (server) => ({
            artists: serverPart(known.artists, server),
            albums: serverPart(known.albums, server),
            songs: serverPart(known.songs, server),
          }),
        )
        this.starred = {
          artists: answers.flatMap((answer) => answer.artists),
          albums: answers.flatMap((answer) => answer.albums),
          songs: answers.flatMap((answer) => answer.songs),
        }
      })
    },

    async toggleStar(target: {
      id?: string
      albumId?: string
      artistId?: string
      starred: boolean
    }): Promise<void> {
      const { starred, ...params } = target
      await (starred ? this.client().unstar(params) : this.client().star(params))
      await this.fetchStarred()
    },

    /** Flips a song's, album's or artist's favorite on the server, then on
     * the object itself - the way every heart in the app goes. The object
     * is flipped, not whatever is showing by the time the answer is back:
     * the current song can move on during the round trip. */
    async toggleFavorite(kind: 'song' | 'album' | 'artist', item: Song | Album | Artist) {
      const wasStarred = item.starred
      const key = kind === 'song' ? 'id' : kind === 'album' ? 'albumId' : 'artistId'
      const ids = artistIds(item)
      if (ids.length === 1) {
        await this.toggleStar({ [key]: item.id, starred: wasStarred })
        this.markFavorite(item, !wasStarred)
        return
      }
      const client = this.client()
      const changed = await this.onEachServer(ids, (artistId) =>
        wasStarred ? client.unstar({ artistId }) : client.star({ artistId }),
      )
      await this.fetchStarred()
      this.markFavorite(item, !wasStarred, changed)
    },

    /** Changes an artist on every server they are on, so that the heart and
     * the stars say the same in each server's own apps. Answers where it
     * worked, and fails only if it did nowhere. */
    async onEachServer(ids: string[], change: (id: string) => Promise<void>): Promise<string[]> {
      const results = await Promise.allSettled(ids.map(change))
      const changed = ids.filter((_, i) => results[i]!.status === 'fulfilled')
      const failed = results.find((result) => result.status === 'rejected')
      if (failed && !changed.length) throw failed.reason
      if (failed) console.warn('[library] Not changed on every server:', failed.reason)
      return changed
    },

    /** Local state only. Where a favorite is the top rating (Plex, see
     * ServerCapabilities.favoritesAreTopRating), the stars move with it -
     * the server has already changed both. */
    markFavorite(item: Song | Album | Artist, starred: boolean, ids = artistIds(item)) {
      const servers = useLinkedServersStore()
      this.updateEveryCopy(item, ids, (copy) => {
        const { favoritesAreTopRating: topIsFavorite } = servers.capabilitiesOf(copy.id)
        copy.starred = starred
        if (!topIsFavorite) return
        if (starred) copy.rating = TOP_RATING
        else if (copy.rating === TOP_RATING) copy.rating = 0
      })
    },

    /** markFavorite()'s counterpart for a rating. */
    markRating(item: Song | Album | Artist, rating: number, ids = artistIds(item)) {
      const servers = useLinkedServersStore()
      this.updateEveryCopy(item, ids, (copy) => {
        const { favoritesAreTopRating: topIsFavorite } = servers.capabilitiesOf(copy.id)
        copy.rating = rating
        if (topIsFavorite) copy.starred = rating === TOP_RATING
      })
    },

    /** One song, album or artist is several objects in this store: the
     * album list's entry, the album page's own copy, a song in the
     * catalogue and the same song in its album. A heart or a rating set
     * through one of them has to reach the others, or the album list kept
     * showing the old stars until its cache ran out an hour later. The
     * cached lists that held a copy are written back for the same reason.
     * `item` itself is changed too, as it may sit in none of them (a Home
     * shelf, the queue). `ids` are an artist's on several servers. */
    updateEveryCopy(
      item: Song | Album | Artist,
      ids: string[],
      apply: (copy: Song | Album | Artist) => void,
    ) {
      apply(item)
      const changed = new Set<'albums' | 'artists' | 'songs'>()
      const visit = (list: (Song | Album | Artist)[], field?: 'albums' | 'artists' | 'songs') => {
        for (const copy of list) {
          const matches =
            ids.includes(copy.id) ||
            ('elsewhere' in copy && copy.elsewhere?.some((id) => ids.includes(id)))
          if (!matches) continue
          apply(copy)
          if (field) changed.add(field)
        }
      }
      visit(this.albums, 'albums')
      visit(this.artists, 'artists')
      visit(this.allSongs, 'songs')
      for (const list of [this.starred, this.searchResults]) {
        visit(list.albums)
        visit(list.artists)
        visit(list.songs)
      }
      for (const album of Object.values(this.albumCache)) visit([album, ...album.songs])
      for (const artist of Object.values(this.artistCache)) visit([artist, ...artist.albums])

      for (const server of new Set(ids.map(serverOf))) {
        if (changed.has('albums')) void this.savePart('albums', server)
        if (changed.has('artists')) void this.savePart('artists', server)
        // Not a catalogue still arriving page by page: that would cache half
        // of it as the whole.
        if (changed.has('songs') && (server || this.allSongsLoaded)) {
          void this.savePart('songs', server)
        }
      }
    },

    /** Sets a song/album/artist's 1–5 star rating (0 clears it) on the
     * server only - see rate() for what the stars in the app use. */
    async setRating(id: string, rating: number): Promise<void> {
      await this.client().setRating(id, rating)
    },

    /** Rates a song, album or artist the way every row of stars in the app
     * does: shown at once, put back if the server refuses. Like
     * toggleFavorite(), it changes the object it was given, not whatever is
     * showing by the time the answer is back. */
    async rate(item: Song | Album | Artist, rating: number): Promise<void> {
      const previous = item.rating
      const servers = useLinkedServersStore()
      const ids = artistIds(item).filter(
        (id) => id === item.id || servers.capabilitiesOf(id).personalRating,
      )
      this.markRating(item, rating, ids)
      try {
        await this.onEachServer(ids, (id) => this.setRating(id, rating))
      } catch (error) {
        this.markRating(item, previous, ids)
        console.error('[library] Failed to set rating:', error)
      }
    },

    async fetchRadioStations(): Promise<void> {
      await this.withLoading(async () => {
        this.radioStations = await this.client().getInternetRadioStations()
      })
    },

    async saveRadioStation(name: string, streamUrl: string, homePageUrl = ''): Promise<void> {
      await this.withLoading(async () => {
        await this.client().createInternetRadioStation(name, streamUrl, homePageUrl)
        await this.fetchRadioStations()
      })
    },

    async updateRadioStation(
      id: string,
      name: string,
      streamUrl: string,
      homePageUrl = '',
    ): Promise<void> {
      await this.withLoading(async () => {
        await this.client().updateInternetRadioStation(id, name, streamUrl, homePageUrl)
        await this.fetchRadioStations()
      })
    },

    async deleteRadioStation(id: string): Promise<void> {
      await this.withLoading(async () => {
        await this.client().deleteInternetRadioStation(id)
        this.radioStations = this.radioStations.filter((r) => r.id !== id)
      })
    },
  },
})
