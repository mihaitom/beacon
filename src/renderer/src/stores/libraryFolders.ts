import { defineStore } from 'pinia'
import { accountScopedKey } from '@/services/accountKey'
import { i18n } from '@/i18n'
import type { MusicFolder } from '@/types/library'

const STORAGE_KEY = 'beacon.library-folders'

/** Ids only, each once. Whether an id still exists is not decided here: the
 * server's list may not have arrived yet, and a stored choice must survive
 * that moment (see `active`). */
export function sanitizeFolderIds(ids: unknown): string[] | null {
  if (!Array.isArray(ids)) return null
  return [...new Set(ids.filter((id): id is string => typeof id === 'string' && id !== ''))]
}

function load(): string[] {
  try {
    const raw = localStorage.getItem(accountScopedKey(STORAGE_KEY))
    return (raw ? sanitizeFolderIds(JSON.parse(raw)) : null) ?? []
  } catch {
    return []
  }
}

/**
 * Which of the server's libraries ("music folders") the app shows. Follows
 * the account across devices; an empty selection means all of them.
 *
 * The stored choice is kept as it was even when the server no longer lists
 * one of its libraries - a library can be unshared and shared again, and the
 * list may simply not be loaded yet. What reaches the server is `active`,
 * which only ever names libraries it has just reported: Navidrome fails the
 * whole request over a single id the user cannot see.
 */
export const useLibraryFoldersStore = defineStore('libraryFolders', {
  state: () => ({
    folders: [] as MusicFolder[],
    selected: load(),
  }),
  getters: {
    /** Only with more than one library is there anything to choose. */
    choosable: (state): boolean => state.folders.length > 1,
    /** The selection as it is sent and filtered by; empty means all. A
     * selection covering every library is "all" too, so a library added on
     * the server later shows up instead of being left out. */
    active(state): string[] {
      const known = new Set(state.folders.map((folder) => folder.id))
      const active = state.selected.filter((id) => known.has(id))
      return active.length === known.size ? [] : active
    },
    /** What the selector's button says: all, the one library, or the first
     * and how many more. */
    label(): string {
      const names = this.active.map(
        (id) => this.folders.find((folder) => folder.id === id)?.name ?? id,
      )
      if (!names.length) return i18n.global.t('library.allLibraries')
      if (names.length === 1) return names[0] ?? ''
      return i18n.global.t('library.librariesShown', { first: names[0], n: names.length - 1 })
    },
  },
  actions: {
    setFolders(folders: MusicFolder[]): void {
      this.folders = folders
    },

    /** The user's own choice: kept here and synced to the account. */
    select(ids: readonly string[]): void {
      this.adopt(ids)
      void import('@/services/connect/accountSettings').then(({ pushAccountSettings }) =>
        pushAccountSettings({ libraryFolders: this.selected }).catch(() => {}),
      )
    },

    /** A choice made elsewhere (the account's synced settings): kept, not
     * pushed back. */
    adopt(ids: readonly string[]): void {
      this.selected = sanitizeFolderIds([...ids]) ?? []
      try {
        localStorage.setItem(accountScopedKey(STORAGE_KEY), JSON.stringify(this.selected))
      } catch {
        // Non-critical: the account's copy still has it.
      }
    },

    reloadForAccount(): void {
      this.folders = []
      this.selected = load()
    },
  },
})
