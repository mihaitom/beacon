import { accountScopedKey } from './accountKey'
import { clearPersistedPlayback, usePlaybackStore } from '@/stores/playback'
import { useLibraryStore } from '@/stores/library'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'

const ACCOUNT_KEY = 'beacon.own-library-account'

/** A library set up anew answers at the same address and to the same name,
 * so what this device kept for the account looks like its own, while none of
 * the song ids in it exist any more: the queue, the cached catalog and the
 * libraries picked are dropped. Called once signed in, before anything of
 * the account is read. */
export function forgetReplacedLibrary(accountId: string | undefined): void {
  if (!accountId) return
  try {
    const key = accountScopedKey(ACCOUNT_KEY)
    if (localStorage.getItem(key) === accountId) return
    localStorage.setItem(key, accountId)
  } catch {
    // Without storage nothing was kept either.
    return
  }
  clearPersistedPlayback()
  usePlaybackStore().resetForLogout()
  useLibraryStore().resetForLogout()
  useLibraryFoldersStore().adopt([])
}
