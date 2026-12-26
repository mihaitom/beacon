// A save whose dialog was closed while it waited: it says how it went, and
// what it still has to ask, in a notice.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import { previewTags, type TagSaveRequest } from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import type Toast from '@/types/toast'
import type { ToastTuple } from '@/types/events'
import { saveTagsAsking } from '../saveTagsAsking'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  previewTags: vi.fn(),
}))

const request = { name: 'Album', changes: [] } as unknown as TagSaveRequest
const target = { albums: ['al'] }
const refusal = (detail: string) => new ConnectApiError('x', { detail })
const split = { warnings: [{ kind: 'split', album: 'Album' }], fitted: [] }

let toasts: (Toast | ToastTuple)[]
let wanted: boolean
let save: ReturnType<typeof vi.fn>
const ask = vi.fn()

function saving() {
  return saveTagsAsking(request, target, {
    ask,
    wanted: () => wanted,
    started: () => {},
    t: i18n.global.t as never,
  })
}
/** Refuses the save, the dialog having been closed by then. */
function refusedOnceClosed(detail: string) {
  save.mockImplementationOnce(async () => {
    wanted = false
    throw refusal(detail)
  })
}

beforeEach(() => {
  setActivePinia(createPinia())
  toasts = []
  wanted = true
  ask.mockReset().mockResolvedValue(true)
  save = vi.fn().mockResolvedValue({ state: 'done' })
  useTaggingStore().save = save as never
  vi.mocked(previewTags)
    .mockReset()
    .mockResolvedValue({ warnings: [], fitted: [] } as never)
  emitter.on('toast', (toast) => toasts.push(toast))
})
afterEach(() => emitter.all.clear())

it('asks in a notice what came up meanwhile, and saves only after a yes', async () => {
  refusedOnceClosed('confirm')
  vi.mocked(previewTags)
    .mockResolvedValueOnce({ warnings: [], fitted: [] } as never)
    .mockResolvedValueOnce(split as never)
  expect(await saving()).toBe(false)
  expect([ask.mock.calls.length, save.mock.calls.length, toasts.length]).toEqual([0, 1, 1])
  const toast = toasts[0] as Toast
  expect(toast.sticky).toBe(true)
  expect(toast.message).toContain(i18n.global.t('tagging.warning.split', { album: 'Album' }))
  toast.action!.onClick()
  expect(save).toHaveBeenLastCalledWith({ ...request, confirm: ['split'] }, target)
})

it('asks again for what came up after the yes in the notice', async () => {
  refusedOnceClosed('confirm')
  vi.mocked(previewTags)
    .mockResolvedValueOnce({ warnings: [], fitted: [] } as never)
    .mockResolvedValueOnce(split as never)
    .mockResolvedValueOnce({ warnings: [{ kind: 'merge', album: 'Other' }], fitted: [] } as never)
  await saving()
  save.mockRejectedValueOnce(refusal('confirm'))
  ;(toasts[0] as Toast).action!.onClick()
  await flushPromises()
  expect(toasts).toHaveLength(2)
  expect((toasts[1] as Toast).message).toContain('Other')
  expect(save).toHaveBeenCalledTimes(2)
})

it('does not call it failed when the answer was lost', async () => {
  save.mockRejectedValue(new ConnectApiError('x', '<html>', 504))
  expect(await saving()).toBeNull()
  expect(toasts).toEqual([['error', 'Album', i18n.global.t('tagging.noAnswer')]])
})

it('asks in the dialog while that is open', async () => {
  save.mockRejectedValueOnce(refusal('confirm'))
  vi.mocked(previewTags)
    .mockResolvedValueOnce({ warnings: [], fitted: [] } as never)
    .mockResolvedValueOnce(split as never)
  expect(await saving()).toEqual({ state: 'done' })
  expect(ask).toHaveBeenCalledOnce()
  expect(save.mock.calls.at(-1)![0]).toEqual({ ...request, confirm: ['split'] })
  expect(toasts).toEqual([])
})

it('says why it was refused once the dialog is closed, and leaves it to an open one', async () => {
  save.mockRejectedValueOnce(refusal('changed'))
  await expect(saving()).rejects.toThrow()
  expect(toasts).toEqual([])
  refusedOnceClosed('changed')
  await expect(saving()).rejects.toThrow()
  expect(toasts).toHaveLength(1)
})

it('is no failure when it was called off', async () => {
  refusedOnceClosed('cancelled')
  expect(await saving()).toBe(false)
  expect(toasts).toEqual([])
})
