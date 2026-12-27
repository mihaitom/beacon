// The sorting is followed while a page shows it, and writing to its end.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import {
  getSortRun,
  undoSort,
  writeSort,
  type SortRun,
  type SortSong,
} from '@/services/connect/artistSort'
import {
  isMoving,
  sortAlbums,
  sortDifference,
  sortDoubtOf,
  sortGroupOf,
} from '@/services/library/artistSorting'
import { useTaggingStore } from '@/stores/tagging'
import { POLL_MS, useArtistSortStore } from '../artistSort'

vi.mock('@/services/connect/artistSort', () => ({
  getSortRun: vi.fn(),
  undoSort: vi.fn(),
  writeSort: vi.fn(),
}))

const song = (id: string, more: Partial<SortSong> = {}): SortSong =>
  ({ id, title: id, artist: 'X', why: 'best', choice: '', state: '', ...more }) as SortSong
const run = (songs: SortSong[], more: Partial<SortRun> = {}): SortRun =>
  ({ id: 'r', state: 'ready', rev: 'a.1', full: true, songs, ...more }) as SortRun

const toasts: unknown[] = []
const heard = (toast: unknown): void => void toasts.push(toast)
let refresh: ReturnType<typeof vi.fn>

beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
  toasts.length = 0
  emitter.on('toast', heard)
  refresh = vi.fn()
  useTaggingStore().refresh = refresh as never
  vi.mocked(getSortRun).mockReset()
})
afterEach(() => {
  useArtistSortStore().resetForLogout()
  emitter.off('toast', heard)
  vi.useRealTimers()
})

describe('the sorting of an artist', () => {
  it('lays only what changed over the songs known', async () => {
    const store = useArtistSortStore()
    vi.mocked(getSortRun).mockResolvedValueOnce(run([song('a'), song('b')], { state: 'looking' }))
    store.watch()
    await vi.advanceTimersByTimeAsync(0)
    vi.mocked(getSortRun).mockResolvedValueOnce(
      run([song('b', { choice: 'skip' })], { full: false, rev: 'a.2' }),
    )
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(getSortRun).toHaveBeenLastCalledWith('a.1')
    expect(store.run!.songs.map(({ id, choice }) => id + choice)).toEqual(['a', 'bskip'])
    await vi.advanceTimersByTimeAsync(10 * POLL_MS)
    expect(getSortRun).toHaveBeenCalledTimes(2) // ready: nothing to follow
    store.unwatch()
  })

  it('follows writing to its end without a page, and then has the lists read again', async () => {
    const store = useArtistSortStore()
    vi.mocked(writeSort).mockResolvedValue(
      run([song('a', { state: 'queued' }), song('b', { state: 'queued' })], { state: 'writing' }),
    )
    await store.write()
    expect(refresh).not.toHaveBeenCalled()
    vi.mocked(getSortRun).mockResolvedValue(
      run([song('a', { state: 'written' }), song('b', { state: 'failed' })]),
    )
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(refresh).toHaveBeenCalledOnce()
    expect(toasts).toHaveLength(1)
  })

  it('tells of a writing that was over before it was looked at', async () => {
    const store = useArtistSortStore()
    store.run = run([song('a', { why: 'moves' }), song('b')])
    vi.mocked(writeSort).mockResolvedValue(
      run([song('a', { why: 'moves', state: 'written', changeId: 'c' }), song('b')]),
    )
    await store.write(true)
    expect(writeSort).toHaveBeenLastCalledWith(true, 'a.1')
    expect(refresh).toHaveBeenCalledOnce()
    expect(toasts).toEqual([['success', expect.any(String), '']])
  })

  it('does not call an undo a failure that left a song out', async () => {
    const store = useArtistSortStore()
    const written = { state: 'written', changeId: 'c' } as const
    store.run = run([song('a', written), song('b', written)])
    vi.mocked(undoSort).mockResolvedValue(
      run([song('a', { state: 'undone' }), song('b', { ...written, error: 'denied' })]),
    )
    await store.undo()
    expect(toasts).toEqual([['information', expect.any(String), expect.stringMatching(/./)]])
  })

  it('knows a library that cannot sort yet', async () => {
    const store = useArtistSortStore()
    vi.mocked(getSortRun).mockResolvedValue(undefined)
    await store.load()
    expect([store.loaded, store.supported]).toEqual([true, false])
  })
})

describe('what becomes of the songs', () => {
  const to = (release: string, have = 0) => ({ release, have, albumArtist: 'X' }) as SortSong['to']

  it('puts those of one album together, the fullest album first', () => {
    const albums = sortAlbums([
      song('a', { why: 'moves', to: to('one') }),
      song('b', { why: 'moves', to: to('two', 5) }),
      song('c', { why: 'moves', to: to('one') }),
      song('d', { why: 'alone', by: { id: 'dj', name: 'DJ' } }),
      song('e', { why: 'alone', by: { id: 'mc', name: 'MC' } }),
    ])
    expect(albums.map(({ songs }) => songs.map(({ id }) => id).join(''))).toEqual([
      'b',
      'ac',
      'd',
      'e',
    ])
  })

  it('moves neither what is skipped nor what is moved already', () => {
    const moves = song('a', { why: 'moves', to: to('one') })
    expect(isMoving(moves)).toBe(true)
    expect(isMoving({ ...moves, choice: 'skip' })).toBe(false)
    expect(isMoving({ ...moves, state: 'written' })).toBe(false)
    expect(isMoving(song('b', { maybe: to('two') }))).toBe(false)
    expect(isMoving(song('b', { maybe: to('two'), choice: 'take' }))).toBe(true)
    expect(sortGroupOf(song('b', { maybe: to('two') }))).toBe('maybe')
    expect(sortGroupOf(song('b', { maybe: to('two'), choice: 'skip' }))).toBe('stays')
    expect(sortGroupOf({ ...moves, state: 'written' })).toBe('done')
  })

  it('keeps what sounds different out of what can all be moved at once', () => {
    const doubt = (length: number, otherSound: boolean): string =>
      sortDoubtOf(
        song('a', { duration: 200, maybe: { length, types: ['Album'], otherSound } as never }),
      )
    expect([doubt(212, false), doubt(212, true)]).toEqual(['near', 'version'])
    expect(doubt(400, true)).toBe('length')
  })

  it('names what sets the other version apart', () => {
    const mine = song("Don't Stop", { duration: 200 })
    const said = (more: object): string =>
      sortDifference(
        mine,
        { title: 'Don’t stop', length: 202, types: ['Album'], ...more } as never,
        (key) => key.split('.').pop()!,
      )
    expect(said({ length: 230 })).toBe('length')
    expect(said({ types: ['Album', 'Live'] })).toBe('live')
    expect(said({ title: 'Go' })).toBe('title')
    expect(said({})).toBe('edition')
    expect(said({ title: 'Go', otherSound: true })).toBe('title · sound')
    expect(said({ length: 400, otherSound: true })).toBe('length')
  })
})
