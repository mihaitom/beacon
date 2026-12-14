// Deleting songs: nothing moves before it is confirmed, a read-only library
// cannot be asked, and a refusal is said in words.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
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
    expect(deleteSongs).toHaveBeenCalledWith({ songs: ['a', 'b'], albums: undefined })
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

  it('says a scan is in the way and stays open', async () => {
    vi.mocked(deleteSongs).mockRejectedValue(new ConnectApiError('busy', { detail: 'busy' }))
    const wrapper = await ask({ songs: ['a'], name: 'Song' })
    button('Delete')!.click()
    await flushPromises()
    expect(document.body.textContent).toContain('a duplicate search or another decision')
    expect(wrapper.findComponent({ name: 'VDialog' }).props('modelValue')).toBe(true)
    expect(reloadAfterScan).not.toHaveBeenCalled()
  })
})
