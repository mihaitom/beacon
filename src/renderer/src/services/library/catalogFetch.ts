/** Fetching the library's lists from a media server: the song and album
 * catalogs page by page, one library's membership, and the patience kept
 * with a server that is slow or not there. */
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album, Song } from '@/types/library'
import { serverOf } from '@/services/serverIds'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { FolderMembership } from './folderScope'

/** How a catalog is fetched. `now` is for a view with nothing to show yet,
 * or a rescan someone asked for: pages go out as fast as the server takes
 * them. `background` refreshes a list that is already on screen from the
 * cache, so it has no hurry: its pages go out one at a time, across every
 * server and catalog refreshing at once. At full speed an hourly refresh of
 * three servers was about 120 requests in 10 s, a dozen at a time, and
 * whatever the page asked for meanwhile waited behind them - covers took up
 * to 1 s instead of 50 ms, a playlist 4.8 s (measured 2026-12-09). */
export type Pace = 'now' | 'background'

let backgroundLane: Promise<unknown> = Promise.resolve()

/** Runs `request` once every background request asked for before it is done. */
function inBackgroundLane<T>(request: () => Promise<T>): Promise<T> {
  const turn = backgroundLane.then(request, request)
  backgroundLane = turn.catch(() => undefined)
  return turn
}

function paced<T>(pace: Pace, request: () => Promise<T>): Promise<T> {
  return pace === 'background' ? inBackgroundLane(request) : request()
}

/** Song catalogue pages go out one after another, so the size trades how
 * fast the first tracks appear against how long the whole catalog takes.
 * Measured on Jellyfin 12.0.0, 20k tracks: 200 puts data on screen after
 * 0.3s but needs 33s in total, 1000 needs 0.9s and 18s. On the ~7x slower
 * 10.11.11 that same 1000 costs about 9s before anything shows, which is
 * what 200 was picked to avoid — knowingly given up here rather than
 * branching on the server version, since 12 is where this is measured and
 * 10.x is on its way out. */
export function songPageSize(server = ''): number {
  return useLinkedServersStore().typeOf(server) === 'jellyfin' ? 1000 : 3000
}

/** Smaller pages for Jellyfin mean a faster first paint. Deliberately not
 * raised alongside songPageSize(): these pages go out
 * ALBUM_PAGE_CONCURRENCY at a time rather than one after another, so the
 * per-request overhead a bigger page would save is already overlapped away
 * here. */
export function albumPageSize(server = ''): number {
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
export async function fetchSongPages(
  client: SubsonicClient,
  pageSize: number,
  onProgress?: (progress: { loaded: number; total: number | null }) => void,
  pace: Pace = 'now',
): Promise<Song[]> {
  let all: Song[] = []
  let offset = 0
  while (true) {
    const page = await paced(pace, () => client.search3('', pageSize, 0, 0, offset))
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

export async function fetchAlbumPages(
  client: SubsonicClient,
  pageSize: number,
  onPage?: (page: Album[]) => void,
  folders: string[] = [],
  pace: Pace = 'now',
): Promise<Album[]> {
  if (pace === 'background') return fetchAlbumPagesInBackground(client, pageSize, folders)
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

/** fetchAlbumPages() at the background pace: one page at a time, each
 * waiting its turn in the lane. */
async function fetchAlbumPagesInBackground(
  client: SubsonicClient,
  pageSize: number,
  folders: string[],
): Promise<Album[]> {
  const all: Album[] = []
  for (let offset = 0; ; offset += pageSize) {
    const page = await inBackgroundLane(() =>
      client.getAlbumList2('alphabeticalByName', pageSize, offset, folders),
    )
    all.push(...page)
    if (page.length < pageSize) return all
  }
}

/** Retries `fetcher` on failure, waiting `delayMs` between attempts — covers
 * transient failures right at app start (server/network/local proxy not
 * fully up yet), exactly the window cachedFetch()'s (libraryCache.ts) and
 * fetchAllSongsNow()'s (stores/library/catalog.ts) background refresh run in. Without this, a single early failure leaves
 * whatever's already showing (stale cache, or nothing) stuck for the rest of
 * the session, since neither of those callers gets another chance to retry
 * on their own — see both. */
export async function withRetry<T>(
  fetcher: () => Promise<T>,
  attempts = 3,
  delayMs = 2000,
): Promise<T> {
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

/** One library's albums and artists, for the membership map. */
export async function fetchMembership(
  client: SubsonicClient,
  folder: string,
  pace: Pace = 'now',
): Promise<FolderMembership> {
  const [albums, artists] = await Promise.all([
    fetchAlbumPages(client, albumPageSize(serverOf(folder)), undefined, [folder], pace),
    paced(pace, () => client.getArtists([folder])),
  ])
  return {
    id: folder,
    albumIds: albums.map((album) => album.id),
    artistIds: artists.map((artist) => artist.id),
  }
}

// Home waits for every server's answer. One that is switched off must not
// hold up the others' for as long as it takes to give up on it.
const LINKED_PATIENCE_MS = 4000

/** A linked server's answer, or `fallback` if it fails or takes too long. */
export async function answerOr<T>(answer: Promise<T>, fallback: T): Promise<T> {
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
