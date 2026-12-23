import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { fetchConnect } from '../http'
import { postPatiently } from '../tagging'

vi.mock('../http', () => ({ fetchConnect: vi.fn(), ConnectApiError: class extends Error {} }))

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(fetchConnect).mockReset()
})

it('asks again until the library is done', async () => {
  vi.mocked(fetchConnect)
    .mockResolvedValueOnce({ pending: 'a b' })
    .mockResolvedValueOnce({ pending: 'a b' })
    .mockResolvedValueOnce({ token: 't' })
  expect(await postPatiently('/x', { library: 1 })).toEqual({ token: 't' })
  expect(vi.mocked(fetchConnect).mock.calls.map(([path]) => path)).toEqual([
    '/x',
    '/x?pending=a%20b',
    '/x?pending=a%20b',
  ])
})

it('stops asking once nobody waits any more', async () => {
  const asking = new AbortController()
  vi.mocked(fetchConnect).mockImplementation(async () => {
    asking.abort()
    return { pending: 'a' }
  })
  await expect(postPatiently('/x', {}, asking.signal)).rejects.toThrow()
  expect(fetchConnect).toHaveBeenCalledOnce()
})
