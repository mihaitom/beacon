import { defineStore } from 'pinia'
import { useAuthStore } from './auth'
import { useLinkedServersStore } from './linkedServers'
import { getAccountKey } from '@/services/accountKey'
import {
  clearTakeIn,
  getTakeInSources,
  getTakeInStatus,
  stopTakeIn,
  takeInRunning,
  type TakeInStatus,
} from '@/services/connect/takeIn'
import { serverOf } from '@/services/serverIds'
import { EXTERNAL_ID_PREFIX } from '@/services/connect/externalSource'
import { useLibraryStore } from './library'

/** The linked server all of these items are on, '' when they are not all on
 * one linked server (the library's own, an external source, two servers). */
export function linkedServerOf(ids: readonly string[]): string {
  if (!ids.length || ids.some((id) => id.startsWith(EXTERNAL_ID_PREFIX))) return ''
  const server = serverOf(ids[0])
  return ids.every((id) => serverOf(id) === server) ? server : ''
}

/** How long an answer holds; a failure is asked again sooner. */
export const SOURCES_FRESH_MS = 5 * 60_000
export const SOURCES_RETRY_MS = 60_000

/** How often the queue is asked while songs are coming. */
export const STATUS_POLL_MS = 2000
// Polls failing in a row before the queue is no longer followed.
const STATUS_FAILURES_ALLOWED = 3

// The queue's poll lives outside the store, like a scan's
// (stores/library/scan.ts): it follows the songs to their scan wherever the
// person goes, the tools page open or not.
let statusTimer: ReturnType<typeof setTimeout> | null = null
let statusFailures = 0

/** The last songs arrived and their scan was started: the app's lists
 * follow once it is through, as after any scan. */
async function followScan(): Promise<void> {
  const library = useLibraryStore()
  await library.resumeScanIfRunning()
  // Through already: what it read is there to fetch.
  if (!library.scanning) await library.reloadAfterScan()
}

/**
 * Taking music in from linked servers into Beacon's own library
 * (docs/plans/own-library.md, "Taking music in from other servers").
 *
 * Which servers it can come from: only those that hand this account their
 * files, as each says itself. Asked per account and set of linked servers,
 * and again after a while, so a server that allows downloads since shows
 * up without a restart (TakeInDialog.vue, which is always mounted, asks).
 * The dialog asks the server again before anything is queued, and connect
 * before every file.
 *
 * And the queue: followed while songs are coming, and to the scan after.
 */
export const useTakeInStore = defineStore('takeIn', {
  state: () => ({
    sources: {} as Record<string, boolean>,
    /** The account and servers the answer is for; null before one. */
    askedFor: null as string | null,
    /** Until when that answer holds (Date.now()). */
    freshUntil: 0,
    loading: null as Promise<void> | null,
    /** The queue as the library last said; null before it was asked. */
    status: null as TakeInStatus | null,
    statusError: null as unknown,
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
      const loading = getTakeInSources()
        .then((sources) => {
          if (this.askedFor === key) this.sources = sources
        })
        .catch((error) => {
          console.warn('[take-in] which servers hand out files is not known:', error)
          if (this.askedFor === key) this.freshUntil = Date.now() + SOURCES_RETRY_MS
        })
        .finally(() => {
          // Not one asked for since, for other servers.
          if (this.loading === loading) this.loading = null
        })
      this.loading = loading
      return loading
    },

    /** Asks the queue, and again soon while songs are coming or their scan
     * is still to come. */
    async loadStatus(): Promise<void> {
      if (statusTimer) clearTimeout(statusTimer)
      statusTimer = null
      try {
        this.setStatus(await getTakeInStatus())
        this.statusError = null
        statusFailures = 0
      } catch (error) {
        this.statusError = error
        if (++statusFailures >= STATUS_FAILURES_ALLOWED) return
      }
      if (takeInRunning(this.status)) {
        statusTimer = setTimeout(() => void this.loadStatus(), STATUS_POLL_MS)
      }
    },

    setStatus(status: TakeInStatus): void {
      const before = takeInRunning(this.status)
      this.status = status
      if (before && !takeInRunning(status)) void followScan()
    },

    async stop(): Promise<void> {
      this.setStatus(await stopTakeIn())
    },

    async clear(): Promise<void> {
      this.setStatus(await clearTakeIn())
    },
  },
})
