import { defineStore } from 'pinia'
import { emitter } from '@/emitter'
import { accountScopedKey } from '@/services/accountKey'
import { ConnectApiError } from '@/services/connect/http'
import { pollingAllowed } from '@/services/connect/pollGate'
import {
  controlTask,
  getTasks,
  type FailedTask,
  type FinishedTask,
  type Task,
  type TaskAction,
} from '@/services/connect/tasks'

const BUSY_MS = 2_000
const IDLE_MS = 30_000
/** After something was asked of the library: time for it to have begun. */
const NUDGE_MS = 500

const SHOW_AFTER_MS = 2_000
/** One runs after every new file, and would have the icon come and go. */
const SHOW_SCAN_AFTER_MS = 10_000

/** Answers missed in a row before what was last known is no longer shown. */
const MISSES = 3

const SEEN_KEY = 'beacon.tasks.seen'

let timer: ReturnType<typeof setTimeout> | undefined
/** When the timer goes off. */
let due = Infinity
let asked = 0
/** The ends already heard of; null before the first answer, whose ends are
 * from before anybody looked. */
let heard: Set<string> | null = null

function loadSeen(): string[] {
  try {
    const seen: unknown = JSON.parse(localStorage.getItem(accountScopedKey(SEEN_KEY)) ?? '[]')
    return Array.isArray(seen) ? seen.filter((id) => typeof id === 'string') : []
  } catch {
    return []
  }
}

function saveSeen(ids: string[]): void {
  try {
    localStorage.setItem(accountScopedKey(SEEN_KEY), JSON.stringify(ids))
  } catch (error) {
    // Ticked off for as long as this window is open, then.
    console.warn('[tasks] what was seen was not kept:', error)
  }
}

function onAsked(): void {
  useTasksStore().nudge()
}

function onVisible(): void {
  if (document.visibilityState === 'visible') useTasksStore().nudge(0)
}

/** What Beacon's own library is working on, for the icon in the top bar
 * (docs/plans/task-list.md). The tools' own stores go on asking for
 * themselves: their pages need every album, not a sum. */
export const useTasksStore = defineStore('tasks', {
  state: () => ({
    tasks: [] as Task[],
    failures: [] as FailedTask[],
    finished: [] as FinishedTask[],
    /** Those of the two above that are new with the last answer. */
    news: [] as (FailedTask | FinishedTask)[],
    waiting: 0,
    /** The id of the job the waiting clicks are held up by, if it is one. */
    inTheWay: '',
    /** The time of the last answer, by the library's clock. */
    now: 0,
    /** Ends somebody ticked off, or went to see. */
    seen: [] as string[],
    open: false,
    /** Jobs a stop or pause is on its way for. */
    acting: [] as string[],
    misses: 0,
    watching: false,
    /** An older library without the list. Not asked again until the layout is
     * there anew, as after the next sign-in. */
    missing: false,
  }),

  getters: {
    shown(): Task[] {
      const scanAwaited = this.tasks.some((task) => task.waitingFor === 'scan')
      return this.tasks.filter((task) => {
        if (task.state !== 'running') return true
        if (task.kind === 'scan' && (scanAwaited || task.id === this.inTheWay)) return true
        const after = task.kind === 'scan' ? SHOW_SCAN_AFTER_MS : SHOW_AFTER_MS
        return this.now - Date.parse(task.since) >= after
      })
    },
    shownFailures(): FailedTask[] {
      return this.failures.filter(({ id }) => !this.seen.includes(id))
    },
    /** What ran overnight is still there in the morning. */
    shownFinished(): FinishedTask[] {
      return this.finished.filter(({ id }) => !this.seen.includes(id))
    },
    /** Whether the next answer will soon be another one: a measuring can be
     * paused, or a search wait for an answer, for days. */
    moves(): boolean {
      return (
        this.waiting > 0 ||
        this.tasks.some(({ state }) => state === 'running') ||
        (this.open && this.tasks.length > 0)
      )
    },
    /** The badge's: what got through needs nothing of anybody. */
    count(): number {
      return this.shown.length + this.shownFailures.length
    },
    empty(): boolean {
      return !this.count && !this.shownFinished.length
    },
  },

  actions: {
    start(): void {
      if (this.watching) return
      this.watching = true
      this.missing = false
      heard = null
      this.seen = loadSeen()
      emitter.on('ownLibraryAsked', onAsked)
      document.addEventListener('visibilitychange', onVisible)
      void this.load()
    },

    stop(): void {
      this.watching = false
      emitter.off('ownLibraryAsked', onAsked)
      document.removeEventListener('visibilitychange', onVisible)
      this.disarm()
      asked += 1
    },

    disarm(): void {
      clearTimeout(timer)
      due = Infinity
    },

    /** Asks in `ms`, unless it is about to anyway. */
    arm(ms: number): void {
      if (!this.watching || this.missing || Date.now() + ms >= due) return
      clearTimeout(timer)
      due = Date.now() + ms
      timer = setTimeout(() => void this.load(), ms)
    },

    nudge(ms = NUDGE_MS): void {
      this.arm(ms)
    },

    async load(): Promise<void> {
      this.disarm()
      if (!this.watching || this.missing) return
      const mine = ++asked
      if (pollingAllowed()) {
        try {
          const list = await getTasks()
          if (mine !== asked) return
          this.tasks = list.tasks
          this.failures = list.failed
          this.finished = list.finished
          this.waiting = list.waiting
          this.inTheWay = list.inTheWay
          this.now = list.now
          this.misses = 0
          this.forgetSeen()
          this.hear()
        } catch (error) {
          if (mine !== asked) return
          if (error instanceof ConnectApiError && error.status === 404) {
            this.missing = true
            this.clear()
            return
          }
          console.warn('[tasks] what the library is working on was not read:', error)
          this.misses += 1
          if (this.misses >= MISSES) this.clear()
        }
      }
      this.arm(this.moves ? BUSY_MS : IDLE_MS)
    },

    clear(): void {
      this.tasks = []
      this.failures = []
      this.finished = []
      this.waiting = 0
      this.inTheWay = ''
    },

    setOpen(open: boolean): void {
      this.open = open
      if (open) this.nudge(0)
    },

    hear(): void {
      const ends = [...this.failures, ...this.finished]
      const before = heard
      this.news = before ? ends.filter(({ id }) => !before.has(id)) : []
      heard = new Set(ends.map(({ id }) => id))
    },

    /** Somebody has seen to these ends. */
    tickOff(ids: string[]): void {
      const fresh = ids.filter((id) => !this.seen.includes(id))
      if (!fresh.length) return
      this.seen.push(...fresh)
      saveSeen(this.seen)
    },

    /** The library lets go of old ones, and a restart of all: so does this. */
    forgetSeen(): void {
      const kept = this.seen.filter((seen) =>
        [...this.failures, ...this.finished].some(({ id }) => id === seen),
      )
      if (kept.length === this.seen.length) return
      this.seen = kept
      saveSeen(kept)
    },

    async act(task: Task, action: TaskAction): Promise<void> {
      if (this.acting.includes(task.id)) return
      this.acting.push(task.id)
      try {
        await controlTask(task, action)
        await this.load()
      } finally {
        this.acting = this.acting.filter((id) => id !== task.id)
      }
    },

    resetForLogout(): void {
      this.stop()
      this.$reset()
    },
  },
})
