/** The lists of linked servers, beside the main server's own. */
import { toRaw } from 'vue'
import { useAuthStore } from '../auth'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import type { StoredLibraryField } from '@/services/library/libraryCacheStore'
import {
  CACHE_FIELDS,
  clearServerCache,
  fieldKey,
  isFresh,
  readCacheField,
  saveLibraryCacheField,
  type LibraryCacheField,
  type LibraryCacheTypes,
} from '@/services/library/libraryCache'
import {
  albumPageSize,
  fetchAlbumPages,
  fetchMembership,
  fetchSongPages,
  songPageSize,
  withRetry,
  type Pace,
} from '@/services/library/catalogFetch'
import { overlapOf, type Overlap } from '@/services/library/duplicates'
import { sameItems } from '@/services/library/sameItems'
import { arrive } from './arrivals'
import { serverOf } from '@/services/serverIds'
import {
  catalogueHolds,
  linkedFolderLists,
  linkedLoaded,
  linkedLoads,
  wantedFields,
} from './shared'
import { CATALOGUE_FIELDS, keptInMemory, linkedServersInUse, serverInUse } from './residency'
import type { LibraryContext } from './context'

export interface LinkedActions {
  fetchLinked(field: LibraryCacheField): Promise<void>
  loadLinked(
    field: LibraryCacheField,
    server: string,
    force?: boolean,
  ): { shown: Promise<void>; done: Promise<void> }
  overlapWith(server: string): Promise<Overlap>
  readLinkedCache(
    field: LibraryCacheField,
    server: string,
  ): Promise<StoredLibraryField<LibraryCacheTypes[LibraryCacheField]> | null>
  fetchFromLinked(
    field: LibraryCacheField,
    server: string,
    pace?: Pace,
  ): Promise<LibraryCacheTypes[LibraryCacheField][]>
  followLinkedServers(): void
  applyResidency(): Promise<void>
  holdCatalogue(): { ready: Promise<void>; release: () => void }
  reloadServer(server: string): Promise<void>
  fetchLinkedFolders(server: string, force?: boolean): Promise<void>
}

/** A linked list being read from its cache (by fieldKey()), until it is in. */
const cacheReads = new Map<string, Promise<unknown>>()

export const linkedActions: LinkedActions & ThisType<LibraryContext> = {
  /** Brings a list of every linked server: from its cache at once, from
   * the server behind that. Resolves when the cached ones are in, so that
   * a server that is off holds nobody up. */
  async fetchLinked(field: LibraryCacheField): Promise<void> {
    wantedFields.add(field)
    const { servers } = useLinkedServersStore()
    const loads = servers.filter(({ key }) => keptInMemory(field, key))
    await Promise.all(loads.map(({ key }) => this.loadLinked(field, key).shown))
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
    // One whose libraries are not shown renews its cache on a forced reload
    // all the same; put() keeps it out of memory.
    const current = () =>
      fieldKey(field, server) === key && useLinkedServersStore().byKey.has(server)
    const apply = (items: LibraryCacheTypes[typeof field][]) =>
      arrive(() => {
        if (!current()) return
        this.put(field, server, items)
        if (field !== 'playlists') this.linkedArrivals++
      })
    const cached = this.readLinkedCache(field, server)
      .then(async (record) => {
        if (record && current()) await apply(record.items)
        return record
      })
      .finally(() => cacheReads.delete(key))
    cacheReads.set(key, cached)
    const done = cached
      .then(async (record) => {
        if (!record || force || !isFresh(field, record.fetchedAt, server)) {
          // What is on screen from the cache has no hurry.
          const pace = record && !force ? 'background' : 'now'
          const items = await withRetry(() => this.fetchFromLinked(field, server, pace))
          if (!current()) return
          // A server that lists nothing where it had a library has lost
          // its disk far more often than its music.
          if (!items.length && record?.items.length && field !== 'playlists') {
            console.warn(`[library] Keeping the known ${field} of a server that lists none`)
            return
          }
          // Mostly what the cache had.
          if (!record || !sameItems(record.items, items)) await apply(items)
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

  /** How much of a linked server's library the others have - all of them,
   * whichever are switched on. */
  async overlapWith(server: string): Promise<Overlap> {
    const { release } = this.holdCatalogue()
    try {
      await Promise.all([this.fetchAlbums(), this.loadLinked('albums', server).done])
      return overlapOf(server, this.albums)
    } finally {
      release()
    }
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
    pace: Pace = 'now',
  ): Promise<LibraryCacheTypes[LibraryCacheField][]> {
    const client = this.client(server)
    if (field === 'songs') return fetchSongPages(client, songPageSize(server), undefined, pace)
    if (field === 'albums') {
      return fetchAlbumPages(client, albumPageSize(server), undefined, [], pace)
    }
    if (field === 'artists') return client.getArtists()
    if (field === 'playlists') return client.getPlaylists()
    const folders = useLibraryFoldersStore().linked[server] ?? []
    return Promise.all(folders.map((folder) => fetchMembership(client, folder.id, pace)))
  },

  /** The list of linked servers, or which of them are in use, has
   * changed: what is no longer linked goes, along with its cache; the
   * catalogue of one no longer in use leaves memory but keeps its cache;
   * what is new or in use again brings the lists asked for. */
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
      linkedFolderLists.delete(fieldKey('folders', server))
      void clearServerCache(server)
      this.linkedArrivals++
    }
    const inUse = new Set(linkedServersInUse())
    for (const server of gone) {
      if (!server || !byKey.has(server) || inUse.has(server)) continue
      for (const field of CATALOGUE_FIELDS) {
        this.put(field, server, [])
        linkedLoaded.delete(fieldKey(field, server))
      }
      this.linkedArrivals++
    }
    if (!useAuthStore().authenticated) return
    for (const { key } of servers) {
      for (const field of wantedFields) {
        if (field !== 'folders' && keptInMemory(field, key)) this.loadLinked(field, key)
      }
      if (wantedFields.has('folders')) void this.fetchLinkedFolders(key)
    }
  },

  /** The selected libraries, or what holds them all, have changed: every
   * catalogue in use is read back from its cache through put(), which keeps
   * what is shown now; one no longer in use leaves memory. */
  async applyResidency(): Promise<void> {
    this.followLinkedServers()
    const fields = [...wantedFields].filter((field) => CATALOGUE_FIELDS.has(field))
    const servers = ['', ...linkedServersInUse()]
    // Read first, then put all at once: whatever counts over the catalogue
    // (the stats) counts again after every put.
    const reads = await Promise.all(
      fields.flatMap((field) =>
        servers.map(async (server) => {
          if (!serverInUse(server)) return { field, server, items: [] }
          // One on its way from the cache puts itself in, with what is shown
          // by then - read here as well, it would come in twice.
          const reading = cacheReads.get(fieldKey(field, server))
          if (server && reading) {
            await reading.catch(() => {})
            return { field, server, items: null }
          }
          const record = server
            ? await this.readLinkedCache(field, server)
            : await readCacheField(field)
          return { field, server, items: record?.items ?? null }
        }),
      ),
    )
    for (const { field, server, items } of reads) if (items) this.put(field, server, items)
    this.linkedArrivals++
  },

  /** Keeps every library's catalogue in memory, the ones not shown too,
   * until released: for what counts across all of them (the stats, a newly
   * linked server's overlap). Ready once it is all in. */
  holdCatalogue(): { ready: Promise<void>; release: () => void } {
    const hold = Symbol('catalogue hold')
    catalogueHolds.add(hold)
    const ready = this.applyResidency()
    const release = () => {
      if (catalogueHolds.delete(hold)) void this.applyResidency()
    }
    return { ready, release }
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

  fetchLinkedFolders(server: string, force = false): Promise<void> {
    // Every change of what is shown comes through here, and without this
    // each asked every linked server again: 43 calls in the first minute
    // after a start with three of them, while they were slowest to answer.
    const key = fieldKey('folders', server)
    const known = linkedFolderLists.get(key)
    if (known && !force) return known
    const folders = useLibraryFoldersStore()
    // Deferred, so that the entry is in the map before a failure can
    // remove it.
    const load: Promise<void> = Promise.resolve().then(async () => {
      try {
        folders.setLinkedFolders(server, await this.client(server).listMusicFolders())
      } catch (error) {
        if (linkedFolderLists.get(key) === load) linkedFolderLists.delete(key)
        // The last known list stays, see stores/libraryFolders.ts.
        console.warn('[library] A linked server did not list its libraries:', error)
      }
      if ((folders.linked[server] ?? []).length > 1) {
        await this.loadLinked('folders', server, force).done
      } else {
        this.put('folders', server, [])
      }
    })
    linkedFolderLists.set(key, load)
    return load
  },
}
