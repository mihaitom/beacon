import { defineStore } from 'pinia'
import { markRaw } from 'vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { isBackingOff } from '@/services/connect/pollGate'
import {
  discardBulk,
  getBulkRun,
  resumeBulk,
  searchBulk,
  setBulkHardlinks,
  settleBulk,
  splitBulk,
  stopBulk,
  undoBulk,
  unsettleBulk,
  writeBulk,
  type BulkAlbum,
  type BulkListen,
  type BulkMode,
  type BulkRun,
  type BulkTarget,
} from '@/services/connect/tagBulk'
import { useTaggingStore } from './tagging'

export const POLL_MS = 2_000

function counted(key: string, n: number): string {
  return i18n.global.t(`tagging.bulk.${key}`, { n: i18n.global.n(n) }, n)
}

const isWriting = (run: BulkRun | null): boolean =>
  run?.state === 'writing' || run?.state === 'undoing'

// Outside the state: no business of a component.
let watchers = 0
let timer: ReturnType<typeof setTimeout> | undefined
// Which question is the last: an earlier one answers for nobody.
let asked = 0
/** Albums being written or taken back, for the word on how it went. */
let underway = new Set<string>()
let undoing = false

/** What changed laid over what is known, new albums at the end. Without a
 * change the list stays the same one, so nothing is sorted anew. */
function merged(before: readonly BulkAlbum[], changed: BulkAlbum[]): BulkAlbum[] {
  if (!changed.length) return before as BulkAlbum[]
  const news = new Map(changed.map((album) => [album.id, album]))
  const albums = before.map((album) => news.get(album.id) ?? album)
  for (const { id } of before) news.delete(id)
  return [...albums, ...news.values()]
}

/**
 * The run of matching and tagging many albums. The library does the work
 * whether or not anybody watches. A search is followed while a page shows
 * it; writing is followed to its end, since every list has to be read again
 * after it.
 */
export const useTagBulkStore = defineStore('tagBulk', {
  state: () => ({
    run: null as BulkRun | null,
    loaded: false,
    /** False for a library from before there were runs. */
    supported: false,
    failed: false,
  }),

  getters: {
    writing: (state): boolean => isWriting(state.run as BulkRun | null),
  },

  actions: {
    /** A page shows the run from now on; unwatch() when it is left. */
    watch(): void {
      watchers += 1
      if (watchers === 1) void this.load()
    },

    unwatch(): void {
      watchers = Math.max(0, watchers - 1)
      if (!watchers && !this.writing) clearTimeout(timer)
    },

    async load(): Promise<void> {
      const mine = ++asked
      clearTimeout(timer)
      if (!isBackingOff()) {
        try {
          const run = await getBulkRun(this.run?.rev)
          if (mine !== asked) return
          this.supported = run !== undefined
          this.apply(run ?? null)
        } catch (error) {
          if (mine !== asked) return
          console.warn('[tagging] the run was not read:', error)
          this.failed = true
        }
      }
      this.arm()
    },

    /** Asks again for as long as something goes on that anybody follows. */
    arm(): void {
      clearTimeout(timer)
      const goesOn = this.failed || !this.loaded || this.run?.state === 'searching'
      if (this.writing || (watchers && goesOn)) timer = setTimeout(() => void this.load(), POLL_MS)
    },

    apply(run: BulkRun | null): void {
      const before = this.run?.albums ?? []
      const albums = run && !run.full ? merged(before, run.albums) : (run?.albums ?? [])
      // Thousands of albums, replaced as a whole and never changed.
      this.run = run && { ...run, full: true, albums: markRaw(albums) }
      this.loaded = true
      this.failed = false
      if (isWriting(run)) {
        undoing = run!.state === 'undoing'
        for (const { id, state } of albums) {
          if (state === 'queued' || state === 'writing') underway.add(id)
        }
      } else if (underway.size) {
        this.report(albums)
      }
    },

    /** Everything is through. Those stopped in time are not counted. */
    report(albums: readonly BulkAlbum[]): void {
      const ended = albums.filter(({ id }) => underway.has(id))
      underway = new Set()
      const good = ended.filter(({ state }) => state === 'undone' || state === 'written').length
      const bad = ended.filter(({ state }) => state === 'failed').length
      // Also when all failed: some files may have been written by then.
      if (good || bad) useTaggingStore().refresh({})
      const notWritten = bad ? counted('notWritten', bad) : ''
      if (good) {
        const level = bad ? 'information' : 'success'
        emitter.emit('toast', [
          level,
          counted(undoing ? 'undoneMany' : 'writtenMany', good),
          notWritten,
        ])
      } else if (bad) {
        emitter.emit('toast', ['error', notWritten, i18n.global.t('tagging.bulk.notWrittenHint')])
      }
    },

    /** Something was asked for, and the answer is how the run stands now. */
    async change(call: () => Promise<BulkRun | null>): Promise<void> {
      const mine = ++asked
      clearTimeout(timer)
      try {
        const run = await call()
        if (mine === asked) this.apply(run)
      } finally {
        if (mine === asked) this.arm()
      }
    },

    search(target: BulkTarget, listen: BulkListen = ''): Promise<void> {
      return this.change(() => searchBulk(target, listen))
    },
    stop(): Promise<void> {
      return this.change(stopBulk)
    },
    resume(): Promise<void> {
      return this.change(resumeBulk)
    },
    setHardlinks(on: boolean): Promise<void> {
      return this.change(() => setBulkHardlinks(on))
    },
    settle(albums: string[]): Promise<void> {
      return this.change(() => settleBulk(albums))
    },
    unsettle(albums: string[]): Promise<void> {
      return this.change(() => unsettleBulk(albums))
    },
    split(album: string): Promise<void> {
      return this.change(() => splitBulk(album))
    },
    discard(): Promise<void> {
      return this.change(async () => {
        await discardBulk()
        return null
      })
    },

    /** Few enough albums can be through by the time it is answered. */
    write(albums: string[], mode: BulkMode): Promise<void> {
      return this.change(async () => {
        const run = await writeBulk(albums, mode)
        if (!this.writing) undoing = false
        for (const id of albums) underway.add(id)
        return run
      })
    },
    undo(): Promise<void> {
      return this.change(async () => {
        const written = (this.run?.albums ?? []).filter(({ state }) => state === 'written')
        const run = await undoBulk()
        undoing = true
        for (const { id } of written) underway.add(id)
        return run
      })
    },

    /** The library goes on; nobody here is left to be told. */
    resetForLogout(): void {
      clearTimeout(timer)
      asked += 1
      underway = new Set()
      this.run = null
      this.loaded = false
      this.supported = false
      this.failed = false
    },
  },
})
