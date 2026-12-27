import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import { controlTask, getTasks, taskActions, type Task, type TaskKind } from '../tasks'

const fetchMock = vi.fn()
const LIST = { tasks: [], failed: [], waiting: 0, inTheWay: '' }

const task = (kind: string, can: Task['can'] = ['stop']) =>
  ({ id: kind, kind: kind as TaskKind, can }) as Task

function answer(headers: Record<string, string> = {}, body: object = LIST): void {
  fetchMock.mockImplementation(async () => new Response(JSON.stringify(body), { headers }))
}

beforeEach(() => {
  setActivePinia(createPinia())
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
  answer()
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

it('takes the time from the answer, and its own where that says none', async () => {
  vi.useFakeTimers({ now: Date.parse('2026-12-27T20:00:00Z') })
  answer({ Date: 'Sun, 27 Dec 2026 14:00:00 GMT' })
  expect((await getTasks()).now).toBe(Date.parse('2026-12-27T14:00:00Z'))
  answer()
  expect((await getTasks()).now).toBe(Date.now())
  answer({ Date: 'soon' })
  expect((await getTasks()).now).toBe(Date.now())
})

it.each([
  ['measure', 'stop', '/own-library/measure/stop'],
  ['measure', 'pause', '/own-library/measure/pause'],
  ['measure', 'resume', '/own-library/measure/resume'],
  ['duplicates', 'stop', '/own-library/duplicates/search/stop'],
  ['sound', 'stop', '/own-library/sound-check/stop'],
  ['bulk', 'stop', '/own-library/tagging/bulk/stop'],
  ['sorting', 'stop', '/own-library/sorting/stop'],
  ['import', 'stop', '/own-library/import/stop'],
] as const)('has the call of its own for %s: %s', async (kind, action, path) => {
  await controlTask(task(kind), action)
  expect(fetchMock).toHaveBeenCalledOnce()
  expect(fetchMock.mock.calls[0]![0]).toMatch(new RegExp(`${path}$`))
  expect(fetchMock.mock.calls[0]![1].method).toBe('POST')
})

it('offers only what the library allows and this app knows how to ask', () => {
  expect(taskActions(task('measure', ['pause', 'stop']))).toEqual(['pause', 'stop'])
  expect(taskActions(task('measure', []))).toEqual([])
  expect(taskActions(task('scan'))).toEqual([])
  expect(taskActions(task('something new'))).toEqual([])
})

it('hears of what may begin a job, and not of reading', async () => {
  const heard = vi.fn()
  emitter.on('ownLibraryAsked', heard)
  await getTasks()
  expect(heard).not.toHaveBeenCalled()
  // Before the answer too: some calls answer only once the work is done.
  const done = controlTask(task('bulk'), 'stop')
  expect(heard).toHaveBeenCalledOnce()
  await done
  expect(heard).toHaveBeenCalledTimes(2)
  emitter.off('ownLibraryAsked', heard)
})
