// Where music can be downloaded into Beacon's own library from: a linked
// server that hands this account its files, for its administrator only, and
// one server at a time. And a download, said when it starts and when it is
// through, the library read again after.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'
import {
  DOWNLOAD_POLL_MS,
  linkedServerOf,
  SOURCES_FRESH_MS,
  SOURCES_RETRY_MS,
  useTakeInStore,
} from '@/stores/takeIn'
import { getDownloadSources } from '@/services/connect/downloads'
import { getTakeInDownload, startTakeIn, type TakeInDownload } from '@/services/connect/takeIn'
import { listMeasureLibraries } from '@/services/connect/ownLibrary'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import type { LinkedServer } from '@/services/connect/linkedServers'

vi.mock('@/services/connect/takeIn', () => ({
  startTakeIn: vi.fn(),
  getTakeInDownload: vi.fn(),
}))
vi.mock('@/services/connect/downloads', () => ({ getDownloadSources: vi.fn() }))
vi.mock('@/services/connect/ownLibrary', () => ({
  listMeasureLibraries: vi.fn(),
  ownLibraryErrorKey: (error: unknown) => (error as { key?: string }).key ?? null,
}))

const library = {
  scanning: false,
  reloadAfterScan: vi.fn(),
  resumeScanIfRunning: vi.fn(),
}
vi.mock('@/stores/library', () => ({ useLibraryStore: () => library }))

function admin(yes = true): void {
  useAuthStore().$patch({
    authenticated: true,
    isAdmin: yes,
    serverUrl: 'http://127.0.0.1:7072',
    username: 'thomas',
    health: { session_server_software: 'beacon', session_library_beside: true } as never,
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
    vi.mocked(getDownloadSources).mockReset().mockResolvedValue({ friend: true, stingy: false })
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
    expect(getDownloadSources).toHaveBeenCalledTimes(1)

    linked('friend', 'stingy')
    await store.load()
    expect(getDownloadSources).toHaveBeenCalledTimes(2)

    // Without linked servers the main one is still asked.
    vi.mocked(getDownloadSources).mockResolvedValue({ '': true })
    linked()
    await store.load()
    expect(getDownloadSources).toHaveBeenCalledTimes(3)
    expect(store.serverFor(['srv:friend:al'])).toBe('')
  })

  it('waits for the answer about the servers linked now, not one asked before', async () => {
    admin()
    linked('friend')
    const answers: ((sources: Record<string, boolean>) => void)[] = []
    vi.mocked(getDownloadSources).mockImplementation(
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
    expect(getDownloadSources).toHaveBeenCalledTimes(2)
  })

  it('asks nothing before signing in', async () => {
    linked('friend')
    await useTakeInStore().load()
    expect(getDownloadSources).not.toHaveBeenCalled()
  })

  it('offers nothing when connect could not say, and asks again a minute on', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(getDownloadSources).mockRejectedValueOnce(new Error('down'))
    admin()
    linked('friend')
    const store = useTakeInStore()
    await store.load()
    await store.load()
    expect(store.serverFor(['srv:friend:al'])).toBe('')
    expect(getDownloadSources).toHaveBeenCalledTimes(1)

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

    vi.mocked(getDownloadSources).mockResolvedValue({ friend: true, stingy: true })
    const start = Date.now()
    vi.spyOn(Date, 'now').mockReturnValue(start + SOURCES_FRESH_MS - 1000)
    await store.load()
    expect(getDownloadSources).toHaveBeenCalledTimes(1)
    vi.spyOn(Date, 'now').mockReturnValue(start + SOURCES_FRESH_MS + 1000)
    await store.load()
    expect(store.serverFor(['srv:stingy:al'])).toBe('stingy')
  })
})

describe('a download', () => {
  const album = { server: 'friend', albums: ['srv:friend:al'], name: 'First' }
  let toasts: unknown[][]
  const onToast = (toast: unknown) => toasts.push(toast as unknown[])

  function progress(change: Partial<TakeInDownload> = {}): TakeInDownload {
    return {
      id: 'd1',
      state: 'running',
      serverName: "Ann's",
      songs: 3,
      done: 0,
      there: 0,
      failed: [],
      ...change,
    }
  }

  function writable(...names: string[]): void {
    vi.mocked(listMeasureLibraries).mockResolvedValue(
      names.map((name, i) => ({ id: i + 1, name, writable: true })) as never,
    )
  }

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.useFakeTimers()
    toasts = []
    emitter.on('toast', onToast)
    writable('Music')
    vi.mocked(startTakeIn)
      .mockReset()
      .mockResolvedValue({ download: 'd1', songs: 4, there: 1, coming: 0, fetched: 3, bytes: 9 })
    vi.mocked(getTakeInDownload).mockReset()
    library.scanning = false
    library.reloadAfterScan.mockReset()
    library.resumeScanIfRunning.mockReset().mockResolvedValue(undefined)
  })

  afterEach(() => {
    emitter.off('toast', onToast)
    useTakeInStore().resetForLogout()
    vi.useRealTimers()
  })

  it('starts into the only library, says so, and follows it to its scan', async () => {
    vi.mocked(getTakeInDownload)
      .mockResolvedValueOnce(progress())
      .mockResolvedValueOnce(progress({ state: 'finished', done: 2, there: 1 }))
    const store = useTakeInStore()
    await store.download(album)

    expect(startTakeIn).toHaveBeenCalledWith({ server: 'friend', albums: ['srv:friend:al'] }, 1)
    expect(toasts[0]).toEqual(['success', 'Adding 3 songs to the library', 'First'])
    expect(store.downloadingAny(['srv:friend:al'])).toBe(true)
    expect(store.downloadingAny(['srv:friend:other'])).toBe(false)

    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS)
    expect(library.reloadAfterScan).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS)
    expect(toasts[1]).toEqual(['success', 'Added to the library: First', '2 new · 1 already there'])
    expect(library.resumeScanIfRunning).toHaveBeenCalled()
    expect(library.reloadAfterScan).toHaveBeenCalled()
    expect(store.downloadingAny(['srv:friend:al'])).toBe(false)

    // Through: not asked again.
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS * 3)
    expect(getTakeInDownload).toHaveBeenCalledTimes(2)
  })

  it('says why songs failed, and reads nothing again when none came', async () => {
    vi.mocked(getTakeInDownload).mockResolvedValue(
      progress({
        state: 'finished',
        failed: [{ title: 'Opener', artist: 'Band', why: 'refused' }],
      }),
    )
    await useTakeInStore().download(album)
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS)
    expect(toasts[1]?.[0]).toBe('error')
    expect(toasts[1]?.[2]).toContain(
      '1 failed (Opener: ' + i18n.global.t('library.takeIn.why.refused'),
    )
    expect(library.reloadAfterScan).not.toHaveBeenCalled()
  })

  it('asks which library when there are several', async () => {
    writable('Music', 'Vinyl')
    const store = useTakeInStore()
    await store.download(album)
    expect(startTakeIn).not.toHaveBeenCalled()
    expect(store.picking?.libraries.map((l) => l.name)).toEqual(['Music', 'Vinyl'])
  })

  it('says when the library has it all, and refusals in words', async () => {
    vi.mocked(startTakeIn).mockResolvedValueOnce({
      download: '',
      songs: 2,
      there: 2,
      coming: 0,
      fetched: 0,
      bytes: 0,
    })
    await useTakeInStore().download(album)
    expect(toasts[0]?.[0]).toBe('information')
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS)
    expect(getTakeInDownload).not.toHaveBeenCalled()

    vi.mocked(startTakeIn).mockRejectedValueOnce({ key: 'no_space' })
    await useTakeInStore().download(album)
    expect(toasts[1]).toEqual([
      'error',
      i18n.global.t('library.takeIn.notStarted'),
      i18n.global.t('library.takeIn.refused.no_space'),
    ])
  })

  it('keeps following through an answer that failed, not through three', async () => {
    vi.mocked(getTakeInDownload)
      .mockRejectedValueOnce(new Error('blip'))
      .mockResolvedValueOnce(progress({ state: 'finished', done: 1 }))
    await useTakeInStore().download(album)
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS * 2)
    expect(toasts[1]?.[1]).toBe('Added to the library: First')

    vi.mocked(getTakeInDownload).mockReset().mockRejectedValue(new Error('gone'))
    const store = useTakeInStore()
    await store.download(album)
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS * 10)
    expect(getTakeInDownload).toHaveBeenCalledTimes(3)
    expect(store.downloadingAny(['srv:friend:al'])).toBe(false)
  })

  it('lets go of a download the library no longer knows, and reads it again', async () => {
    vi.mocked(getTakeInDownload).mockRejectedValue({ key: 'not_found' })
    await useTakeInStore().download(album)
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS * 5)
    expect(getTakeInDownload).toHaveBeenCalledTimes(1)
    expect(library.reloadAfterScan).toHaveBeenCalled()
  })

  it('stops following on sign-out', async () => {
    vi.mocked(getTakeInDownload).mockResolvedValue(progress())
    const store = useTakeInStore()
    await store.download(album)
    store.resetForLogout()
    await vi.advanceTimersByTimeAsync(DOWNLOAD_POLL_MS * 3)
    expect(getTakeInDownload).not.toHaveBeenCalled()
    expect(store.downloadingAny(['srv:friend:al'])).toBe(false)
  })
})
