// Where music can be taken into Beacon's own library from: a linked server
// that hands this account its files, for its administrator only, and one
// server at a time.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { linkedServerOf, SOURCES_FRESH_MS, SOURCES_RETRY_MS, useTakeInStore } from '@/stores/takeIn'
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
  afterEach(() => {
    vi.restoreAllMocks()
  })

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

  it('waits for the answer about the servers linked now, not one asked before', async () => {
    admin()
    linked('friend')
    const answers: ((sources: Record<string, boolean>) => void)[] = []
    vi.mocked(getTakeInSources).mockImplementation(
      () => new Promise((resolve) => answers.push(resolve)),
    )
    const store = useTakeInStore()
    const first = store.load()
    linked('friend', 'other')
    void store.load()
    answers[0]?.({ friend: true })
    await first

    let answered = false
    const again = store.load().then(() => (answered = true))
    // Past pinia's own promise chain around the action.
    await new Promise((resolve) => setTimeout(resolve))
    expect(answered).toBe(false)
    answers[1]?.({ friend: true, other: true })
    await again
    expect(store.serverFor(['srv:other:al'])).toBe('other')
    expect(getTakeInSources).toHaveBeenCalledTimes(2)
  })

  it('asks nothing for anyone but the library administrator', async () => {
    admin(false)
    linked('friend')
    await useTakeInStore().load()
    expect(getTakeInSources).not.toHaveBeenCalled()
  })

  it('offers nothing when connect could not say, and asks again a minute on', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(getTakeInSources).mockRejectedValueOnce(new Error('down'))
    admin()
    linked('friend')
    const store = useTakeInStore()
    await store.load()
    await store.load()
    expect(store.serverFor(['srv:friend:al'])).toBe('')
    expect(getTakeInSources).toHaveBeenCalledTimes(1)

    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + SOURCES_RETRY_MS + 1)
    await store.load()
    expect(store.serverFor(['srv:friend:al'])).toBe('friend')
  })

  it('asks again once an answer is old: a server may allow downloads since', async () => {
    admin()
    linked('friend', 'stingy')
    const store = useTakeInStore()
    await store.load()
    expect(store.serverFor(['srv:stingy:al'])).toBe('')

    vi.mocked(getTakeInSources).mockResolvedValue({ friend: true, stingy: true })
    const start = Date.now()
    vi.spyOn(Date, 'now').mockReturnValue(start + SOURCES_FRESH_MS - 1000)
    await store.load()
    expect(getTakeInSources).toHaveBeenCalledTimes(1)
    vi.spyOn(Date, 'now').mockReturnValue(start + SOURCES_FRESH_MS + 1000)
    await store.load()
    expect(store.serverFor(['srv:stingy:al'])).toBe('stingy')
  })
})
