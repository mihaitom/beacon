// What Beacon's own library is working on, from its one answer for all jobs
// (library/internal/api, docs/plans/task-list.md).
import { stopSort } from './artistSort'
import { fetchConnect } from './http'
import { stopImport } from './importing'
import { controlMeasuring, stopDuplicateSearch } from './ownLibrary'
import { stopSoundCheck } from './soundCheck'
import { stopBulk } from './tagBulk'

export type TaskKind =
  | 'scan'
  | 'measure'
  | 'sound'
  | 'import'
  | 'download'
  | 'duplicates'
  | 'bulk'
  | 'sorting'
  | 'change'

export type TaskUnit = 'songs' | 'albums' | 'files'

export type TaskAction = 'stop' | 'pause' | 'resume'

export interface Task {
  id: string
  /** A newer library may name one this app does not know. */
  kind: TaskKind
  /** '' where the kind has none. */
  phase: string
  /** What it is about, an artist or an album. '' where there is nothing to say. */
  name: string
  done: number
  /** 0 while it is not known. */
  total: number
  unit: TaskUnit
  state: 'running' | 'waiting' | 'paused'
  /** A newer library may name something this app has no word for. */
  waitingFor: '' | 'scan' | 'measure' | 'duplicates' | 'change' | 'answer' | 'folder' | 'download'
  can: TaskAction[]
  since: string
}

export interface FailedTask {
  id: string
  kind: TaskKind
  phase: string
  name: string
  /** Both 0 when the job as a whole ended with an error. */
  failed: number
  total: number
  unit: TaskUnit
  /** A refusal's key or a reason as it came. '' when only some did not work. */
  error: string
  at: string
}

/** A job that got through with nothing left out. */
export interface FinishedTask {
  id: string
  kind: TaskKind
  phase: string
  name: string
  total: number
  unit: TaskUnit
  at: string
}

export interface TaskList {
  tasks: Task[]
  failed: FailedTask[]
  finished: FinishedTask[]
  /** Clicks in line for their turn. */
  waiting: number
  /** The id of the job they wait for, '' where it is none of these. */
  inTheWay: string
}

/** The list, and what time it was where it was made: a wrong clock on this
 * side then says nothing wrong about how long a job has run. */
export async function getTasks(): Promise<TaskList & { now: number }> {
  let now = NaN
  const list = await fetchConnect<TaskList>('/own-library/tasks', {
    onHeaders: (headers) => (now = Date.parse(headers.get('Date') ?? '')),
  })
  // An older library does not tell of those that got through.
  return { ...list, finished: list.finished ?? [], now: Number.isNaN(now) ? Date.now() : now }
}

/** Each job has its own call: they differ in what stopping means. */
const CALLS: Partial<Record<TaskKind, Partial<Record<TaskAction, () => Promise<unknown>>>>> = {
  measure: {
    stop: () => controlMeasuring('stop'),
    pause: () => controlMeasuring('pause'),
    resume: () => controlMeasuring('resume'),
  },
  duplicates: { stop: () => stopDuplicateSearch() },
  sound: { stop: () => stopSoundCheck() },
  bulk: { stop: () => stopBulk() },
  sorting: { stop: () => stopSort() },
  import: { stop: () => stopImport() },
}

/** What can be done with a job: what the library allows and this app can ask. */
export function taskActions(task: Task): TaskAction[] {
  return task.can.filter((action) => CALLS[task.kind]?.[action])
}

export async function controlTask(task: Task, action: TaskAction): Promise<void> {
  await CALLS[task.kind]?.[action]?.()
}
