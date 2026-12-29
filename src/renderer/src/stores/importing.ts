import { defineStore } from 'pinia'
import { markRaw } from 'vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { accountScopedKey } from '@/services/accountKey'
import {
  describeImportRefusal,
  getImportFolder,
  joinImports,
  keepImportsApart,
  splitImport,
  stopImport,
  takeIn,
  type ImportAlbum,
  type ImportFolder,
  type ImportRefusal,
  type ImportTake,
  type ImportTaken,
} from '@/services/connect/importing'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { isBackingOff } from '@/services/connect/pollGate'
import { useLibraryStore } from './library'

const LIBRARY_KEY = 'beacon.import-library'

/** While albums are being taken in, and while files only arrive. */
export const BUSY_POLL_MS = 2_000
/** While a folder is read: often enough to see it move, for an answer that
 * names thousands of albums. */
export const READING_POLL_MS = 5_000
export const IDLE_POLL_MS = 10_000
/** How long albums just taken in are waited for until the library has read
 * them, when no page is watching. */
export const READING_MS = 60_000

function t(key: string, named: Record<string, unknown> = {}, n?: number): string {
  return n === undefined ? i18n.global.t(key, named) : i18n.global.t(key, named, n)
}

function rememberedLibrary(): number {
  try {
    return Number(localStorage.getItem(accountScopedKey(LIBRARY_KEY))) || 0
  } catch {
    return 0
  }
}

/** The album may be put into the folder and taken in a second time. */
function entryKey({ id, at }: ImportTaken): string {
  return `${id}@${at}`
}

const isUnderway = ({ state }: ImportAlbum): boolean => state === 'queued' || state === 'taking'

// Outside the state: no business of a component.
let watchers = 0
let timer: ReturnType<typeof setTimeout> | undefined
// Which asking is the last: an earlier one answers for nobody.
let asked = 0
// Taken in, and which of them the library had read, at the last look; null
// before the first, which has nothing to compare with.
let known: Map<string, boolean> | null = null
let underway = new Set<string>()
/** What ended since the last notice: one for many albums, not one each. */
let ended: { taken: ImportTaken[]; failed: ImportAlbum[]; unread: boolean } = nothingEnded()

let readingUntil = 0

function nothingEnded() {
  return { taken: [], failed: [], unread: false }
}

/**
 * The import folder (docs/plans/tagging.md, C): what waits there, and what
 * became of albums taken in. Asked while a page shows it, and beyond that
 * until the albums on their way are through, for the notice and the lists.
 */
export const useImportingStore = defineStore('importing', {
  state: () => ({
    /** Null until the library was asked. */
    folder: null as ImportFolder | null,
    failed: false,
    libraries: [] as OwnLibrary[],
    librariesFailed: false,
    /** The library chosen last, 0 for none. */
    chosen: rememberedLibrary(),
  }),

  getters: {
    /** Where albums go: the one chosen last, as long as there is one. */
    libraryId(state): number {
      const { libraries, chosen } = state
      return (libraries.find(({ id }) => id === chosen) ?? libraries[0])?.id ?? 0
    },
    /** How many albums wait for the administrator. */
    ready(state): number {
      return state.folder?.albums.filter((album) => album.state === 'ready').length ?? 0
    },
    busy(state): boolean {
      return !!state.folder?.albums.some(isUnderway)
    },
  },

  actions: {
    /** A page shows the folder from now on; unwatch() when it is left. */
    watch(): void {
      watchers += 1
      if (watchers > 1) return
      void this.load()
    },

    unwatch(): void {
      watchers = Math.max(0, watchers - 1)
      if (!watchers && !this.unfinished()) clearTimeout(timer)
    },

    async loadLibraries(): Promise<void> {
      this.chosen ||= rememberedLibrary()
      try {
        this.libraries = await listLibraries()
        this.librariesFailed = false
      } catch (error) {
        console.error('[importing] libraries not loaded:', error)
        this.librariesFailed = true
      }
    },

    chooseLibrary(id: number): void {
      this.chosen = id
      // It may have an album in another edition.
      if (this.folder) void this.load()
      try {
        localStorage.setItem(accountScopedKey(LIBRARY_KEY), String(id))
      } catch {
        // Then it is only not remembered.
      }
    },

    /** Asks now, and again later for as long as anybody wants to know. */
    async load(): Promise<void> {
      const mine = ++asked
      clearTimeout(timer)
      if (!isBackingOff()) {
        try {
          const folder = await getImportFolder(this.libraryId || this.chosen)
          if (mine !== asked) return
          // Thousands of albums, replaced as a whole and never changed.
          this.folder = markRaw(folder)
          this.failed = false
          this.compare(folder)
        } catch (error) {
          if (mine !== asked) return
          console.warn('[importing] the folder was not read:', error)
          this.failed = true
        }
      }
      const soon = this.unfinished()
      if (watchers || soon) {
        timer = setTimeout(
          () => void this.load(),
          soon
            ? BUSY_POLL_MS
            : this.folder?.looking || this.folder?.toRead
              ? READING_POLL_MS
              : IDLE_POLL_MS,
        )
      }
    },

    /** Albums are on their way, or just through and not read yet. */
    unfinished(): boolean {
      if (this.busy) return true
      return Date.now() < readingUntil && !!this.folder?.taken.some(({ albumId }) => !albumId)
    },

    /** What ended since the last look, told once everything is through. */
    compare({ albums, taken }: ImportFolder): void {
      const before = known
      known = new Map(taken.map((entry) => [entryKey(entry), !!entry.albumId]))
      if (before) {
        const added = taken.filter((entry) => !before.has(entryKey(entry)))
        ended.taken.push(...added)
        // Its album is in the lists only once the library has read it.
        ended.unread ||= taken.some(
          (entry) => !!entry.albumId && before.get(entryKey(entry)) === false,
        )
      }
      ended.failed.push(
        ...albums.filter((album) => album.state === 'failed' && underway.has(album.id)),
      )
      underway = new Set(albums.filter(isUnderway).map(({ id }) => id))
      if (underway.size) return
      const { taken: done, failed, unread } = ended
      ended = nothingEnded()
      if (done.length || unread) this.refresh()
      if (done.length) {
        readingUntil = Date.now() + READING_MS
        this.reportTaken(done)
      }
      if (failed.length) this.reportFailed(failed)
    },

    /** Everything showing the library reads it again, as after a change of
     * tags (stores/tagging.ts). */
    refresh(): void {
      const library = useLibraryStore()
      library.albumCache = {}
      library.artistCache = {}
      emitter.emit('tagsChanged', { songs: [], albums: [] })
      void library.reloadAfterScan()
    },

    reportTaken(taken: ImportTaken[]): void {
      const [first] = taken
      const n = taken.length
      const songs = taken.reduce((sum, entry) => sum + entry.songs, 0)
      emitter.emit('toast', [
        'success',
        n === 1
          ? t('importing.finished', { name: first!.name || t('tagging.unnamed') })
          : t('importing.finishedMany', { n: i18n.global.n(n) }, n),
        t('importing.songsAdded', { n: i18n.global.n(songs) }, songs),
      ])
    },

    reportFailed(failed: ImportAlbum[]): void {
      const [first] = failed
      const n = failed.length
      const name = first!.name || first!.folder || t('tagging.unnamed')
      emitter.emit('toast', [
        'error',
        n === 1
          ? t('importing.failed', { name })
          : t('importing.failedMany', { n: i18n.global.n(n) }, n),
        n === 1
          ? describeImportRefusal(first!.error, first!.detail, t)
          : t('importing.failedManyHint'),
      ])
    },

    /** Has albums taken in and follows them. Answers those refused. */
    async take(albums: ImportTake[]): Promise<ImportRefusal[]> {
      // Without a look before, everything taken in earlier would seem new.
      if (!known) await this.load()
      const refused = await takeIn(albums)
      // One small enough can be through, or have failed, by the next look.
      const no = new Set(refused.map(({ id }) => id))
      for (const { id } of albums) if (!no.has(id)) underway.add(id)
      await this.load()
      return refused
    },

    /** What waits in line stays in the folder. */
    async stop(): Promise<void> {
      await stopImport()
      await this.load()
    },

    /** Makes one album of several and answers its id; theirs are gone. */
    async join(albums: string[]): Promise<string> {
      const id = await joinImports(albums)
      await this.load()
      return id
    },

    async keepApart(albums: string[]): Promise<void> {
      await keepImportsApart(albums)
      await this.load()
    },

    async split(album: string): Promise<void> {
      await splitImport(album)
      await this.load()
    },

    /** The library goes on; nobody here is left to be told. */
    resetForLogout(): void {
      clearTimeout(timer)
      asked += 1
      known = null
      underway = new Set()
      ended = nothingEnded()
      readingUntil = 0
      this.folder = null
      this.failed = false
      this.libraries = []
      this.chosen = 0
    },
  },
})
