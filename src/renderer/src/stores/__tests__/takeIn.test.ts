// Where music can be taken into Beacon's own library from: a linked server
// that hands this account its files, for its administrator only, and one
// server at a time.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { linkedServerOf, useTakeInStore } from '@/stores/takeIn'
import { getTakeInSources } from '@/services/connect/takeIn'
import type { LinkedServer } from '@/services/connect/linkedServers'

vi.mock('@/services/connect/takeIn', () => ({ getTakeInSources: vi.fn() }))

function admin(yes = true): void {
  useAuthStore().$patch({
    isAdmin: yes,
    serverUrl: 'http://127.0.0.1:7072',
    username: 'thomas',
    health: { session_server_software: 'beacon' } as never,
  })
}

function linked(...keys: string[]): void {
  useLinkedServersStore().servers = keys.map((key) => ({ key, name: key }) as LinkedServer)
}

describe('take-in sources', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useLinkedServersStore()
    vi.mocked(getTakeInSources).mockReset().mockResolvedValue({ friend: true, stingy: false })
  })

  it('knows the one linked server items are all on', () => {
    expect(linkedServerOf(['srv:friend:a', 'srv:friend:b'])).toBe('friend')
    // The library's own, two servers, an external source, nothing.
    expect(linkedServerOf(['a'])).toBe('')
    expect(linkedServerOf(['srv:friend:a', 'srv:other:b'])).toBe('')
    expect(linkedServerOf(['srv:friend:a', 'b'])).toBe('')
    expect(linkedServerOf(['ext:x'])).toBe('')
    expect(linkedServerOf([])).toBe('')
  })

  it('offers a server that hands out its files to the library administrator', async () => {
    admin()
    linked('friend', 'stingy')
    const store = useTakeInStore()
    await store.load()

    expect(store.serverFor(['srv:friend:al'])).toBe('friend')
    expect(store.serverFor(['srv:stingy:al'])).toBe('')
    expect(store.serverFor(['al'])).toBe('')

    admin(false)
    expect(store.serverFor(['srv:friend:al'])).toBe('')
  })

  it('asks once per account and set of servers, and again when they change', async () => {
    admin()
    linked('friend')
    const store = useTakeInStore()
    await store.load()
    await store.load()
    expect(getTakeInSources).toHaveBeenCalledTimes(1)

    linked('friend', 'stingy')
    await store.load()
    expect(getTakeInSources).toHaveBeenCalledTimes(2)

    // Without linked servers there is nothing to ask.
    linked()
    await store.load()
    expect(getTakeInSources).toHaveBeenCalledTimes(2)
    expect(store.serverFor(['srv:friend:al'])).toBe('')
  })

  it('asks nothing for anyone but the library administrator', async () => {
    admin(false)
    linked('friend')
    await useTakeInStore().load()
    expect(getTakeInSources).not.toHaveBeenCalled()
  })

  it('offers nothing when connect could not say, and does not keep asking', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(getTakeInSources).mockRejectedValue(new Error('down'))
    admin()
    linked('friend')
    const store = useTakeInStore()
    await store.load()
    await store.load()
    expect(store.serverFor(['srv:friend:al'])).toBe('')
    expect(getTakeInSources).toHaveBeenCalledTimes(1)
  })
})
