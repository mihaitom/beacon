// What the library is working on: when it is asked, what is worth showing,
// and which failures were seen.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { ConnectApiError } from '@/services/connect/http'
import { _resetPollGate, noteResponseStatus } from '@/services/connect/pollGate'
import {
  controlTask,
  getTasks,
  type FailedTask,
  type FinishedTask,
  type Task,
} from '@/services/connect/tasks'
import { emitter } from '@/emitter'
import { useTasksStore } from '../tasks'

vi.mock('@/services/connect/tasks', () => ({ getTasks: vi.fn(), controlTask: vi.fn() }))

const NOW = Date.parse('2026-12-27T14:00:00Z')

function task(over: Partial<Task> & { age?: number } = {}): Task {
  const { age = 60, ...rest } = over
  return {
    id: 'bulk',
    kind: 'bulk',
    phase: 'writing',
    name: '',
    done: 1,
    total: 9,
    unit: 'albums',
    state: 'running',
    waitingFor: '',
    can: ['stop'],
    since: new Date(NOW - age * 1000).toISOString(),
    ...rest,
  }
}

function failure(id: string): FailedTask {
  return {
    id,
    kind: 'change',
    phase: 'tags',
    name: '',
    failed: 3,
    total: 374,
    unit: 'files',
    error: '',
    at: new Date(NOW).toISOString(),
  }
}

function through(id: string): FinishedTask {
  const at = new Date(NOW).toISOString()
  return { id, kind: 'measure', phase: '', name: '', total: 374, unit: 'albums', at }
}

function answer(
  tasks: Task[] = [],
  failed: FailedTask[] = [],
  inTheWay = '',
  finished: FinishedTask[] = [],
): void {
  const waiting = inTheWay ? 1 : 0
  vi.mocked(getTasks).mockResolvedValue({ tasks, failed, finished, waiting, inTheWay, now: NOW })
}

async function started() {
  const store = useTasksStore()
  store.start()
  await vi.advanceTimersByTimeAsync(0)
  return store
}

const ids = (list: { id: string }[]) => list.map(({ id }) => id)
const asked = () => vi.mocked(getTasks).mock.calls.length
let hidden = false

function look(away: boolean): void {
  hidden = away
  document.dispatchEvent(new Event('visibilitychange'))
}

beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  hidden = false
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() =>
    hidden ? 'hidden' : 'visible',
  )
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  _resetPollGate()
  setActivePinia(createPinia())
  vi.mocked(getTasks).mockReset()
  vi.mocked(controlTask).mockReset().mockResolvedValue()
  answer()
})

afterEach(() => {
  useTasksStore().stop()
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('when it asks', () => {
  it('asks often while something runs and seldom otherwise', async () => {
    answer([task()])
    await started()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(asked()).toBe(6)
    answer()
    await vi.advanceTimersByTimeAsync(2_000)
    const then = asked()
    await vi.advanceTimersByTimeAsync(29_000)
    expect(asked()).toBe(then)
    await vi.advanceTimersByTimeAsync(1_000)
    expect(asked()).toBe(then + 1)
  })

  it('asks seldom about what stands still, and often once somebody looks', async () => {
    answer([task({ state: 'paused' }), task({ id: 'b', state: 'waiting', waitingFor: 'answer' })])
    const store = await started()
    await vi.advanceTimersByTimeAsync(29_000)
    expect(asked()).toBe(1)
    store.setOpen(true)
    await vi.advanceTimersByTimeAsync(4_000)
    expect(asked()).toBe(4)
  })

  it('asks often while a click waits, whatever for', async () => {
    vi.mocked(getTasks).mockResolvedValue({
      tasks: [],
      failed: [],
      finished: [],
      waiting: 1,
      inTheWay: '',
      now: NOW,
    })
    await started()
    await vi.advanceTimersByTimeAsync(4_000)
    expect(asked()).toBe(3)
  })

  it('asks at once when something was asked of the library, once for many calls', async () => {
    await started()
    for (let n = 0; n < 5; n++) emitter.emit('ownLibraryAsked')
    await vi.advanceTimersByTimeAsync(1_000)
    expect(asked()).toBe(2)
  })

  it('is not kept from asking by calls that keep coming', async () => {
    await started()
    for (let n = 0; n < 10; n++) {
      emitter.emit('ownLibraryAsked')
      await vi.advanceTimersByTimeAsync(400)
    }
    expect(asked()).toBeGreaterThan(3)
  })

  it('does not ask while the window is hidden, and at once when it is back', async () => {
    answer([task()])
    await started()
    look(true)
    await vi.advanceTimersByTimeAsync(120_000)
    expect(asked()).toBe(1)
    look(false)
    await vi.advanceTimersByTimeAsync(0)
    expect(asked()).toBe(2)
  })

  it('does not ask while connect is backed off from, and goes on after', async () => {
    answer([task()])
    await started()
    noteResponseStatus(429, new Headers(), null)
    await vi.advanceTimersByTimeAsync(20_000)
    expect(asked()).toBe(1)
    await vi.advanceTimersByTimeAsync(15_000)
    expect(asked()).toBeGreaterThan(1)
  })

  it('asks an older library once, until the next sign-in', async () => {
    vi.mocked(getTasks).mockRejectedValue(new ConnectApiError('no', null, 404))
    const store = await started()
    emitter.emit('ownLibraryAsked')
    look(false)
    await vi.advanceTimersByTimeAsync(120_000)
    expect(asked()).toBe(1)
    store.resetForLogout()
    await started()
    expect(asked()).toBe(2)
    // Signed out by the server: the layout goes, and comes back.
    store.stop()
    await started()
    expect(asked()).toBe(3)
  })

  it('stops with the layout, and takes no answer that comes after', async () => {
    let late!: (list: Awaited<ReturnType<typeof getTasks>>) => void
    vi.mocked(getTasks).mockReturnValue(new Promise((resolve) => (late = resolve)))
    const store = await started()
    store.resetForLogout()
    late({ tasks: [task()], failed: [], finished: [], waiting: 0, inTheWay: '', now: NOW })
    emitter.emit('ownLibraryAsked')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(store.tasks).toEqual([])
    expect(asked()).toBe(1)
  })

  it('bridges one missed answer, but shows nothing for good that it cannot ask for', async () => {
    answer([task()])
    const store = await started()
    vi.mocked(getTasks).mockRejectedValue(new Error('gone'))
    await vi.advanceTimersByTimeAsync(2_000)
    expect(store.count).toBe(1)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(store.count).toBe(0)
    answer([task()])
    await vi.advanceTimersByTimeAsync(30_000)
    expect(store.count).toBe(1)
  })
})

describe('what is shown', () => {
  it('is what has run for two seconds, a scan for ten', async () => {
    answer([
      task({ id: 'new', age: 1 }),
      task({ id: 'old', age: 2 }),
      task({ id: 'new scan', kind: 'scan', age: 9 }),
      task({ id: 'old scan', kind: 'scan', age: 10 }),
    ])
    expect(ids((await started()).shown)).toEqual(['old', 'old scan'])
  })

  it('is at once what waits or is paused', async () => {
    answer([
      task({ id: 'waits', age: 0, state: 'waiting', waitingFor: 'answer' }),
      task({ id: 'paused', age: 0, state: 'paused' }),
    ])
    expect(ids((await started()).shown)).toEqual(['waits', 'paused'])
  })

  it('is a scan at once when a click or a job waits for it', async () => {
    const scan = task({ id: 'scan', kind: 'scan', age: 0 })
    answer([scan], [], 'scan')
    const store = await started()
    expect(ids(store.shown)).toEqual(['scan'])
    answer([scan, task({ id: 'bulk', state: 'waiting', waitingFor: 'scan' })])
    await store.load()
    expect(ids(store.shown)).toEqual(['scan', 'bulk'])
  })

  it('is no new scan when what waits is held up by another job', async () => {
    answer([task({ id: 'scan', kind: 'scan', age: 0 }), task({ id: 'bulk' })], [], 'bulk')
    expect(ids((await started()).shown)).toEqual(['bulk'])
  })
})

describe('what failed or got through', () => {
  it('stays until it is ticked off, however long and often the list is open', async () => {
    answer([], [failure('a')], '', [through('b')])
    const store = await started()
    store.setOpen(true)
    store.setOpen(false)
    await vi.advanceTimersByTimeAsync(12 * 3600_000)
    expect(ids(store.shownFailures)).toEqual(['a'])
    expect(ids(store.shownFinished)).toEqual(['b'])
    store.tickOff(['a'])
    expect(store.empty).toBe(false)
    store.tickOff(['b'])
    expect(store.empty).toBe(true)
  })

  it('does not come back after a reload, unlike a new one', async () => {
    answer([], [failure('a')], '', [through('b')])
    const before = await started()
    before.tickOff(['a', 'b'])
    before.stop()
    setActivePinia(createPinia())
    answer([], [failure('c'), failure('a')], '', [through('b')])
    const store = await started()
    expect(ids(store.shownFailures)).toEqual(['c'])
    expect(store.shownFinished).toEqual([])
  })

  it('is remembered only while the library has it', async () => {
    answer([], [failure('a')])
    const store = await started()
    store.tickOff(['a'])
    answer()
    await store.load()
    expect(store.seen).toEqual([])
    expect(JSON.stringify(localStorage)).not.toContain('"a')
  })

  it('is news once, and not when it ended before anybody looked', async () => {
    answer([], [failure('a')], '', [through('b')])
    const store = await started()
    expect(store.news).toEqual([])
    answer([], [failure('c'), failure('a')], '', [through('d'), through('b')])
    await store.load()
    expect(ids(store.news)).toEqual(['c', 'd'])
    await store.load()
    expect(store.news).toEqual([])
  })

  it('counts on the badge only when it failed', async () => {
    answer([], [failure('a')], '', [through('b')])
    expect((await started()).count).toBe(1)
  })
})

describe('stopping', () => {
  it('asks how it stands right after, and only once for two clicks', async () => {
    answer([task()])
    const store = await started()
    answer()
    await Promise.all([store.act(task(), 'stop'), store.act(task(), 'stop')])
    expect(controlTask).toHaveBeenCalledOnce()
    expect(store.count).toBe(0)
  })

  it('can be tried again after it was refused', async () => {
    const store = await started()
    vi.mocked(controlTask).mockRejectedValueOnce(new Error('no'))
    await expect(store.act(task(), 'stop')).rejects.toThrow('no')
    await store.act(task(), 'stop')
    expect(controlTask).toHaveBeenCalledTimes(2)
  })
})
