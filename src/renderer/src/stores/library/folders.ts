/** The server's libraries, and which albums and artists each holds. */
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { isFresh, readCacheField, saveLibraryCacheField } from '@/services/library/libraryCache'
import { fetchMembership, withRetry, type Pace } from '@/services/library/catalogFetch'
import { foldersChangedSinceLastStart } from '@/services/library/folderScope'
import { wantedFields } from './shared'
import type { LibraryContext } from './context'

export interface FolderActions {
  fetchMusicFolders(): Promise<void>
  fetchFolderMembership(force?: boolean): Promise<void>
}

export const folderActions: FolderActions & ThisType<LibraryContext> = {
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
    const fetcher = (pace: Pace) => {
      const client = this.client()
      return Promise.all(ids.map((id) => fetchMembership(client, id, pace)))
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
      // A map already in use has no hurry.
      const fresh = await withRetry(() => fetcher(cached && matches ? 'background' : 'now'))
      this.put('folders', '', fresh)
      await saveLibraryCacheField('folders', fresh)
    } catch (error) {
      // Without a map everything stays visible, which is the safe side.
      console.error('[library] Fetching what each library holds failed:', error)
    }
  },
}
