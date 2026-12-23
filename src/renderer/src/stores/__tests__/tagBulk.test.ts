// The run of many albums is followed only while something goes on, laid
// together from what changed, and its end is told once.
import '@/stores/auth'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  getBulkRun,
  searchBulk,
  splitBulk,
  undoBulk,
  writeBulk,
  type BulkRun,
} from '@/services/connect/tagBulk'
import { bulkAlbum, bulkRun } from '@/services/connect/__tests__/bulkFixtures'
import type { ToastTuple } from '@/types/events'
import { POLL_MS, useTagBulkStore } from '../tagBulk'
import { useTaggingStore } from '../tagging'

vi.mock('@/services/connect/tagBulk', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagBulk')>()),
  getBulkRun: vi.fn(),
  searchBulk: vi.fn(),
  splitBulk: vi.fn(),
  writeBulk: vi.fn(),
  undoBulk: vi.fn(),
}))

const t = i18n.global.t
const asked = () => vi.mocked(getBulkRun).mock.calls.length
const pass = (ms: number) => vi.advanceTimersByTimeAsync(ms)
const answer = (run: BulkRun | null | undefined) => vi.mocked(getBulkRun).mockResolvedValue(run)
const states = () => useTagBulkStore().run!.albums.map(({ state }) => state)

let toasts: ToastTuple[]
let refresh: ReturnType<typeof vi.fn>

beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
  toasts = []
  refresh = vi.fn()
  useTaggingStore().refresh = refresh as never
  for (const call of [getBulkRun, searchBulk, splitBulk, writeBulk, undoBulk])
    vi.mocked(call).mockReset()
  answer(null)
  emitter.on('toast', (toast) => void toasts.push(toast as ToastTuple))
})

afterEach(() => {
  useTagBulkStore().unwatch()
  useTagBulkStore().resetForLogout()
  emitter.all.clear()
  vi.useRealTimers()
})

describe('asking', () => {
  it('goes on while a search does, and ends with it', async () => {
    answer(bulkRun([bulkAlbum('a', { state: 'waiting' })], { state: 'searching' }))
    useTagBulkStore().watch()
    await pass(POLL_MS)
    expect(asked()).toBe(2)
    answer(bulkRun([bulkAlbum('a')]))
    await pass(POLL_MS)
    await pass(POLL_MS * 5)
    expect(asked()).toBe(3)
  })

  it('ends with the page while only searching', async () => {
    answer(bulkRun([], { state: 'searching' }))
    const store = useTagBulkStore()
    store.watch()
    await pass(0)
    store.unwatch()
    await pass(POLL_MS * 5)
    expect(asked()).toBe(1)
  })

  it('is tried again when an answer fails, keeping what is known', async () => {
    answer(bulkRun([bulkAlbum('a')], { state: 'searching' }))
    const store = useTagBulkStore()
    store.watch()
    await pass(0)
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(getBulkRun).mockRejectedValueOnce(new Error('away'))
    await pass(POLL_MS)
    expect(store.failed).toBe(true)
    expect(store.run!.albums).toHaveLength(1)
    await pass(POLL_MS)
    expect(store.failed).toBe(false)
  })

  it('tells an older library from one without a run', async () => {
    const store = useTagBulkStore()
    await store.load()
    expect(store.supported).toBe(true)
    answer(undefined)
    await store.load()
    expect(store.supported).toBe(false)
    expect(store.run).toBeNull()
  })
})

describe('what changed', () => {
  it('is laid over what is known, in the same order', async () => {
    const waiting = { state: 'waiting' } as const
    answer(bulkRun([bulkAlbum('a', waiting), bulkAlbum('b', waiting)], { state: 'searching' }))
    const store = useTagBulkStore()
    store.watch()
    await pass(0)
    answer(bulkRun([bulkAlbum('b')], { state: 'searching', rev: '2', full: false }))
    await pass(POLL_MS)
    expect(getBulkRun).toHaveBeenLastCalledWith('1')
    expect(store.run!.albums.map(({ id }) => id)).toEqual(['a', 'b'])
    expect(states()).toEqual(['waiting', 'found'])
    await pass(POLL_MS)
    expect(getBulkRun).toHaveBeenLastCalledWith('2')
  })

  it('takes the place of everything in a full answer', async () => {
    answer(bulkRun([bulkAlbum('a')]))
    const store = useTagBulkStore()
    await store.load()
    answer(bulkRun([bulkAlbum('z')]))
    await store.load()
    expect(store.run!.albums.map(({ id }) => id)).toEqual(['z'])
  })

  it('forgets a joined album once it is taken apart, and searches on', async () => {
    answer(bulkRun([bulkAlbum('ab', { joins: true }), bulkAlbum('c')]))
    const store = useTagBulkStore()
    store.watch()
    await pass(0)
    const parts = ['a', 'b'].map((id) => bulkAlbum(id, { state: 'waiting' }))
    vi.mocked(splitBulk).mockResolvedValue(
      bulkRun([...parts, bulkAlbum('c')], { state: 'searching' }),
    )
    await store.split('ab')
    expect(store.run!.albums.map(({ id }) => id)).toEqual(['a', 'b', 'c'])
    const before = asked()
    await pass(POLL_MS)
    expect(asked()).toBe(before + 1)
  })

  it('takes in an album that only a change names', async () => {
    answer(bulkRun([bulkAlbum('a')]))
    const store = useTagBulkStore()
    await store.load()
    answer(bulkRun([bulkAlbum('b')], { rev: '2', full: false }))
    await store.load()
    expect(store.run!.albums.map(({ id }) => id)).toEqual(['a', 'b'])
  })

  it('does not go back to an answer from before a new search', async () => {
    let late!: (run: BulkRun) => void
    vi.mocked(getBulkRun).mockReturnValueOnce(new Promise((resolve) => (late = resolve)))
    const store = useTagBulkStore()
    void store.load()
    vi.mocked(searchBulk).mockResolvedValue(bulkRun([bulkAlbum('new')]))
    await store.search({ albums: ['new'] })
    late(bulkRun([bulkAlbum('old')]))
    await pass(0)
    expect(store.run!.albums[0]!.id).toBe('new')
  })
})

describe('writing', () => {
  const both = (state: 'found' | 'queued' | 'written', change: Partial<BulkRun> = {}) =>
    bulkRun([bulkAlbum('a', { state }), bulkAlbum('b', { state })], change)

  it('is followed to its end without a page, and told once', async () => {
    const store = useTagBulkStore()
    vi.mocked(writeBulk).mockResolvedValue(both('queued', { state: 'writing' }))
    await store.write(['a', 'b'], 'missing')
    expect(toasts).toEqual([])
    answer(bulkRun([bulkAlbum('a', { state: 'written' }), bulkAlbum('b', { state: 'failed' })]))
    await pass(POLL_MS)
    expect(toasts.map(([level, title, text]) => [level, title, text])).toEqual([
      [
        'information',
        t('tagging.bulk.writtenMany', { n: '1' }, 1),
        t('tagging.bulk.notWritten', { n: '1' }, 1),
      ],
    ])
    expect(refresh).toHaveBeenCalledTimes(1)
    await pass(POLL_MS * 5)
    expect(asked()).toBe(1)
  })

  it('tells also of one that was through at once', async () => {
    vi.mocked(writeBulk).mockResolvedValue(both('written'))
    await useTagBulkStore().write(['a', 'b'], 'all')
    expect(toasts[0]![1]).toBe(t('tagging.bulk.writtenMany', { n: '2' }, 2))
  })

  it('tells nothing of albums that were stopped before', async () => {
    const store = useTagBulkStore()
    vi.mocked(writeBulk).mockResolvedValue(both('queued', { state: 'writing' }))
    await store.write(['a', 'b'], 'missing')
    answer(both('found'))
    await pass(POLL_MS)
    expect(toasts).toEqual([])
    expect(refresh).not.toHaveBeenCalled()
  })

  it('counts what an undo took back', async () => {
    const store = useTagBulkStore()
    answer(both('written', { undoable: 2 }))
    await store.load()
    vi.mocked(undoBulk).mockResolvedValue(
      bulkRun([bulkAlbum('a', { state: 'undone' }), bulkAlbum('b', { state: 'undone' })]),
    )
    await store.undo()
    expect(toasts[0]![1]).toBe(t('tagging.bulk.undoneMany', { n: '2' }, 2))
  })

  it('says why it was refused to whoever asked, and tells nothing', async () => {
    vi.mocked(writeBulk).mockRejectedValue(new Error('no'))
    await expect(useTagBulkStore().write(['a'], 'missing')).rejects.toThrow('no')
    answer(both('written'))
    await useTagBulkStore().load()
    expect(toasts).toEqual([])
  })
})
