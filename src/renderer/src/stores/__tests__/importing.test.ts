// The import folder is asked about while a page shows it, and beyond that
// until albums on their way are through: then one notice, and fresh lists.
// First: what is mocked below is imported by it, and would be bound unmocked
// while its own mock is still being made.
import '@/stores/auth'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  getImportFolder,
  joinImports,
  takeIn,
  type ImportAlbum,
  type ImportFolder,
  type ImportTake,
  type ImportTaken,
} from '@/services/connect/importing'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import type { ToastTuple } from '@/types/events'
import type Toast from '@/types/toast'
import { BUSY_POLL_MS, IDLE_POLL_MS, READING_MS, useImportingStore } from '../importing'

vi.mock('@/services/connect/importing', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/importing')>()),
  getImportFolder: vi.fn(),
  joinImports: vi.fn(),
  takeIn: vi.fn(),
}))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  listLibraries: vi.fn(),
}))
const library = { albumCache: {}, artistCache: {}, reloadAfterScan: vi.fn() }
vi.mock('../library', () => ({ useLibraryStore: () => library }))

const t = i18n.global.t

function album(id: string, change: Partial<ImportAlbum> = {}): ImportAlbum {
  return {
    id,
    name: id,
    folder: id,
    state: 'ready',
    error: '',
    detail: '',
    ...change,
  } as ImportAlbum
}

function taken(id: string, change: Partial<ImportTaken> = {}): ImportTaken {
  return {
    id,
    name: id,
    artist: '',
    library: 'Music',
    libraryId: 1,
    songs: 3,
    left: 0,
    replaced: 0,
    albumId: 'al',
    at: 1,
    ...change,
  }
}

function answer(albums: ImportAlbum[] = [], done: ImportTaken[] = []): void {
  const folder: ImportFolder = { state: 'ok', removes: true, kept: 0, albums, taken: done }
  vi.mocked(getImportFolder).mockResolvedValue(folder)
}

const take = (id: string) => ({ id }) as ImportTake
const asked = () => vi.mocked(getImportFolder).mock.calls.length
const pass = (ms: number) => vi.advanceTimersByTimeAsync(ms)

let toasts: ToastTuple[]
const onToast = (toast: Toast | ToastTuple): void => void toasts.push(toast as ToastTuple)

beforeEach(() => {
  vi.useFakeTimers()
  localStorage.clear()
  setActivePinia(createPinia())
  toasts = []
  library.reloadAfterScan.mockReset().mockResolvedValue(undefined)
  vi.mocked(getImportFolder).mockReset()
  vi.mocked(takeIn).mockReset().mockResolvedValue([])
  vi.mocked(listLibraries).mockReset()
  answer()
  emitter.on('toast', onToast)
})

afterEach(() => {
  useImportingStore().unwatch()
  useImportingStore().resetForLogout()
  emitter.all.clear()
  vi.useRealTimers()
})

describe('asking', () => {
  it('goes on only while a page watches', async () => {
    const store = useImportingStore()
    store.watch()
    await pass(0)
    expect(asked()).toBe(1)
    await pass(IDLE_POLL_MS)
    expect(asked()).toBe(2)
    store.unwatch()
    await pass(IDLE_POLL_MS * 3)
    expect(asked()).toBe(2)
  })

  it('goes on while one of two pages is left', async () => {
    const store = useImportingStore()
    store.watch()
    store.watch()
    store.unwatch()
    await pass(IDLE_POLL_MS)
    expect(asked()).toBe(2)
  })

  it('is quicker while albums are added, and outlasts the page', async () => {
    answer([album('a', { state: 'taking' })])
    const store = useImportingStore()
    store.watch()
    await pass(0)
    store.unwatch()
    await pass(BUSY_POLL_MS)
    expect(asked()).toBe(2)
    answer()
    await pass(BUSY_POLL_MS)
    await pass(IDLE_POLL_MS * 3)
    expect(asked()).toBe(3)
  })

  it('keeps what it knows when an answer fails, and asks again', async () => {
    answer([album('a')])
    const store = useImportingStore()
    store.watch()
    await pass(0)
    vi.mocked(getImportFolder).mockRejectedValueOnce(new Error('away'))
    await pass(IDLE_POLL_MS)
    expect(store.failed).toBe(true)
    expect(store.ready).toBe(1)
    await pass(IDLE_POLL_MS)
    expect(store.failed).toBe(false)
  })

  it('ends with the login, also for an answer on its way', async () => {
    let late!: (folder: ImportFolder) => void
    vi.mocked(getImportFolder).mockReturnValue(new Promise((resolve) => (late = resolve)))
    const store = useImportingStore()
    store.watch()
    store.resetForLogout()
    late({ state: 'ok', removes: true, kept: 0, albums: [album('a')], taken: [] })
    await pass(IDLE_POLL_MS * 2)
    expect(store.folder).toBeNull()
    expect(asked()).toBe(1)
  })
})

describe('what ended', () => {
  it('says nothing of what was over before the first look', async () => {
    answer([album('b', { state: 'failed', error: 'no_space' })], [taken('a')])
    useImportingStore().watch()
    await pass(0)
    expect(toasts).toEqual([])
    expect(library.reloadAfterScan).not.toHaveBeenCalled()
  })

  it('is told once for all albums, when the last is through', async () => {
    const store = useImportingStore()
    store.watch()
    await pass(0)
    answer([album('a', { state: 'taking' }), album('b', { state: 'queued' })])
    await store.take([take('a'), take('b')])
    answer([album('b', { state: 'taking' })], [taken('a')])
    await pass(BUSY_POLL_MS)
    expect(toasts).toEqual([])
    answer([], [taken('b'), taken('a')])
    await pass(BUSY_POLL_MS)
    expect(toasts).toHaveLength(1)
    expect(toasts[0]![1]).toBe(t('importing.finishedMany', { n: '2' }, 2))
    expect(toasts[0]![2]).toBe(t('importing.songsAdded', { n: '6' }, 6))
    expect(library.reloadAfterScan).toHaveBeenCalledOnce()
  })

  it('notices an album that was through before the next look', async () => {
    const store = useImportingStore()
    answer([album('a')])
    vi.mocked(takeIn).mockImplementation(async () => {
      answer([], [taken('a')])
      return []
    })
    // Nobody had looked before either.
    await store.take([take('a')])
    expect(toasts.map(([, title]) => title)).toEqual([t('importing.finished', { name: 'a' })])
  })

  it('counts an album added a second time', async () => {
    answer([], [taken('a')])
    useImportingStore().watch()
    await pass(0)
    answer([], [taken('a', { at: 2 }), taken('a')])
    await pass(IDLE_POLL_MS)
    expect(toasts).toHaveLength(1)
  })

  it('says why an album failed, also at once', async () => {
    const store = useImportingStore()
    store.watch()
    await pass(0)
    answer([album('a', { state: 'failed', error: 'no_space' })])
    await store.take([take('a')])
    expect(toasts).toEqual([
      ['error', t('importing.failed', { name: 'a' }), t('importing.refused.no_space')],
    ])
    await pass(IDLE_POLL_MS)
    expect(toasts).toHaveLength(1)
  })

  it('does not call a refused album a failed one', async () => {
    const store = useImportingStore()
    const failed = album('a', { state: 'failed', error: 'no_space' })
    answer([failed])
    const refused = [{ id: 'a', error: 'busy', detail: '' }]
    vi.mocked(takeIn).mockResolvedValue(refused)
    expect(await store.take([take('a')])).toEqual(refused)
    expect(toasts).toEqual([])
  })

  it('reads the lists again once the library has the album, page or not', async () => {
    const store = useImportingStore()
    store.watch()
    await pass(0)
    answer([], [taken('a', { albumId: '' })])
    await store.take([take('a')])
    store.unwatch()
    expect(library.reloadAfterScan).toHaveBeenCalledTimes(1)
    answer([], [taken('a')])
    await pass(BUSY_POLL_MS)
    expect(library.reloadAfterScan).toHaveBeenCalledTimes(2)
    expect(toasts).toHaveLength(1)
  })

  it('does not wait for that forever', async () => {
    const store = useImportingStore()
    answer([], [])
    await store.load()
    answer([], [taken('a', { albumId: '' })])
    await store.take([take('a')])
    await pass(READING_MS * 2)
    const before = asked()
    await pass(READING_MS)
    expect(asked()).toBe(before)
  })
})

it('knows the joined album in place of its parts when it is opened', async () => {
  answer([album('a'), album('b')])
  const store = useImportingStore()
  await store.load()
  vi.mocked(joinImports).mockImplementation(async () => {
    answer([album('ab')])
    return 'ab'
  })
  expect(await store.join(['a', 'b'])).toBe('ab')
  expect(store.folder!.albums.map(({ id }) => id)).toEqual(['ab'])
})

describe('the library albums go to', () => {
  const libraries = [{ id: 1 }, { id: 2 }] as OwnLibrary[]

  it('is the first, until one is chosen, which is remembered', async () => {
    vi.mocked(listLibraries).mockResolvedValue(libraries)
    const store = useImportingStore()
    expect(store.libraryId).toBe(0)
    await store.loadLibraries()
    expect(store.libraryId).toBe(1)
    store.chooseLibrary(2)
    setActivePinia(createPinia())
    await useImportingStore().loadLibraries()
    expect(useImportingStore().libraryId).toBe(2)
  })

  it('has the folder read anew, as each can have other editions', async () => {
    vi.mocked(listLibraries).mockResolvedValue(libraries)
    answer([])
    const store = useImportingStore()
    await store.loadLibraries()
    await store.load()
    expect(getImportFolder).toHaveBeenLastCalledWith(1)
    store.chooseLibrary(2)
    await vi.waitFor(() => expect(getImportFolder).toHaveBeenLastCalledWith(2))
  })

  it('is another one when the chosen is gone', async () => {
    vi.mocked(listLibraries).mockResolvedValue(libraries.slice(0, 1))
    const store = useImportingStore()
    store.chooseLibrary(2)
    await store.loadLibraries()
    expect(store.libraryId).toBe(1)
  })
})
