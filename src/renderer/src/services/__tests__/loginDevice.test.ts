import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { postJellyfinLogin, postJellyfinQuickConnectInitiate } from '@/services/connect/jellyfin'
import { fetchConnect } from '@/services/connect/http'

vi.mock('@/services/connect/http', () => ({ fetchConnect: vi.fn() }))

beforeEach(() => localStorage.clear())
afterEach(() => vi.restoreAllMocks())

/** As after a reload. */
async function freshLoginDevice() {
  vi.resetModules()
  return (await import('../loginDevice')).loginDevice
}

it('is the same after a reload and another in the next browser', async () => {
  const first = (await freshLoginDevice())()
  expect((await freshLoginDevice())()).toBe(first)
  localStorage.clear()
  expect((await freshLoginDevice())()).not.toBe(first)
})

it('stays the same for a page that cannot store it', async () => {
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
    throw new Error('blocked')
  })
  const loginDevice = await freshLoginDevice()
  expect(loginDevice()).toBe(loginDevice())
})

it('goes along with both ways to sign in to Jellyfin', async () => {
  await postJellyfinLogin({ url: 'http://jf', username: 'a', password: 'b' })
  await postJellyfinQuickConnectInitiate({ url: 'http://jf' })
  const devices = vi
    .mocked(fetchConnect)
    .mock.calls.map(([, options]) => (options!.body as { device: string }).device)
  expect(devices[0]).toMatch(/^[0-9a-f]{32}$/)
  expect(devices[1]).toBe(devices[0])
})
