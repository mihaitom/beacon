/** The library store's lists as cached in IndexedDB: which fields there
 * are, how long each stays fresh, and reading, writing and clearing them. */
import { toRaw } from 'vue'
import { accountScopedKey, getAccountKey } from '@/services/accountKey'
import {
  clearLibraryFields,
  LEGACY_CACHE_KEY,
  readLibraryField,
  writeLibraryField,
  type StoredLibraryField,
} from './libraryCacheStore'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { Album, Artist, Playlist, Song } from '@/types/library'
import type { FolderMembership } from './folderScope'
import { withRetry } from './catalogFetch'
import { sameItems } from './sameItems'

// The library data that's expensive to fetch in full but rarely changes
// between app launches. One record per kind (see
// services/library/libraryCacheStore.ts for why it is IndexedDB and no
// longer one localStorage blob), keyed per account.
export type LibraryCacheField = 'songs' | 'artists' | 'albums' | 'playlists' | 'folders'

export const CACHE_FIELDS: LibraryCacheField[] = [
  'songs',
  'artists',
  'albums',
  'playlists',
  'folders',
]

export interface LibraryCacheTypes {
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
 * list's "recently added" order sorts by. Songs to 2 for `genres`, to 3 for
 * `credits`. */
const CACHE_SCHEMA: Partial<Record<LibraryCacheField, number>> = {
  artists: 2,
  albums: 3,
  songs: 3,
}
const BASE_CACHE_SCHEMA = 1

/** Fields whose older shape still reads: shown at once and refreshed behind
 * it, instead of being thrown away. A whole song catalogue takes long to
 * fetch on Jellyfin, without `genres` a song still has its first one, and
 * without `credits` its artists still go by name. */
const OLD_SHAPE_READS = new Set<LibraryCacheField>(['songs'])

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
export function fieldKey(field: LibraryCacheField, server = ''): string {
  const account = getAccountKey()
  const name = server ? `${server}::${field}` : field
  return account ? `${account}::${name}` : name
}

export function isFresh(field: LibraryCacheField, fetchedAt: number, server = ''): boolean {
  return Date.now() - fetchedAt < cacheTtl(field, server)
}

export async function readCacheField<K extends LibraryCacheField>(
  field: K,
  server = '',
): Promise<StoredLibraryField<LibraryCacheTypes[K]> | null> {
  await migrateLegacyCache()
  const record = await readLibraryField<LibraryCacheTypes[K]>(fieldKey(field, server))
  // Written by an older Beacon, before the items carried the fields this
  // version reads — see CACHE_SCHEMA. Treated as no cache at all, or as a
  // stale one, so the caller refetches it.
  if (record && (record.schema ?? BASE_CACHE_SCHEMA) < cacheSchema(field)) {
    return OLD_SHAPE_READS.has(field) ? { ...record, fetchedAt: 0 } : null
  }
  return record
}

/** IndexedDB structured-clones what it stores, and a reactive proxy cannot be
 * cloned - so the store's own state (or an item read out of it) has to go in
 * raw. Otherwise the write fails quietly and the cache keeps the old list. */
export function saveLibraryCacheField<K extends LibraryCacheField>(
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

export function clearServerCache(server: string): Promise<void> {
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

/** Shows a cached value instantly (if there is one) while `fetcher` refreshes
 * it in the background — unless the cache is still within CACHE_TTL_MS, in
 * which case it's shown as-is with no refetch at all (see
 * LibraryCacheSnapshot.fetchedAt's comment for why this matters). Updates
 * both state (via `onResult`) and the cache once a refresh actually runs —
 * a no-op visually unless something actually changed since. Falls back to a
 * plain withLoading()-wrapped fetch (drives the caller's usual loading
 * spinner/skeleton) when there's no cache yet. */
export async function cachedFetch<K extends LibraryCacheField>(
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
        if (!sameItems(cached.items, fresh)) onResult(fresh)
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
