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
import { previewRename, type RenamePlan } from '@/services/connect/filePaths'
import { ConnectApiError } from '@/services/connect/http'
import { useTaggingStore } from '@/stores/tagging'
import RenameDialog from '../RenameDialog.vue'

vi.mock('@/services/connect/filePaths', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/filePaths')>()),
  previewRename: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function plan(more: Partial<RenamePlan> = {}): RenamePlan {
  return {
    token: 'p1',
    right: 0,
    songs: 1,
    moves: [{ from: 'in/a.mp3', to: 'X/A.mp3', song: true }],
    moveCount: 1,
    stays: [],
    stayCount: 0,
    ...more,
  }
}

let wrapper: VueWrapper
let rename: ReturnType<typeof vi.fn>
const text = (): string => document.body.textContent ?? ''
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
    expect(text()).toContain('in/a.mp3')
    expect(text()).toContain('X/A.mp3')
    expect(rename).not.toHaveBeenCalled()

    await click(confirmText())
    expect(rename.mock.calls[0]![0]).toEqual({ albums: ['al'], name: 'Album', token: 'p1' })
    expect((wrapper.vm as unknown as { open: boolean }).open).toBe(false)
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
    expect(text()).not.toContain('stale/one.mp3')
  })

  it('names what an earlier renaming left behind', async () => {
    vi.mocked(previewRename).mockResolvedValue(
      plan({ songs: 0, moves: [{ from: 'in/cover.jpg', to: 'X/cover.jpg', song: false }] }),
    )
    await open()
    expect(text()).toContain(t('tagging.rename.left', { n: 1 }, 1))
    expect(text()).not.toContain(t('tagging.rename.songs', { n: 0 }, 0))
  })
})
