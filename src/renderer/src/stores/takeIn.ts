import { defineStore } from 'pinia'
import { useAuthStore } from './auth'
import { useLinkedServersStore } from './linkedServers'
import { getAccountKey } from '@/services/accountKey'
import { getTakeInSources } from '@/services/connect/takeIn'
import { serverOf } from '@/services/serverIds'
import { EXTERNAL_ID_PREFIX } from '@/services/connect/externalSource'

/** The linked server all of these items are on, '' when they are not all on
 * one linked server (the library's own, an external source, two servers). */
export function linkedServerOf(ids: readonly string[]): string {
  if (!ids.length || ids.some((id) => id.startsWith(EXTERNAL_ID_PREFIX))) return ''
  const server = serverOf(ids[0])
  return ids.every((id) => serverOf(id) === server) ? server : ''
}

/**
 * Which linked servers music can be taken from into Beacon's own library
 * (docs/plans/own-library.md, "Taking music in from other servers"): only
 * those that hand this account their files, as each says itself. Asked per
 * account and set of linked servers, and again after a while, so a server
 * that allows downloads since shows up without a restart (TakeInDialog.vue,
 * which is always mounted, asks). The dialog asks the server again before
 * anything is queued, and connect before every file.
 */
/** How long an answer holds; a failure is asked again sooner. */
export const SOURCES_FRESH_MS = 5 * 60_000
export const SOURCES_RETRY_MS = 60_000

export const useTakeInStore = defineStore('takeIn', {
  state: () => ({
    sources: {} as Record<string, boolean>,
    /** The account and servers the answer is for; null before one. */
    askedFor: null as string | null,
    /** Until when that answer holds (Date.now()). */
    freshUntil: 0,
    loading: null as Promise<void> | null,
  }),

  getters: {
    /** The server key items can be taken in from, '' for none. */
    serverFor(state): (ids: readonly string[]) => string {
      return (ids) => {
        if (!useAuthStore().administersOwnLibrary) return ''
        const server = linkedServerOf(ids)
        return server && state.sources[server] ? server : ''
      }
    },
  },

  actions: {
    /** Asks connect, unless the answer for this account and these linked
     * servers still holds. Until a failure is asked again, the menus
     * simply do not offer it. */
    load(): Promise<void> {
      if (!useAuthStore().administersOwnLibrary) {
        this.sources = {}
        this.askedFor = null
        return Promise.resolve()
      }
      const servers = useLinkedServersStore()
        .servers.map((s) => s.key)
        .sort()
      const key = `${getAccountKey() ?? ''}|${servers.join(',')}`
      if (this.askedFor === key && (this.loading || Date.now() < this.freshUntil)) {
        return this.loading ?? Promise.resolve()
      }
      if (this.askedFor !== key) this.sources = {}
      this.askedFor = key
      this.freshUntil = Date.now() + SOURCES_FRESH_MS
      if (!servers.length) {
        this.sources = {}
        return Promise.resolve()
      }
      this.loading = getTakeInSources()
        .then((sources) => {
          if (this.askedFor === key) this.sources = sources
        })
        .catch((error) => {
          console.warn('[take-in] which servers hand out files is not known:', error)
          if (this.askedFor === key) this.freshUntil = Date.now() + SOURCES_RETRY_MS
        })
        .finally(() => {
          this.loading = null
        })
      return this.loading
    },
  },
})
