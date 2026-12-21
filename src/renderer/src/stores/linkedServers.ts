import { defineStore } from 'pinia'
import { useAuthStore } from './auth'
import { useLibraryStore } from './library'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { accountScopedKey, getAccountKey } from '@/services/accountKey'
import { capabilitiesFor, type ServerCapabilities, type ServerType } from '@/services/capabilities'
import {
  deleteLinkedServer,
  getLinkedServers,
  postLinkedServer,
  renameLinkedServer,
  type LinkedServer,
  type LinkedServersAnswer,
  type LinkRequest,
  type OfferedServer,
} from '@/services/connect/linkedServers'
import { artistIds } from '@/services/library/mergeArtists'
import { serverOf } from '@/services/serverIds'

const STORAGE_KEY = 'beacon.linked-servers'

const SKIP_NOTICE_MS = 10 * 60 * 1000
/** Playback that stops always says why; this only keeps connect's word about
 * the same song and the player's own from both showing. */
const STOP_NOTICE_MS = 10 * 1000
/** When each server's songs were last said to be skipped. */
const skipNoticed = new Map<string, number>()

function load(): LinkedServer[] {
  try {
    const stored = JSON.parse(localStorage.getItem(accountScopedKey(STORAGE_KEY)) ?? '[]')
    return Array.isArray(stored) ? stored : []
  } catch {
    return []
  }
}

/**
 * The media servers linked to the account besides the main one it signs in
 * with. connect has the list and the logins; the copy here is what lets
 * their cached libraries show before connect has answered.
 */
export const useLinkedServersStore = defineStore('linkedServers', {
  state: () => ({
    servers: load(),
    offered: [] as OfferedServer[],
    /** Whether a server can be added at all; unknown until connect says. */
    allowed: null as boolean | null,
    accountConfirmed: true,
  }),

  getters: {
    byKey(state): Map<string, LinkedServer> {
      return new Map(state.servers.map((server) => [server.key, server]))
    },
    /** The servers moved from into Beacon's own library: plays that came
     * along are counted there (see the Stats page). */
    movedFrom: (state): Set<string> =>
      new Set(state.servers.filter((server) => server.moved_in > 0).map((server) => server.key)),
    /** '' for the main server, then the linked ones. */
    keys: (state): string[] => ['', ...state.servers.map((server) => server.key)],
    /** Whether an item is in a Beacon's own library, this one's or a linked
     * one's. */
    isOwnLibrary(): (id: string | null | undefined) => boolean {
      return (id) => {
        const server = this.byKey.get(serverOf(id))
        return server ? server.software === 'beacon' : useAuthStore().isOwnLibrary
      }
    },
    /** What the server an item is on can do. What this Beacon as a whole
     * allows stays authStore.capabilities: being admin on a linked server
     * means nothing outside of it. */
    capabilitiesOf(): (id: string | null | undefined) => ServerCapabilities {
      return (id) => {
        const server = this.byKey.get(serverOf(id))
        if (!server) return useAuthStore().capabilities
        return {
          ...capabilitiesFor(server.server_type, server.is_admin, server.software),
          // Both go through Navidrome's own API, which connect only speaks
          // with the main server.
          smartPlaylistEditor: false,
          playlistAdmin: false,
        }
      }
    },
    /** Whether an item takes 1-5 stars, for an artist on any server it is
     * on. */
    takesRating(): (item: { id: string; elsewhere?: string[] }) => boolean {
      return (item) => artistIds(item).some((id) => this.capabilitiesOf(id).personalRating)
    },
    /** Whether a list across all servers has any use for the capability. */
    anyServerHas(): (capability: 'favorites' | 'personalRating') => boolean {
      return (capability) =>
        useAuthStore().capabilities[capability] ||
        this.servers.some(
          (server) =>
            capabilitiesFor(server.server_type, server.is_admin, server.software)[capability],
        )
    },
    /** The types whose columns and filters a list can show. */
    serverTypes(state): ServerType[] {
      return [...new Set([useAuthStore().serverType, ...state.servers.map((s) => s.server_type)])]
    },
    /** The account's name on the server an item is on. */
    usernameOf(): (id: string) => string {
      return (id) => this.byKey.get(serverOf(id))?.username ?? useAuthStore().username
    },
    typeOf(): (server: string) => ServerType {
      return (server) => this.byKey.get(server)?.server_type ?? useAuthStore().serverType
    },
    nameOf(): (server: string) => string {
      return (server) => {
        if (server) return this.byKey.get(server)?.name ?? ''
        const { serverUrl, isOwnLibrary } = useAuthStore()
        // Its address is 127.0.0.1, beside connect: no name at all.
        if (isOwnLibrary) return i18n.global.t('settings.ownLibrary.serverName')
        try {
          return new URL(serverUrl).hostname
        } catch {
          return serverUrl
        }
      }
    },
    /** The name of the server an item is on, null with only one server. */
    labelOf(): (id: string) => string | null {
      return (id) => (this.servers.length ? this.nameOf(serverOf(id)) : null)
    },
  },

  actions: {
    adopt(answer: LinkedServersAnswer): void {
      this.allowed = answer.allowed
      this.accountConfirmed = answer.account_confirmed
      this.servers = answer.servers
      this.offered = answer.offered
      try {
        localStorage.setItem(accountScopedKey(STORAGE_KEY), JSON.stringify(answer.servers))
      } catch {
        // Non-critical: connect has the list.
      }
      useLibraryStore().followLinkedServers()
    },

    async load(check = false): Promise<void> {
      const account = getAccountKey()
      try {
        const answer = await getLinkedServers(check)
        // Another account may have signed in while connect was answering.
        if (getAccountKey() === account) this.adopt(answer)
      } catch (error) {
        console.error('[linkedServers] Failed to load the list:', error)
      }
    },

    /** Says that the songs of a server are being skipped, and why - once in
     * a while, not for every song. `stopped` if nothing else was left. */
    noticeSkipped(key: string, state: LinkedServer['state'] | 'unknown', stopped = false): void {
      const server = this.byKey.get(key)
      if (!server || state === 'ok' || state === 'unknown') return
      server.state = state
      const now = Date.now()
      const pause = stopped ? STOP_NOTICE_MS : SKIP_NOTICE_MS
      if (now - (skipNoticed.get(key) ?? -Infinity) < pause) return
      skipNoticed.set(key, now)
      emitter.emit('toast', {
        level: 'error',
        title: i18n.global.t(`player.serverAway.${state}`, { server: server.name }),
        message: i18n.global.t('player.serverAway.skipped'),
      })
    },

    /** Links a server, or signs in to one again (`replaces`). Answers the
     * key of one that was not linked before. */
    async link(request: LinkRequest): Promise<string | null> {
      const again = this.byKey.has(request.replaces ?? '')
      const answer = await postLinkedServer(request)
      this.adopt(answer)
      if (!again) return answer.key
      // The other login may see other libraries.
      void useLibraryStore().reloadServer(answer.key)
      return null
    },

    async rename(key: string, name: string): Promise<void> {
      this.adopt(await renameLinkedServer(key, name))
    },

    async unlink(key: string): Promise<void> {
      this.adopt(await deleteLinkedServer(key))
    },

    reloadForAccount(): void {
      this.servers = load()
      this.offered = []
      this.allowed = null
      this.accountConfirmed = true
      useLibraryStore().followLinkedServers()
    },
  },
})
