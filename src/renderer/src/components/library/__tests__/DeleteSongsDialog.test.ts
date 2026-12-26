// Deleting songs: nothing moves before it is confirmed, a read-only library
// cannot be asked, and a refusal is said in words.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useTurnsStore } from '@/stores/turns'
import { emitter } from '@/emitter'
import DeleteSongsDialog from '../DeleteSongsDialog.vue'
import type { AppEvents } from '@/types/events'
import { ConnectApiError } from '@/services/connect/http'
import { deleteSongs, previewDelete, type DeletePreview } from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  previewDelete: vi.fn(),
  deleteSongs: vi.fn(),
}))

const reloadAfterScan = vi.fn()
vi.mock('@/stores/library', () => ({ useLibraryStore: () => ({ reloadAfterScan }) }))

const vuetify = createVuetify({ components, directives })

function preview(change: Partial<DeletePreview> = {}): DeletePreview {
  return {
    songs: 2,
    held: { favourites: 1, ratings: 0, plays: 3, playlists: 0 },
    readOnly: [],
    keptDays: 30,
    state: 's1',
    ...change,
  }
}

function button(text: string): HTMLButtonElement | undefined {
  return [...document.body.querySelectorAll<HTMLButtonElement>('.v-overlay button')].find(
    (b) => b.textContent?.trim() === text,
  )
}

const mounted: { unmount(): void }[] = []

async function ask(request: AppEvents['deleteSongs']) {
  const wrapper = mount(DeleteSongsDialog, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  mounted.push(wrapper)
  emitter.emit('deleteSongs', request)
  await flushPromises()
  return wrapper
}

describe('DeleteSongsDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(previewDelete).mockReset().mockResolvedValue(preview())
    vi.mocked(deleteSongs).mockReset().mockResolvedValue({ songs: 2, files: 3 })
    reloadAfterScan.mockReset()
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
  })

  it('says what hangs on the songs before anything is deleted', async () => {
    await ask({ albums: ['al'], name: 'Album' })
    expect(previewDelete).toHaveBeenCalledWith({ songs: undefined, albums: ['al'] })
    expect(document.body.textContent).toContain('Delete Album?')
    expect(document.body.textContent).toContain('1 favourite')
    expect(document.body.textContent).toContain('3 plays')
    expect(deleteSongs).not.toHaveBeenCalled()
  })

  it('deletes once confirmed and brings the lists up to date', async () => {
    const deleted = vi.fn()
    emitter.on('songsDeleted', deleted)
    const wrapper = await ask({ songs: ['a', 'b'] })
    expect(document.body.textContent).toContain('Delete 2 songs?')
    button('Delete')!.click()
    await flushPromises()
    expect(deleteSongs).toHaveBeenCalledWith(
      { songs: ['a', 'b'], albums: undefined, state: 's1' },
      expect.anything(),
    )
    expect(reloadAfterScan).toHaveBeenCalledOnce()
    expect(deleted).toHaveBeenCalledWith({ songs: ['a', 'b'], albums: [] })
    expect(wrapper.findComponent({ name: 'VDialog' }).props('modelValue')).toBe(false)
    emitter.off('songsDeleted', deleted)
  })

  it('cannot be confirmed for a read-only library', async () => {
    vi.mocked(previewDelete).mockResolvedValue(preview({ readOnly: ['Archive'] }))
    await ask({ songs: ['a'], name: 'Song' })
    expect(document.body.textContent).toContain('Archive')
    expect(button('Delete')!.disabled).toBe(true)
  })

  it('says why it was refused and stays open', async () => {
    vi.mocked(deleteSongs).mockRejectedValue(new ConnectApiError('x', { detail: 'read_only' }))
    const wrapper = await ask({ songs: ['a'], name: 'Song' })
    button('Delete')!.click()
    await flushPromises()
    expect(document.body.textContent).toContain(i18n.global.t('library.delete.refused.read_only'))
    expect(wrapper.findComponent({ name: 'VDialog' }).props('modelValue')).toBe(true)
    expect(reloadAfterScan).not.toHaveBeenCalled()
  })

  it('asks again when the songs are others by now', async () => {
    const wrapper = await ask({ albums: ['al'], name: 'Album' })
    vi.mocked(previewDelete).mockResolvedValue(preview({ songs: 5, state: 's2' }))
    vi.mocked(deleteSongs).mockRejectedValueOnce(
      new ConnectApiError('x', { detail: 'list_changed' }),
    )
    button('Delete')!.click()
    await flushPromises()
    expect(wrapper.findComponent({ name: 'VDialog' }).props('modelValue')).toBe(true)
    expect(document.body.textContent).toContain('5 songs')
    button('Delete')!.click()
    await flushPromises()
    expect(vi.mocked(deleteSongs).mock.lastCall![0].state).toBe('s2')
  })

  describe('while it waits for a scan', () => {
    const toasts: unknown[] = []
    const hear = (toast: unknown) => toasts.push(toast)
    let end: {
      resolve: (done: { songs: number; files: number }) => void
      reject: (e: unknown) => void
    }

    beforeEach(() => {
      toasts.length = 0
      emitter.on('toast', hear)
      vi.mocked(deleteSongs).mockImplementation((_, turn) => {
        turn.onWaiting({ for: 'scan', done: 0, total: 0, ahead: 0 })
        return new Promise((resolve, reject) => (end = { resolve, reject }))
      })
    })
    afterEach(() => emitter.off('toast', hear))

    async function waiting() {
      const wrapper = await ask({ songs: ['a'], name: 'Song' })
      button('Delete')!.click()
      await flushPromises()
      return wrapper
    }
    const isOpen = (wrapper: Awaited<ReturnType<typeof ask>>) =>
      wrapper.findComponent({ name: 'VDialog' }).props('modelValue')

    it('says so, and goes on once closed', async () => {
      const wrapper = await waiting()
      expect(document.body.textContent).toContain(i18n.global.t('turns.for.scan'))
      button('Close')!.click()
      await flushPromises()
      expect(isOpen(wrapper)).toBe(false)
      expect(useTurnsStore().actions).toMatchObject([{ name: 'Song' }])
      end.resolve({ songs: 1, files: 1 })
      await flushPromises()
      expect(toasts).toEqual([expect.objectContaining({ level: 'success' })])
      expect(reloadAfterScan).toHaveBeenCalledOnce()
    })

    it('leaves the dialog alone that was opened for another song', async () => {
      const wrapper = await waiting()
      button('Close')!.click()
      emitter.emit('deleteSongs', { songs: ['b'], name: 'Other' })
      await flushPromises()
      expect(button('Delete')!.disabled).toBe(false)
      end.reject(new ConnectApiError('x', { detail: 'move_failed' }))
      await flushPromises()
      expect(isOpen(wrapper)).toBe(true)
      const why = i18n.global.t('library.delete.refused.move_failed')
      expect(document.body.textContent).not.toContain(why)
      expect(toasts).toEqual([['error', 'Song', why]])
    })

    it('can be asked for again when it was called off', async () => {
      await waiting()
      end.reject(new ConnectApiError('x', { detail: 'cancelled' }))
      await flushPromises()
      expect(toasts).toEqual([])
      expect(button('Delete')!.disabled).toBe(false)
    })

    it('does not call it failed when the answer was lost', async () => {
      await waiting()
      end.reject(new ConnectApiError('x', '<html>', 504))
      await flushPromises()
      expect(document.body.textContent).toContain(i18n.global.t('turns.noAnswer'))
    })
  })
})
