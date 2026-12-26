// Calls that outlast a proxy: asked again until they answer, over broken
// connections too, and stopped when nobody wants them any more.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { ConnectApiError } from '../http'
import { isLostAnswer, isOutcomeUnknown, postPatiently } from '../patiently'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
const gateway = () => new Response('<html>504 Gateway Time-out</html>', { status: 504 })
const pending = () => json({ pending: 'x' })

let posts: (() => Promise<Response> | Response)[]
let asked: string[]
let ages: number[]
let cancelled: string[]

beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
  posts = []
  asked = []
  ages = []
  cancelled = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, { method }: RequestInit) => {
      if (method === 'DELETE') {
        cancelled.push(url.split('/calls/')[1]!)
        return json({})
      }
      const query = new URLSearchParams(url.split('?')[1])
      asked.push(query.get('call')!)
      ages.push(Number(query.get('age')))
      return (posts.length > 1 ? posts.shift()! : posts[0]!)()
    }),
  )
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it('asks for the same call again until the library is done', async () => {
  posts = [pending, pending, () => json({ token: 't' })]
  expect(await postPatiently('/x', { library: 1 })).toEqual({ token: 't' })
  expect(asked).toHaveLength(3)
  expect(new Set(asked).size).toBe(1)
  expect(cancelled).toEqual([])
})

it('gets the answer although the connection broke, from the first request on', async () => {
  const offline = () => Promise.reject(new TypeError('Failed to fetch'))
  posts = [offline, gateway, pending, offline, () => json({ id: 'c' })]
  const answer = postPatiently('/x', {})
  await vi.runAllTimersAsync()
  expect(await answer).toEqual({ id: 'c' })
  expect(new Set(asked).size).toBe(1)
})

it('gives up in the end, and says that the answer was lost', async () => {
  posts = [gateway]
  const failed = postPatiently('/x', {}).catch((error: unknown) => error)
  await vi.runAllTimersAsync()
  expect(isLostAnswer(await failed)).toBe(true)
})

it('has the library stop when it gives up itself', async () => {
  const waiting = { for: 'scan', done: 0, total: 0, ahead: 0 }
  posts = [() => json({ pending: 'x', waiting }), gateway]
  const failed = postPatiently('/x', {}).catch((error: unknown) => error)
  await vi.runAllTimersAsync()
  expect(isLostAnswer(await failed)).toBe(true)
  expect(cancelled).toEqual([asked[0]])
})

it('takes a refusal for the answer', async () => {
  posts = [() => json({ detail: 'changed' }, 409)]
  const error = await postPatiently('/x', {}).catch((e: unknown) => e)
  expect(error).toBeInstanceOf(ConnectApiError)
  expect(isLostAnswer(error)).toBe(false)
  expect(asked).toHaveLength(1)
})

it('passes on what it waits for, and that it does not any more', async () => {
  const waiting = { for: 'scan', done: 0, total: 0, ahead: 1 } as const
  posts = [() => json({ pending: 'x', waiting }), pending, () => json({ id: 'c' })]
  const told: unknown[] = []
  await postPatiently('/x', {}, { onWaiting: (what) => told.push(what) })
  expect(told).toEqual([waiting, null])
})

it('has the library stop, and still waits for what came of it', async () => {
  const stop = new AbortController()
  posts = [
    () => {
      stop.abort()
      return pending()
    },
    () => json({ detail: 'cancelled' }, 409),
  ]
  await expect(postPatiently('/x', {}, { signal: stop.signal })).rejects.toThrow('cancelled')
  expect(new Set(cancelled)).toEqual(new Set(asked))
})

it('says how long ago it asked first when it asks again', async () => {
  const offline = () => Promise.reject(new TypeError('Failed to fetch'))
  posts = [offline, offline, () => json({ id: 'c' })]
  const answer = postPatiently('/x', {})
  await vi.runAllTimersAsync()
  await answer
  expect(ages[0]).toBe(0)
  expect(ages[1]).toBeGreaterThan(0)
  expect(ages[2]).toBeGreaterThan(ages[1]!)
})

it('does not know what became of a call the library forgot', async () => {
  posts = [pending, () => json({ detail: 'call_lost' }, 409)]
  const error = await postPatiently('/x', {}).catch((e: unknown) => e)
  expect(isOutcomeUnknown(error)).toBe(true)
  expect(asked).toHaveLength(2)
})
