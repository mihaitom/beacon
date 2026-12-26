// Actions that wait: listed while they do, called off from there.
import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { ConnectApiError } from '@/services/connect/http'
import type { Turn, Waiting } from '@/services/connect/patiently'
import { isCalledOff, useTurnsStore } from '../turns'

const scan: Waiting = { for: 'scan', done: 0, total: 0, ahead: 0 }

/** A call that waits until it is answered. */
function call() {
  let turn!: Turn
  let answer!: { resolve: (value: string) => void; reject: (error: unknown) => void }
  const make = (given: Turn) => {
    turn = given
    return new Promise<string>((resolve, reject) => (answer = { resolve, reject }))
  }
  return { make, turn: () => turn, answer: () => answer }
}

beforeEach(() => setActivePinia(createPinia()))

it('lists an action only while it waits, with what it waits for now', async () => {
  const store = useTurnsStore()
  const one = call()
  const done = store.take('Album', one.make)
  expect(store.actions).toEqual([])
  one.turn().onWaiting({ ...scan, ahead: 1 })
  one.turn().onWaiting(scan)
  expect(store.actions).toMatchObject([{ name: 'Album', waiting: scan }])
  one.turn().onWaiting(null)
  expect(store.actions).toEqual([])
  one.answer().resolve('c')
  expect(await done).toBe('c')
})

it('calls off the one asked for, and no other', async () => {
  const store = useTurnsStore()
  const [a, b] = [call(), call()]
  const first = store.take('A', a.make).catch((error: unknown) => error)
  void store.take('B', b.make)
  for (const one of [a, b]) one.turn().onWaiting(scan)
  store.stop(store.actions[0]!.key)
  expect([a.turn().signal.aborted, b.turn().signal.aborted]).toEqual([true, false])
  a.answer().reject(new ConnectApiError('x', { detail: 'cancelled' }))
  expect(isCalledOff(await first)).toBe(true)
  expect(store.actions.map(({ name }) => name)).toEqual(['B'])
})

it('answers what it did when it was too late to call it off', async () => {
  const store = useTurnsStore()
  const one = call()
  const done = store.take('A', one.make)
  one.turn().onWaiting(scan)
  store.stop(store.actions[0]!.key)
  one.answer().resolve('c')
  expect(await done).toBe('c')
})

it('is called off with the signal of whoever asked', async () => {
  const stop = new AbortController()
  const one = call()
  void useTurnsStore().take('A', one.make, { signal: stop.signal })
  stop.abort()
  expect(one.turn().signal.aborted).toBe(true)
})

it('does not call it called off when no answer came to that', async () => {
  const store = useTurnsStore()
  const one = call()
  const failed = store.take('A', one.make).catch((error: unknown) => error)
  one.turn().onWaiting(scan)
  store.stop(store.actions[0]!.key)
  const lost = new ConnectApiError('x', '<html>', 504)
  one.answer().reject(lost)
  expect(await failed).toBe(lost)
})

it('holds a logout until what waits is called off, but not for long', async () => {
  vi.useFakeTimers()
  const store = useTurnsStore()
  const [a, b] = [call(), call()]
  for (const one of [a, b]) store.take('A', one.make).catch(() => {})
  const out = vi.fn()
  void store.resetForLogout().then(out)
  a.answer().reject(new ConnectApiError('x', { detail: 'cancelled' }))
  await vi.advanceTimersByTimeAsync(1000)
  expect(b.turn().signal.aborted).toBe(true)
  expect(out).not.toHaveBeenCalled()
  await vi.advanceTimersByTimeAsync(1500)
  expect(out).toHaveBeenCalled()
  vi.useRealTimers()
})

it('forgets all at a logout, and lists none that still speaks up', async () => {
  const store = useTurnsStore()
  const one = call()
  const done = vi.fn()
  store.take('A', one.make).catch(done)
  one.turn().onWaiting(scan)
  void store.resetForLogout()
  one.turn().onWaiting(scan)
  expect(store.actions).toEqual([])
  one.answer().reject(new Error('signed out'))
  await flushPromises()
  expect(isCalledOff(done.mock.calls[0]![0])).toBe(true)
})
