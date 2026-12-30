// Renaming files: every path is shown first, and only what was shown is
// carried out.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  plannedMoves,
  plannedStays,
  previewRename,
  type RenamePlan,
} from '@/services/connect/filePaths'
import { ConnectApiError } from '@/services/connect/http'
import { useTaggingStore } from '@/stores/tagging'
import { useTurnsStore } from '@/stores/turns'
import type Toast from '@/types/toast'
import RenameDialog from '../RenameDialog.vue'

vi.mock('@/services/connect/filePaths', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/filePaths')>()),
  previewRename: vi.fn(),
  plannedMoves: vi.fn(),
  plannedStays: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function plan(more: Partial<RenamePlan> = {}): RenamePlan {
  return {
    token: 'p1',
    list: 'l1',
    right: 0,
    songs: 1,
    renamed: 0,
    folders: 1,
    reasons: [],
    moves: [{ from: 'in/a.mp3', to: 'X/A.mp3', song: true }],
    moveCount: 1,
    moreFrom: {},
    moreTo: {},
    existing: [],
    stays: [],
    stayCount: 0,
    ...more,
  }
}

let wrapper: VueWrapper
let rename: ReturnType<typeof vi.fn>
const text = (): string => document.body.textContent ?? ''
/** The trees have the whole path as the row's title. */
const shows = (path: string) => !!document.querySelector(`li[title="${path}"]`)
const confirmText = (n = 1) => t('tagging.rename.confirm', { n }, n)
const button = (label: string) =>
  [...document.querySelectorAll('button')].find((b) => b.textContent?.trim() === label)

async function open() {
  emitter.emit('renameFiles', { albums: ['al'], name: 'Album' })
  await flushPromises()
}
async function click(label: string) {
  button(label)!.click()
  await flushPromises()
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(previewRename).mockReset().mockResolvedValue(plan())
  rename = vi.fn().mockResolvedValue({ state: 'done' })
  useTaggingStore().rename = rename as never
  wrapper = mount(RenameDialog, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
})
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
  emitter.all.clear()
})

describe('RenameDialog', () => {
  it('shows old and new paths, then carries out that plan', async () => {
    await open()
    for (const path of ['in/a.mp3', 'X/A.mp3']) expect(shows(path)).toBe(true)
    expect(rename).not.toHaveBeenCalled()

    await click(confirmText())
    expect(rename.mock.calls[0]![0]).toEqual({ albums: ['al'], name: 'Album', token: 'p1' })
    expect((wrapper.vm as unknown as { open: boolean }).open).toBe(false)
  })

  it('shows the pattern it was opened with, and keeps it to itself', async () => {
    emitter.emit('renameFiles', { library: 1, name: 'Music', pattern: '{album}/{title}' })
    await flushPromises()
    expect(text()).toContain('{album}/{title}')
    await click(confirmText())
    expect(rename.mock.calls[0]![0]).not.toHaveProperty('pattern')
  })

  it('leaves out most of a folder until asked, in both trees at once', async () => {
    const moves = Array.from({ length: 12 }, (_, i) => ({
      from: `in/${i}.mp3`,
      to: `X/new ${i}.mp3`,
      song: true,
    }))
    vi.mocked(previewRename).mockResolvedValue(plan({ songs: 12, moves, moveCount: 12 }))
    await open()
    expect([shows('in/11.mp3'), shows('X/new 11.mp3')]).toEqual([false, false])
    const more = document.querySelector<HTMLElement>('.path-trees__row--more button')!
    expect(more.textContent).toContain(t('tagging.rename.moreFiles', { n: 9 }))
    more.click()
    await flushPromises()
    expect([shows('in/11.mp3'), shows('X/new 11.mp3')]).toEqual([true, true])
    // The button is gone: on with the file in its place.
    expect(document.activeElement?.getAttribute('title')).toBe('in/3.mp3')
  })

  it('says why a file stays, and offers nothing when none moves', async () => {
    vi.mocked(previewRename).mockResolvedValue(
      plan({
        songs: 0,
        moves: [],
        moveCount: 0,
        stays: [
          { path: 'b.mp3', reason: 'missing', detail: 'album' },
          { path: 'c.mp3', reason: 'taken', detail: 'X/C.mp3' },
        ],
        stayCount: 2,
        reasons: [
          { reason: 'missing', count: 1 },
          { reason: 'taken', count: 1 },
        ],
      }),
    )
    await open()
    expect(text()).toContain(t('tagging.rename.none'))
    expect(text()).toContain(
      t('tagging.rename.why.missing', { about: t('settings.paths.names.album') }),
    )
    expect(text()).toContain(t('tagging.rename.why.taken', { path: 'X/C.mp3' }))
    expect(text()).toContain(t('tagging.rename.duplicateHint'))
    expect(button(confirmText(0))).toBeUndefined()
  })

  it('says which songs get a number behind their name', async () => {
    vi.mocked(previewRename).mockResolvedValue(plan({ numbered: 2 }))
    await open()
    expect(text()).toContain(t('tagging.rename.numbered', { n: '2' }, 2))
    expect(text()).toContain(t('tagging.rename.duplicateHint'))
  })

  it('leads to joining editions only where one has the folder of another', async () => {
    const stays = (editions: boolean) =>
      plan({ stayCount: 1, stays: [], reasons: [{ reason: 'album', count: 1 }], editions })
    // Another album of the same name: nothing joins those.
    vi.mocked(previewRename).mockResolvedValue(stays(false))
    await open()
    expect(text()).not.toContain(t('tagging.rename.editionsHint'))
    vi.mocked(previewRename).mockResolvedValue(stays(true))
    await open()
    expect(text()).toContain(t('tagging.rename.editionsHint'))
  })

  it('checks again before anything once the files have changed', async () => {
    await open()
    rename.mockRejectedValue(
      Object.assign(new ConnectApiError('x', 409), { body: { detail: 'changed' } }),
    )
    await click(confirmText())
    expect(text()).toContain(t('tagging.refused.changed'))
    expect(button(confirmText())).toBeUndefined()

    vi.mocked(previewRename).mockResolvedValue(plan({ token: 'p2' }))
    rename.mockResolvedValue({ state: 'done' })
    await click(t('tagging.rename.checkAgain'))
    await click(confirmText())
    expect(rename.mock.lastCall![0]).toMatchObject({ token: 'p2' })
  })

  it('stays open when nothing was renamed', async () => {
    await open()
    rename.mockResolvedValue({ state: 'failed' })
    await click(confirmText())
    expect(text()).toContain(t('tagging.rename.nothingDone'))
  })

  it('shows the plan of the last opening only', async () => {
    let late: (p: RenamePlan) => void = () => {}
    vi.mocked(previewRename).mockReturnValueOnce(new Promise((resolve) => (late = resolve)))
    await open()
    await open()
    late(plan({ moves: [{ from: 'old', to: 'stale/one.mp3', song: true }] }))
    await flushPromises()
    expect(shows('stale/one.mp3')).toBe(false)
  })

  it('names what an earlier renaming left behind', async () => {
    vi.mocked(previewRename).mockResolvedValue(
      plan({ songs: 0, moves: [{ from: 'in/cover.jpg', to: 'X/cover.jpg', song: false }] }),
    )
    await open()
    expect(text()).toContain(t('tagging.rename.left', {}, 1))
  })

  it('sums a large plan up, and lists it when asked', async () => {
    vi.mocked(plannedMoves).mockResolvedValue([])
    vi.mocked(plannedStays).mockResolvedValue([])
    vi.mocked(previewRename).mockResolvedValue(
      plan({
        songs: 18000,
        renamed: 6000,
        folders: 1200,
        moveCount: 19000,
        stayCount: 300,
        reasons: [{ reason: 'missing', count: 300 }],
      }),
    )
    await open()
    for (const count of ['12,000', '6,000', '1,000', '300']) expect(text()).toContain(count)
    expect(shows('X/A.mp3')).toBe(true)

    await click(t('tagging.rename.showAll', { n: '19,000' }))
    expect(plannedMoves).toHaveBeenCalledWith('l1', 0, expect.any(Number))
    expect(button(confirmText(19000).replace('19000', '19,000'))).toBeDefined()

    await click(t('tagging.rename.overview'))
    await click(t('tagging.rename.show'))
    expect(plannedStays).toHaveBeenCalledWith('l1', 'missing', 0, expect.any(Number))
  })

  it('says once why files stay, and leads to joining the editions', async () => {
    vi.mocked(plannedStays).mockResolvedValue([])
    const reasons = [{ reason: 'album' as const, count: 2 }]
    for (const editions of [false, true]) {
      vi.mocked(previewRename).mockResolvedValue(plan({ stayCount: 2, reasons, editions }))
      await open()
      await click(t('tagging.rename.show'))
      expect(text()).toContain(t('tagging.rename.about.album'))
      expect(text().includes(t('tagging.rename.editionsHint'))).toBe(editions)
    }
  })

  describe('cancelled while the library still checks', () => {
    const isOpen = () => (wrapper.vm as unknown as { open: boolean }).open
    let answer: { resolve: (v: unknown) => void; reject: (e: unknown) => void }
    let started: () => void
    let signal: AbortSignal

    beforeEach(async () => {
      rename.mockImplementation(
        (_request: unknown, onStart: () => void, options: { signal: AbortSignal; key: number }) =>
          new Promise((resolve, reject) => {
            answer = { resolve, reject }
            started = onStart
            signal = options.signal
          }),
      )
      await open()
      await click(confirmText())
      await click(t('common.cancel'))
    })

    it('stops it, and closes once that is certain', async () => {
      expect(signal.aborted).toBe(true)
      expect(isOpen()).toBe(true)
      answer.reject(new ConnectApiError('x', { detail: 'cancelled' }))
      await flushPromises()
      expect(isOpen()).toBe(false)
    })

    it('shows the renaming when it was too late', async () => {
      started()
      await flushPromises()
      expect(isOpen()).toBe(true)
      expect(button(t('common.close'))).toBeDefined()
      expect(button(t('common.cancel'))).toBeUndefined()
    })
  })

  describe('closed while the renaming waits for its turn', () => {
    let signal: AbortSignal
    let key: number
    let refuse: (error: unknown) => void
    let toasts: Toast[]

    beforeEach(async () => {
      toasts = []
      emitter.on('toast', (toast) => toasts.push(toast as Toast))
      rename.mockImplementation(
        (_request: unknown, _started: () => void, options: { signal: AbortSignal; key: number }) =>
          new Promise((_resolve, reject) => {
            signal = options.signal
            key = options.key
            refuse = reject
          }),
      )
      await open()
      await click(confirmText())
      const waiting = { for: 'scan', done: 0, total: 0, ahead: 0 } as const
      useTurnsStore().actions = [{ key, name: 'Album', waiting, stopping: false }]
      await flushPromises()
      expect(text()).toContain(t('turns.for.scan'))
      await click(t('common.close'))
    })

    it('lets it go on, and offers another look when it could not', async () => {
      expect((wrapper.vm as unknown as { open: boolean }).open).toBe(false)
      expect(signal.aborted).toBe(false)
      refuse(new ConnectApiError('x', { detail: 'changed' }))
      await flushPromises()
      expect(toasts).toHaveLength(1)
      toasts[0]!.action!.onClick()
      await flushPromises()
      expect((wrapper.vm as unknown as { open: boolean }).open).toBe(true)
      expect(previewRename).toHaveBeenCalledTimes(2)
    })

    it('does not call it failed when the answer was lost', async () => {
      refuse(new ConnectApiError('x', '<html>', 504))
      await flushPromises()
      expect(toasts[0]).toMatchObject({ title: 'Album', message: t('tagging.rename.lost') })
    })

    it('says nothing when it was called off', async () => {
      refuse(new ConnectApiError('x', { detail: 'cancelled' }))
      await flushPromises()
      expect(toasts).toEqual([])
    })
  })

  it('does not call it failed when the answer was lost', async () => {
    rename.mockRejectedValue(new ConnectApiError('x', '<html>', 504))
    await open()
    await click(confirmText())
    expect(text()).toContain(t('tagging.rename.lost'))
    expect(button(t('tagging.rename.checkAgain'))).toBeDefined()
  })

  it('offers to check again when the library no longer has the list', async () => {
    vi.mocked(previewRename).mockResolvedValue(plan({ moveCount: 60 }))
    vi.mocked(plannedMoves).mockRejectedValue(new ConnectApiError('x', { detail: 'changed' }))
    await open()
    await click(t('tagging.rename.showAll', { n: '60' }))
    expect(text()).toContain(t('tagging.rename.notKept'))
    expect(button(t('tagging.rename.checkAgain'))).toBeDefined()
  })
})
