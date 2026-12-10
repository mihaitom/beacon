/** Which part of each server's catalogue the library store keeps in memory:
 * only what the selected libraries show, by the same rule as browsing
 * (services/library/folderScope.ts's scopeFilter, the store's albumInScope
 * and artistInScope) - tens of thousands of entries per server otherwise
 * sit there unseen. The cache keeps every server whole, so switching a
 * library on reads it back in a fraction of a second. A party's guests only
 * ever get some of what is shown (see stores/party.ts's guestLibraryFolders);
 * the stats, which count across everything, hold it all (holdCatalogue()). */
import type { LibraryCacheField } from '@/services/library/libraryCache'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { catalogueHolds } from './shared'

/** The lists that make up a catalogue. Playlists and the library map are
 * small and always stay. */
export const CATALOGUE_FIELDS = new Set<LibraryCacheField>(['songs', 'albums', 'artists'])

/** Whether every library is in memory, as with nothing selected. */
export function everythingKept(): boolean {
  return catalogueHolds.size > 0 || !useLibraryFoldersStore().active.length
}

/** Whether any of a server's libraries is shown. */
export function serverInUse(server: string): boolean {
  if (everythingKept()) return true
  const folders = useLibraryFoldersStore()
  return folders.coverage(folders.active).has(server)
}

/** Whether all of a server's catalogue is in memory - only then may its
 * part be written back to its cache, which has to stay whole. */
export function serverWhole(server: string): boolean {
  if (everythingKept()) return true
  const folders = useLibraryFoldersStore()
  return folders.coverage(folders.active).get(server) === 'all'
}

export function linkedServersInUse(): string[] {
  return useLinkedServersStore().keys.filter((key) => key && serverInUse(key))
}

export function keptInMemory(field: LibraryCacheField, server: string): boolean {
  return !CATALOGUE_FIELDS.has(field) || serverInUse(server)
}

/** What decides it, for a watcher to follow: the selection, and whether
 * the library map that narrows a partly shown server is in yet. */
export function residencyKey(mappedServers: string[]): string {
  const folders = useLibraryFoldersStore()
  const covered = everythingKept() ? 'all' : [...folders.coverage(folders.active)]
  return JSON.stringify([covered, mappedServers])
}
