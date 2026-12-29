import { defineStore } from 'pinia'
import { markRaw } from 'vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  chooseSort,
  discardSort,
  getSortRun,
  resumeSort,
  setSortOptions,
  startSort,
  stopSort,
  undoSort,
  writeSort,
  type SortOptions,
  type SortRun,
  type SortSong,
} from '@/services/connect/artistSort'
import { isBackingOff } from '@/services/connect/pollGate'
import { isMoving } from '@/services/library/artistSorting'
import { useTaggingStore } from './tagging'

export const POLL_MS = 2_000

const isWriting = (run: SortRun | null): boolean =>
  run?.state === 'writing' || run?.state === 'undoing'

// Outside the state: no business of a component.
let watchers = 0
let timer: ReturnType<typeof setTimeout> | undefined
// Which question is the last: an earlier one answers for nobody.
let asked = 0
/** Songs being written or taken back, for the word on how it went. */
let underway = new Set<string>()

function merged(before: readonly SortSong[], changed: SortSong[]): SortSong[] {
  if (!changed.length) return before as SortSong[]
  const news = new Map(changed.map((song) => [song.id, song]))
  return before.map((song) => news.get(song.id) ?? song)
}

function counted(key: string, n: number): string {
  return i18n.global.t(`tools.sort.${key}`, { n: i18n.global.n(n) }, n)
}

/** The sorting of artists' songs. The library does it whether or not
 * anybody watches; writing is followed to its end, since every list has to be
 * read again after it. */
export const useArtistSortStore = defineStore('artistSort', {
  state: () => ({
    run: null as SortRun | null,
    loaded: false,
    /** False for a library from before there was sorting. */
    supported: false,
    failed: false,
  }),

  getters: {
    writing: (state): boolean => isWriting(state.run as SortRun | null),
  },

  actions: {
    /** A page shows it from now on; unwatch() when it is left. */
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
          const run = await getSortRun(this.run?.rev)
          if (mine !== asked) return
          this.supported = run !== undefined
          this.apply(run ?? null)
        } catch (error) {
          if (mine !== asked) return
          console.warn('[sorting] the run was not read:', error)
          this.failed = true
        }
      }
      this.arm()
    },

    arm(): void {
      clearTimeout(timer)
      const goesOn = this.failed || !this.loaded || this.run?.state === 'looking'
      if (this.writing || (watchers && goesOn)) timer = setTimeout(() => void this.load(), POLL_MS)
    },

    apply(run: SortRun | null): void {
      const songs = run && !run.full ? merged(this.run?.songs ?? [], run.songs) : (run?.songs ?? [])
      // Thousands of songs, replaced as a whole and never changed.
      this.run = run && { ...run, full: true, songs: markRaw(songs) }
      this.loaded = true
      this.failed = false
      if (isWriting(run)) {
        for (const { id, state } of songs) if (state === 'queued') underway.add(id)
      } else if (underway.size) {
        this.report(songs)
      }
    },

    /** Everything is through. Those stopped in time are not counted. */
    report(songs: readonly SortSong[]): void {
      const ended = songs.filter(({ id }) => underway.has(id))
      underway = new Set()
      const count = (what: SortSong['state']): number =>
        ended.filter(({ state, error }) => state === what && !error).length
      const [written, undone] = [count('written'), count('undone')]
      // One that could not be taken back is still written, with an error.
      const failed = ended.filter(({ state, error }) => state === 'failed' || error).length
      if (!written && !undone && !failed) return
      // Also when all failed: some files may have been written by then.
      useTaggingStore().refresh({})
      const words = [
        ...(undone ? [counted('undone', undone)] : written ? [counted('written', written)] : []),
        ...(failed ? [counted('notWritten', failed)] : []),
      ]
      emitter.emit('toast', [
        failed ? (written || undone ? 'information' : 'error') : 'success',
        words[0]!,
        words[1] ?? '',
      ])
    },

    async change(call: () => Promise<SortRun | null>): Promise<void> {
      const mine = ++asked
      clearTimeout(timer)
      try {
        const run = await call()
        if (mine === asked) this.apply(run)
      } finally {
        if (mine === asked) this.arm()
      }
    },

    start(artists: string[], options: SortOptions): Promise<void> {
      return this.change(() => startSort(artists, options))
    },
    setOptions(options: SortOptions): Promise<void> {
      return this.change(() => setSortOptions(options, this.run?.rev))
    },
    choose(songs: string[], choice: SortSong['choice']): Promise<void> {
      return this.change(() => chooseSort(songs, choice, this.run?.rev))
    },
    stop(): Promise<void> {
      return this.change(() => stopSort(this.run?.rev))
    },
    resume(): Promise<void> {
      return this.change(() => resumeSort(this.run?.rev))
    },
    write(hardlinks = false): Promise<void> {
      return this.follow(isMoving, () => writeSort(hardlinks, this.run?.rev))
    },
    undo(): Promise<void> {
      return this.follow(
        ({ state, changeId }) => state === 'written' && !!changeId,
        () => undoSort(this.run?.rev),
      )
    },
    /** Few enough songs can be through by the time it is answered. */
    follow(which: (song: SortSong) => boolean, call: () => Promise<SortRun | null>): Promise<void> {
      const songs = (this.run?.songs ?? []).filter(which)
      return this.change(async () => {
        const run = await call()
        for (const { id } of songs) underway.add(id)
        return run
      })
    },
    discard(): Promise<void> {
      return this.change(async () => {
        await discardSort()
        return null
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
