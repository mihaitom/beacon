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
 * those that hand this account their files, as each says itself. Asked once
 * per account and set of linked servers (TakeInDialog.vue, which is always
 * mounted, asks); the dialog asks the server again before anything is
 * queued, so a server that changed its mind since is refused there.
 */
export const useTakeInStore = defineStore('takeIn', {
  state: () => ({
    sources: {} as Record<string, boolean>,
    /** The account and servers the answer is for; null before one. */
    askedFor: null as string | null,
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
    /** Asks connect, unless already asked for this account and these
     * linked servers. A failure is not asked again until either changes:
     * the menus then simply do not offer it. */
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
      if (this.askedFor === key) return this.loading ?? Promise.resolve()
      this.askedFor = key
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
        })
        .finally(() => {
          this.loading = null
        })
      return this.loading
    },
  },
})
