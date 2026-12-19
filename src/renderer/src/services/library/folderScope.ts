/** Which of the library's albums and artists the selected libraries let
 * through - the library store's scope getters, and the bookkeeping around
 * them. */
import { accountScopedKey } from '@/services/accountKey'
import { serverOf } from '@/services/serverIds'

/** Which albums and artists one library holds. No server says which library
 * a song or album is in, so this is asked library by library and kept
 * beside the catalogue, which itself stays whole. */
export interface FolderMembership {
  id: string
  albumIds: string[]
  artistIds: string[]
}

const SEEN_FOLDERS_KEY = 'beacon.library-folders-seen'

/** Whether the server lists other libraries than at the last start, and
 * remembers the new list. An empty list says nothing - the server does not
 * know the call, or it failed - so it neither counts nor is kept. */
export function foldersChangedSinceLastStart(ids: string[]): boolean {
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

export type Coverage = Map<string, 'all' | Set<string>>

/** What scopeFilter() needs of stores/libraryFolders.ts. */
export interface FolderSelection {
  active: string[]
  coverage(ids: readonly string[]): Coverage
  groups: readonly { server: string }[]
}

/** A filter over ids for the active selection, or null when nothing is
 * filtered. An id no library claims passes: the map is fetched separately
 * from the catalogue and can be older than it, and an album scanned in
 * since is better shown than missing until the next refresh. A server none
 * of whose libraries is selected needs no map: its ids say where they are. */
export function scopeFilter(
  membership: FolderMembership[],
  folders: FolderSelection,
  ids: (entry: FolderMembership) => string[],
): ((id: string) => boolean) | null {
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
export function isMapped(membership: FolderMembership[], covered: Coverage): boolean {
  return [...covered].every(
    ([server, chosen]) =>
      chosen === 'all' || membership.some((entry) => serverOf(entry.id) === server),
  )
}
