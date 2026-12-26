// A save is followed by the store, whatever became of the dialog: the
// lists hear of it, and the notice offers to take it back.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  followTagChange,
  saveTags,
  undoTagChange,
  type TagChange,
  type TagSaveRequest,
} from '@/services/connect/tagging'
import type Toast from '@/types/toast'
import type { ToastTuple } from '@/types/events'
import { useTaggingStore } from '../tagging'

vi.mock('@/services/connect/filePaths', () => ({
  startRename: vi.fn().mockResolvedValue({ id: 'c', state: 'running' }),
}))
vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  saveTags: vi.fn(),
  undoTagChange: vi.fn(),
  followTagChange: vi.fn(),
}))

const library = { albumCache: {}, artistCache: {}, reloadAfterScan: vi.fn() }
vi.mock('../library', () => ({ useLibraryStore: () => library }))

const request = { name: 'Album', changes: [] } as unknown as TagSaveRequest
const target = { songs: ['a'], albums: ['al'] }

function ended(change: Partial<TagChange> = {}): TagChange {
  return {
    id: 'c',
    name: 'Album',
    kind: 'save',
    createdAt: 0,
    state: 'done',
    done: 2,
    total: 2,
    undoable: true,
    undone: false,
    skipped: 0,
    listed: 1,
    ...change,
  }
}

let toasts: Toast[]
const onToast = (toast: Toast | ToastTuple): void => {
  toasts.push(
    Array.isArray(toast) ? { level: toast[0], title: toast[1], message: toast[2] } : toast,
  )
}
const onChanged = vi.fn()

beforeEach(() => {
  setActivePinia(createPinia())
  toasts = []
  library.albumCache = { al: {} }
  library.reloadAfterScan.mockReset().mockResolvedValue(undefined)
  onChanged.mockReset()
  vi.mocked(saveTags).mockReset().mockResolvedValue({ id: 'c', state: 'running' })
  vi.mocked(undoTagChange).mockReset().mockResolvedValue({ id: 'u', state: 'running' })
  vi.mocked(followTagChange).mockReset().mockResolvedValue(ended())
  emitter.on('toast', onToast)
  emitter.on('tagsChanged', onChanged)
})

afterEach(() => emitter.all.clear())

describe('saving', () => {
  it('has the lists read again, with nothing old left to answer', async () => {
    onChanged.mockImplementation(() => expect(library.albumCache).toEqual({}))
    await useTaggingStore().save(request, target)
    expect(onChanged).toHaveBeenCalledWith(target)
    expect(library.reloadAfterScan).toHaveBeenCalledOnce()
    expect(useTaggingStore().running).toBeNull()
  })

  it('shows how far it is meanwhile', async () => {
    vi.mocked(followTagChange).mockImplementation(async (_id, options) => {
      options?.onProgress?.(ended({ state: 'running', done: 1 }))
      expect(useTaggingStore().running).toMatchObject({ done: 1, total: 2 })
      return ended()
    })
    await useTaggingStore().save(request, target)
    expect.assertions(1)
  })

  it('passes a refusal on without touching anything', async () => {
    vi.mocked(saveTags).mockRejectedValue(new ConnectApiError('x', { detail: 'changed' }))
    await expect(useTaggingStore().save(request, target)).rejects.toThrow()
    expect(onChanged).not.toHaveBeenCalled()
    expect(toasts).toEqual([])
  })

  it('says why it failed and offers no undo', async () => {
    vi.mocked(followTagChange).mockResolvedValue(
      ended({ state: 'failed', error: 'read_only', undoable: false }),
    )
    await useTaggingStore().save(request, target)
    expect(toasts).toHaveLength(1)
    expect(toasts[0]).toMatchObject({ level: 'error' })
    expect(toasts[0]!.message).toContain('read-only')
    expect(toasts[0]!.action).toBeUndefined()
  })

  it('reads the lists again even when it lost track', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(followTagChange).mockRejectedValue(new Error('offline'))
    expect(await useTaggingStore().save(request, target)).toBeNull()
    expect(library.reloadAfterScan).toHaveBeenCalledOnce()
    expect(toasts[0]).toMatchObject({ level: 'error' })
  })

  it('is no longer followed after signing out', async () => {
    let signal: AbortSignal | undefined
    vi.mocked(followTagChange).mockImplementation(
      (_id, options) =>
        new Promise((resolve) => {
          signal = options?.signal
          signal?.addEventListener('abort', () => resolve(null))
        }),
    )
    const saving = useTaggingStore().save(request, target)
    await flushPromises()
    useTaggingStore().resetForLogout()
    expect(await saving).toBeNull()
    expect(onChanged).not.toHaveBeenCalled()
    expect(toasts).toEqual([])
  })
})

describe('waiting for its turn', () => {
  it('leaves a quiet save to whoever tries it again', async () => {
    await useTaggingStore().save(request, target, { quiet: true })
    expect(vi.mocked(saveTags).mock.calls[0]).toHaveLength(1)
    await useTaggingStore().save(request, target)
    expect(vi.mocked(saveTags).mock.calls[1]![1]).toBeDefined()
  })

  it('says nothing when an undo was called off', async () => {
    vi.mocked(undoTagChange).mockRejectedValue(new ConnectApiError('x', { detail: 'cancelled' }))
    await useTaggingStore().undoFromToast(ended(), target)
    expect(toasts).toEqual([])
  })
})

it('keeps the progress of each of two changes apart', async () => {
  const store = useTaggingStore()
  const ends: ((change: TagChange) => void)[] = []
  vi.mocked(followTagChange).mockImplementation((id, options) => {
    options!.onProgress!(ended({ id, state: 'running', done: 1, total: id === 'c' ? 2 : 9 }))
    return new Promise((resolve) => ends.push(resolve))
  })
  vi.mocked(saveTags)
    .mockResolvedValueOnce({ id: 'c', state: 'running' })
    .mockResolvedValueOnce({ id: 'd', state: 'running' })
  void store.save(request, target)
  await flushPromises()
  void store.save(request, target)
  await flushPromises()
  expect(store.running).toMatchObject({ id: 'c', total: 2 })
  ends[0]!(ended())
  await flushPromises()
  expect(store.running).toMatchObject({ id: 'd', total: 9 })
})

describe('undoing', () => {
  it('is offered in the notice, and followed like a save', async () => {
    await useTaggingStore().save(request, target)
    vi.mocked(followTagChange).mockResolvedValue(ended({ id: 'u', kind: 'undo' }))
    toasts.pop()!.action!.onClick()
    await flushPromises()
    expect(undoTagChange).toHaveBeenCalledWith('c', [], expect.anything())
    expect(onChanged).toHaveBeenCalledTimes(2)
    // An undo is redone from the tools page, not from here.
    expect(toasts).toHaveLength(1)
    expect(toasts[0]!.action).toBeUndefined()
  })

  it('asks before albums are regrouped', async () => {
    const refusal = new ConnectApiError('x', { detail: 'confirm' })
    vi.mocked(undoTagChange).mockRejectedValueOnce(refusal)
    await useTaggingStore().undoFromToast(ended(), target)
    expect(onChanged).not.toHaveBeenCalled()
    toasts[0]!.action!.onClick()
    await flushPromises()
    expect(undoTagChange).toHaveBeenLastCalledWith('c', ['split', 'merge'], expect.anything())
    expect(onChanged).toHaveBeenCalledOnce()
  })

  it('says why it could not', async () => {
    vi.mocked(undoTagChange).mockRejectedValue(new ConnectApiError('x', { detail: 'undone' }))
    await useTaggingStore().undoFromToast(ended(), target)
    expect(toasts[0]).toMatchObject({ level: 'error', title: 'Album' })
  })

  it('counts the files whose newer values were left alone', async () => {
    vi.mocked(followTagChange).mockResolvedValue(ended({ kind: 'undo', skipped: 1 }))
    await useTaggingStore().undo({ id: 'c', name: 'Album' })
    expect(toasts[0]!.message).toContain('In one file')
  })
})

describe('renaming', () => {
  it('is followed like a save, and told as moved files', async () => {
    vi.mocked(followTagChange).mockResolvedValue(ended({ what: 'paths' }))
    const started = vi.fn()
    await useTaggingStore().rename({ albums: ['al'], name: 'Album', token: 'p' }, started)
    expect(started).toHaveBeenCalledOnce()
    expect(onChanged).toHaveBeenCalledWith({ songs: [], albums: ['al'] })
    expect(toasts[0]).toMatchObject({
      title: i18n.global.t('tagging.rename.saved', { name: 'Album' }),
    })
    expect(toasts[0]!.action?.label).toBe(i18n.global.t('common.undo'))
  })

  it('leaves the word to whoever saves several, one after another', async () => {
    vi.mocked(saveTags).mockResolvedValue({ id: 'c' } as never)
    vi.mocked(followTagChange).mockResolvedValue(ended())
    const change = await useTaggingStore().save(request, target, { quiet: true })
    await flushPromises()
    expect(change?.state).toBe('done')
    expect(toasts).toEqual([])
    expect(library.reloadAfterScan).not.toHaveBeenCalled()
  })
})
