import { defineStore } from 'pinia'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { useAuthStore } from './auth'
import { useLibraryStore } from './library'
import { useLinkedServersStore } from './linkedServers'
import { getAccountKey } from '@/services/accountKey'
import { listMeasureLibraries, ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  getTakeInDownload,
  startTakeIn,
  type TakeInDownload,
  type TakeInTarget,
} from '@/services/connect/takeIn'
import { getDownloadSources } from '@/services/connect/downloads'
import { formatNumber } from '@/services/library/statsFormat'
import { serverOf } from '@/services/serverIds'
import { EXTERNAL_ID_PREFIX } from '@/services/connect/externalSource'

/** The linked server all of these items are on, '' when they are not all on
 * one linked server (the library's own, an external source, two servers). */
export function linkedServerOf(ids: readonly string[]): string {
  if (!ids.length || ids.some((id) => id.startsWith(EXTERNAL_ID_PREFIX))) return ''
  const server = serverOf(ids[0])
  return ids.every((id) => serverOf(id) === server) ? server : ''
}

/** A download asked for from a button or menu: what, and its name to say. */
export interface TakeInRequest extends TakeInTarget {
  name: string
}

/** Refusals worded in the app; anything else is shown as it came. */
const REFUSALS = [
  'downloads_not_allowed',
  'unknown_server',
  'nothing_found',
  'server_unreadable',
  'too_many_songs',
  'read_only',
  'unreachable',
  'no_space',
  'unavailable',
  'not_of_this_server',
] as const

/** Reasons a song failed that are worded; others are shown as they came. */
const WHYS = [
  'read_only',
  'unreachable',
  'no_space',
  'unknown_format',
  'refused',
  'not_found',
  'server',
  'incomplete',
  'unreadable',
  'length',
  'too_large',
  'stalled',
  'write',
] as const

/** How long an answer holds; a failure is asked again sooner. */
export const SOURCES_FRESH_MS = 5 * 60_000
export const SOURCES_RETRY_MS = 60_000

/** How often a download is asked how far it got. */
export const DOWNLOAD_POLL_MS = 3000
// Asks failing in a row before a download is no longer followed.
const POLL_FAILURES_ALLOWED = 3

function t(key: string, values: Record<string, unknown> = {}, plural?: number): string {
  return plural === undefined ? i18n.global.t(key, values) : i18n.global.t(key, values, plural)
}

function number(n: number): string {
  return formatNumber(n, i18n.global.locale)
}

/** The songs of a download are in place and their scan started: the
 * app's lists follow once it is through, as after any scan. */
async function followScan(): Promise<void> {
  const library = useLibraryStore()
  await library.resumeScanIfRunning()
  // Through already: what it read is there to fetch.
  if (!library.scanning) await library.reloadAfterScan()
}

/** What came of a finished download, in a sentence. */
function result(d: TakeInDownload): string {
  const parts = [t('library.takeIn.resultDone', { n: number(d.done) })]
  if (d.there) parts.push(t('library.takeIn.resultThere', { n: number(d.there) }))
  const first = d.failed[0]
  if (first) {
    const why = (WHYS as readonly string[]).includes(first.why)
      ? t(`library.takeIn.why.${first.why}`)
      : first.why
    parts.push(
      t('library.takeIn.resultFailed', { n: number(d.failed.length), title: first.title, why }),
    )
  }
  return parts.join(' · ')
}

/**
 * Downloading music from linked servers into Beacon's own library
 * (docs/plans/own-library.md, "Downloading from other servers").
 *
 * Which servers it can come from: only those that hand this account their
 * files, as each says itself. The same answer, the main server's included,
 * decides where saving to this device is offered, to any account
 * (services/library/saveToDevice.ts). Asked per account and set of linked
 * servers, and again after a while, so a server that allows downloads since shows
 * up without a restart (TakeInDialog.vue, which is always mounted, asks).
 * connect asks the server again before a download, and before every file.
 *
 * A download is said when it starts and when it is through, and the
 * library read again after its scan, wherever the person went meanwhile.
 */
export const useTakeInStore = defineStore('takeIn', {
  state: () => ({
    /** By server key, '' for the main server. */
    sources: {} as Record<string, boolean>,
    /** The account and servers the answer is for; null before one. */
    askedFor: null as string | null,
    /** Until when that answer holds (Date.now()). */
    freshUntil: 0,
    loading: null as Promise<void> | null,
    /** The downloads being followed: the ids of what each was asked for. */
    downloading: {} as Record<string, string[]>,
    /** A download waiting for its library to be picked (TakeInDialog.vue). */
    picking: null as { request: TakeInRequest; libraries: { id: number; name: string }[] } | null,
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
    /** Whether a download of any of these items is under way. */
    downloadingAny(state): (ids: readonly string[]) => boolean {
      return (ids) =>
        Object.values(state.downloading).some((of) => of.some((id) => ids.includes(id)))
    },
  },

  actions: {
    /** Asks connect, unless the answer for this account and these linked
     * servers still holds. Until a failure is asked again, the menus
     * simply do not offer it. */
    load(): Promise<void> {
      if (!useAuthStore().authenticated) {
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
      const loading = getDownloadSources()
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

    /** Downloads what was asked for into the library, or asks which one
     * first when there are several. */
    async download(request: TakeInRequest): Promise<void> {
      let libraries: { id: number; name: string }[]
      try {
        libraries = (await listMeasureLibraries())
          .filter((l) => l.writable)
          .map(({ id, name }) => ({ id, name }))
      } catch (error) {
        emitter.emit('toast', ['error', t('library.takeIn.notStarted'), String(error)])
        return
      }
      const [first, ...more] = libraries
      if (!first) {
        emitter.emit('toast', ['error', request.name, t('library.takeIn.noWritable')])
      } else if (!more.length) {
        await this.start(request, first.id)
      } else {
        this.picking = { request, libraries }
      }
    },

    /** Hands the download to the library and follows it until through. */
    async start(request: TakeInRequest, library: number): Promise<void> {
      const { name, ...target } = request
      try {
        const asked = await startTakeIn(target, library)
        if (!asked.download) {
          emitter.emit('toast', ['information', name, t('library.takeIn.allThere')])
          return
        }
        emitter.emit('toast', [
          'success',
          t('library.takeIn.started', { n: number(asked.fetched) }, asked.fetched),
          name,
        ])
        this.downloading[asked.download] = [
          ...(target.artists ?? []),
          ...(target.albums ?? []),
          ...(target.songs ?? []),
        ]
        this.follow(asked.download, name)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        const message = (REFUSALS as readonly (string | null)[]).includes(key)
          ? t(`library.takeIn.refused.${key}`)
          : String(error)
        emitter.emit('toast', ['error', t('library.takeIn.notStarted'), message])
      }
    },

    /** Asks how far a download got, until it is through. A download no
     * longer in `downloading` (logged out meanwhile) is not asked again. */
    follow(id: string, name: string, failures = 0): void {
      setTimeout(async () => {
        if (!(id in this.downloading)) return
        let d: TakeInDownload
        try {
          d = await getTakeInDownload(id)
        } catch (error) {
          // Not known (the library started again) or not asked any more.
          if (ownLibraryErrorKey(error) === 'not_found' || failures + 1 >= POLL_FAILURES_ALLOWED) {
            delete this.downloading[id]
            void followScan()
          } else {
            this.follow(id, name, failures + 1)
          }
          return
        }
        if (!(id in this.downloading)) return
        if (d.state !== 'finished') {
          this.follow(id, name)
          return
        }
        delete this.downloading[id]
        emitter.emit('toast', [
          !d.failed.length ? 'success' : d.done || d.there ? 'information' : 'error',
          t('library.takeIn.finished', { name }),
          result(d),
        ])
        if (d.done) void followScan()
      }, DOWNLOAD_POLL_MS)
    },

    /** Forgets every download followed and what the servers said. */
    resetForLogout(): void {
      this.$reset()
    },
  },
})
