/** What every other action group stands on: the client, the loading and
 * error bookkeeping, one server's part of a list, and starting over. */
import { useAuthStore } from '../auth'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { SubsonicClient } from '@/services/subsonic/client'
import {
  clearLibraryCache,
  saveLibraryCacheField,
  type LibraryCacheField,
  type LibraryCacheTypes,
} from '@/services/library/libraryCache'
import { answerOr } from '@/services/library/catalogFetch'
import { hasServerPart, serverPart, withServerPart } from '@/services/library/mergeServers'
import { linkedFolderLists, linkedLoaded, linkedLoads, wantedFields } from './shared'
import { everythingKept, serverWhole } from './residency'
import type { LibraryContext } from './context'
import type { Song } from '@/types/library'

export interface CoreActions {
  client(server?: string): SubsonicClient
  put<K extends LibraryCacheField>(field: K, server: string, items: LibraryCacheTypes[K][]): void
  savePart(field: 'songs' | 'albums' | 'artists' | 'playlists', server: string): Promise<void>
  askServers<T>(
    ask: (client: SubsonicClient, folders: string[], server: string) => Promise<T>,
    fallback: (server: string) => T,
  ): Promise<T[]>
  withLoading<T>(fn: () => Promise<T>): Promise<T>
  withErrorReported<T>(fn: () => Promise<T>): Promise<T>
  invalidateCache(): Promise<void>
  resetForLogout(): void
}

/** The items of a list the store keeps, see residency.ts. A song goes with
 * its album; one without an album is kept. */
function keptOf<K extends LibraryCacheField>(
  store: LibraryContext,
  field: K,
  items: LibraryCacheTypes[K][],
): LibraryCacheTypes[K][] {
  if (everythingKept() || (field !== 'songs' && field !== 'albums' && field !== 'artists')) {
    return items
  }
  const inScope = field === 'artists' ? store.artistInScope : store.albumInScope
  if (!inScope) return items
  if (field === 'songs') {
    return (items as Song[]).filter(
      (song) => !song.albumId || inScope(song.albumId),
    ) as LibraryCacheTypes[K][]
  }
  return (items as { id: string }[]).filter((item) => inScope(item.id)) as LibraryCacheTypes[K][]
}

function listOf(store: LibraryContext, field: LibraryCacheField): readonly { id: string }[] {
  if (field === 'songs') return store.allSongs
  if (field === 'folders') return store.folderMembership
  return store[field]
}

export const coreActions: CoreActions & ThisType<LibraryContext> = {
  /** `server` is for calls that name no item: a linked server's lists. */
  client(server = ''): SubsonicClient {
    const auth = useAuthStore()
    return new SubsonicClient(
      auth.apiUrl,
      auth.credential,
      auth.connectToken,
      auth.sessionId,
      server,
      async () => {
        await auth.signInAgain()
        return auth.sessionId
      },
    )
  },

  /** Replaces one server's part of a list - of a catalogue only what the
   * selected libraries show (see residency.ts). */
  put<K extends LibraryCacheField>(field: K, server: string, items: LibraryCacheTypes[K][]): void {
    const servers = useLinkedServersStore().keys
    const kept = keptOf(this, field, items)
    // Nothing for a server that has nothing here changes nothing, and a new
    // list would have everything over it count again: 20 such puts in one
    // go after a start with four servers, measured 2026-12-15.
    if (!kept.length && !hasServerPart(listOf(this, field), server)) return
    const merged = <T extends { id: string }>(all: T[]): T[] =>
      withServerPart(all, server, kept as unknown as T[], servers)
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
    const part = serverPart<LibraryCacheTypes[typeof field]>(all, server)
    // The cache keeps every server whole: a catalogue only partly in memory
    // (see residency.ts), or still on its way, would cut it down - and an
    // album on several servers names them all when it is starred. Such a
    // change reaches the cache with the next refresh. Playlists can really
    // run out, and always load whole.
    if (field !== 'playlists' && (!part.length || !serverWhole(server))) {
      return Promise.resolve()
    }
    return saveLibraryCacheField(field, part, server)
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
    linkedFolderLists.clear()
    return cleared
  },

  /** Called from authStore.logout() — without this, a different account
   * signing in afterwards would see the previous account's playlists,
   * radio stations, starred items, and search results, not just its
   * artists/albums/songs (which reloadAfterScan() already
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
    linkedFolderLists.clear()
    this.$reset()
  },
}
