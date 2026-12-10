import { defineStore } from 'pinia'
import { accountScopedKey } from '@/services/accountKey'
import { i18n } from '@/i18n'
import { serverOf, wholeServerId } from '@/services/serverIds'
import { useLinkedServersStore } from './linkedServers'
import type { MusicFolder } from '@/types/library'

const STORAGE_KEY = 'beacon.library-folders'
const LINKED_KEY = 'beacon.linked-folders'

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

function loadLinked(): Record<string, MusicFolder[]> {
  try {
    return JSON.parse(localStorage.getItem(accountScopedKey(LINKED_KEY)) ?? '{}') ?? {}
  } catch {
    return {}
  }
}

/** One server's libraries as the selector lists them. */
export interface FolderGroup {
  server: string
  name: string
  folders: MusicFolder[]
}

/**
 * Which of the servers' libraries ("music folders") the app shows. Follows
 * the account across devices; an empty selection means all of them.
 *
 * The stored choice is kept as it was even when the server no longer lists
 * one of its libraries - a library can be unshared and shared again, and the
 * list may simply not be loaded yet. What reaches the server is `active`,
 * which only ever names libraries it has just reported: Navidrome fails the
 * whole request over a single id the user cannot see.
 *
 * A linked server's list is remembered instead: with only that server chosen
 * and the server off, "none of them is known" would mean "show everything".
 */
export const useLibraryFoldersStore = defineStore('libraryFolders', {
  state: () => ({
    /** What the main server lists. */
    main: [] as MusicFolder[],
    /** What each linked server listed when it last answered, by its key. */
    linked: loadLinked(),
    selected: load(),
  }),
  getters: {
    groups(state): FolderGroup[] {
      const servers = useLinkedServersStore()
      if (!servers.servers.length) return [{ server: '', name: '', folders: state.main }]
      return servers.keys.map((server) => {
        const name = servers.nameOf(server)
        const listed = (server ? state.linked[server] : state.main) ?? []
        if (listed.length > 1) return { server, name, folders: listed }
        // A server with one library is told apart by its own name: the
        // library is called "Music" on all of them. One that lists none
        // counts too: it may be off, or not list them at all, and its music
        // has to be choosable all the same.
        const id = (!server && listed[0]?.id) || wholeServerId(server)
        return { server, name, folders: [{ id, name }] }
      })
    },
    folders(): MusicFolder[] {
      return this.groups.flatMap((group) => group.folders)
    },
    /** Only with more than one library is there anything to choose. */
    choosable(): boolean {
      return this.folders.length > 1
    },
    /** The folders by names that stand on their own, for a flat list. */
    labelledFolders(): MusicFolder[] {
      return this.groups.flatMap((group) =>
        this.groups.length > 1 && group.folders.length > 1
          ? group.folders.map(({ id, name }) => ({ id, name: `${group.name}: ${name}` }))
          : group.folders,
      )
    },
    /** The selection as it is sent and filtered by; empty means all. A
     * selection covering every library is "all" too, so a library added on
     * the server later shows up instead of being left out. */
    active(state): string[] {
      const known = new Set(this.folders.map((folder) => folder.id))
      const active = new Set<string>()
      for (const id of state.selected) {
        if (known.has(id)) active.add(id)
        // A linked server that went from one library to several, or back,
        // is still the server that was chosen.
        else if (serverOf(id)) {
          const group = this.groups.find((entry) => entry.server === serverOf(id))
          for (const folder of group?.folders ?? []) active.add(folder.id)
        }
      }
      return active.size === known.size ? [] : [...active]
    },
    /** The libraries shown, each by id - `active` spelt out. */
    shown(): string[] {
      return this.active.length ? this.active : this.folders.map((folder) => folder.id)
    },
    /** How much of each server `ids` covers; a server it leaves out is not
     * in the map. */
    coverage(): (ids: readonly string[]) => Map<string, 'all' | Set<string>> {
      return (ids) => {
        const wanted = new Set(ids)
        const covered = new Map<string, 'all' | Set<string>>()
        for (const { server, folders } of this.groups) {
          const chosen = folders.filter((folder) => wanted.has(folder.id))
          if (!chosen.length) continue
          const all = chosen.length === folders.length
          covered.set(server, all ? 'all' : new Set(chosen.map((folder) => folder.id)))
        }
        return covered
      }
    },
    /** The servers a list is asked from, each with the libraries to narrow
     * it to (none for all of its). */
    sources(): { server: string; folders: string[] }[] {
      if (!this.active.length) {
        return this.groups.map(({ server }) => ({ server, folders: [] }))
      }
      return [...this.coverage(this.active)].map(([server, chosen]) => ({
        server,
        folders: chosen === 'all' ? [] : [...chosen],
      }))
    },
    /** What the selector's button says: all, the one library, or the first
     * and how many more. */
    label(): string {
      const names = this.active.map(
        (id) => this.labelledFolders.find((folder) => folder.id === id)?.name ?? id,
      )
      if (!names.length) return i18n.global.t('library.allLibraries')
      if (names.length === 1) return names[0] ?? ''
      return i18n.global.t('library.librariesShown', { first: names[0], n: names.length - 1 })
    },
  },
  actions: {
    setFolders(folders: MusicFolder[]): void {
      this.main = folders
    },

    setLinkedFolders(server: string, folders: MusicFolder[]): void {
      const linked = { ...this.linked, [server]: folders }
      const known = new Set(useLinkedServersStore().keys)
      this.linked = Object.fromEntries(Object.entries(linked).filter(([key]) => known.has(key)))
      try {
        localStorage.setItem(accountScopedKey(LINKED_KEY), JSON.stringify(this.linked))
      } catch {
        // Asked again at the next start.
      }
    },

    /** The user's own choice: kept here and synced to the account. */
    select(ids: readonly string[]): void {
      this.adopt(ids)
      void import('@/services/connect/accountSettings').then(({ pushAccountSettings }) =>
        pushAccountSettings({ libraryFolders: this.selected }).catch(() => {}),
      )
    },

    /** Takes one server's libraries out of what is shown. */
    leaveOut(server: string): void {
      const shown = this.active.length ? this.active : this.folders.map((folder) => folder.id)
      this.select(shown.filter((id) => serverOf(id) !== server))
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
      this.main = []
      this.linked = loadLinked()
      this.selected = load()
    },
  },
})
