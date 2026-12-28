// The tools page's deleted songs: when each goes, putting one back, and
// emptying the trash only once confirmed.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import type { AppEvents } from '@/types/events'
import DeletedSection from '../DeletedSection.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  emptyTrash,
  listDeleted,
  restoreDeleted,
  type DeletedSong,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listDeleted: vi.fn(),
  restoreDeleted: vi.fn(),
  emptyTrash: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

function song(id: string, change: Partial<DeletedSong> = {}): DeletedSong {
  return {
    id,
    path: `A/${id}.flac`,
    title: `Title ${id}`,
    artist: 'Artist',
    album: 'Album',
    libraryId: 1,
    library: 'Music',
    size: 1,
    deletedAt: 1_700_000_000,
    goesAt: 1_702_592_000,
    waiting: false,
    fileGone: false,
    duplicate: false,
    favourites: 0,
    ratings: 0,
    plays: 0,
    playlists: 0,
    ...change,
  }
}

/** What the toasts said, the last one last. */
const said: string[] = []
const hear = (toast: AppEvents['toast']) => {
  if (!Array.isArray(toast)) said.push(toast.message)
}

const mounted: { unmount(): void }[] = []

function mountIt() {
  const wrapper = mount(DeletedSection, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      stubs: {
        InfiniteScrollTrigger: {
          name: 'InfiniteScrollTrigger',
          template: '<div />',
          props: ['disabled'],
          emits: ['trigger'],
        },
      },
    },
  })
  mounted.push(wrapper)
  return wrapper
}

function buttonIn(root: ParentNode, text: string): HTMLButtonElement {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!found) throw new Error(`no button "${text}"`)
  return found
}

describe('DeletedSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    said.length = 0
    emitter.on('toast', hear)
    vi.mocked(listDeleted)
      .mockReset()
      .mockResolvedValue({ total: 2, songs: [song('a'), song('b')] })
    vi.mocked(restoreDeleted).mockReset().mockResolvedValue({ restored: true })
    vi.mocked(emptyTrash)
      .mockReset()
      .mockResolvedValue({ files: 3, songs: 2, waiting: 0, outOfReach: 0 })
  })

  afterEach(() => {
    emitter.off('toast', hear)
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
  })

  it('tells the page how many there are and when each goes', async () => {
    const wrapper = mountIt()
    await flushPromises()
    expect(wrapper.emitted('count')?.at(-1)).toEqual([2])
    const goes = new Date(1_702_592_000 * 1000).toLocaleDateString('en')
    expect(document.body.textContent).toContain(`gone for good on ${goes}`)
  })

  it('puts a song back and lists again', async () => {
    mountIt()
    await flushPromises()
    buttonIn(document.body.querySelector('.gone-song')!, 'Put back').click()
    await flushPromises()
    expect(restoreDeleted).toHaveBeenCalledWith('a', expect.anything())
    expect(listDeleted).toHaveBeenCalledTimes(2)
    expect(said).toEqual(['Title a is back.'])
  })

  it('puts back the song that was clicked', async () => {
    const wrapper = mountIt()
    await flushPromises()
    await wrapper.findAll('[data-list-row]')[1]!.trigger('click')
    buttonIn(document.body.querySelector('.gone-song')!, 'Put back').click()
    await flushPromises()
    expect(restoreDeleted).toHaveBeenCalledWith('b', expect.anything())
  })

  it('goes on to the song after one put back, however far down the list', async () => {
    const all = ['a', 'b', 'c', 'd'].map((id) => song(id))
    vi.mocked(listDeleted).mockImplementation(async (offset = 0) => ({
      total: all.length,
      songs: all.slice(offset, offset + 2),
    }))
    const wrapper = mountIt()
    await flushPromises()
    wrapper.findComponent({ name: 'InfiniteScrollTrigger' }).vm.$emit('trigger')
    await flushPromises()
    await wrapper.findAll('[data-list-row]')[2]!.trigger('click')
    vi.mocked(restoreDeleted).mockImplementation(async () => {
      all.splice(2, 1)
      return { restored: true }
    })
    buttonIn(document.body.querySelector('.gone-song')!, 'Put back').click()
    await flushPromises()
    expect(wrapper.find('.gone-song').text()).toContain('Title d')
  })

  it('says a new file stands where the old one was', async () => {
    vi.mocked(restoreDeleted).mockRejectedValue(
      new ConnectApiError('occupied', { detail: 'occupied' }),
    )
    mountIt()
    await flushPromises()
    buttonIn(document.body.querySelector('.gone-song')!, 'Put back').click()
    await flushPromises()
    expect(said.at(-1)).toContain('A new file is at its old place.')
  })

  it('empties the trash only once confirmed', async () => {
    const wrapper = mountIt()
    await flushPromises()
    buttonIn(wrapper.element, 'Empty the trash now').click()
    await flushPromises()
    expect(emptyTrash).not.toHaveBeenCalled()
    buttonIn(document.querySelector('.v-overlay')!, 'Empty the trash now').click()
    await flushPromises()
    expect(emptyTrash).toHaveBeenCalledOnce()
    expect(said).toEqual(['3 files deleted for good.'])
  })

  it('cannot put back a song whose file went for good', async () => {
    vi.mocked(listDeleted).mockResolvedValue({ total: 1, songs: [song('a', { fileGone: true })] })
    mountIt()
    await flushPromises()
    expect(document.body.textContent).toContain('Its file is deleted for good')
    const button = buttonIn(document.body.querySelector('.gone-song')!, 'Put back')
    expect(button.disabled).toBe(true)
  })

  it('does not promise the favourites of a copy too many back', async () => {
    const songs = [song('a', { duplicate: true })]
    vi.mocked(listDeleted).mockResolvedValue({ total: 1, songs })
    mountIt()
    await flushPromises()
    expect(document.body.textContent).toContain('favourites and plays stay with the one kept')
  })

  it('lists again when songs were deleted elsewhere', async () => {
    mountIt()
    await flushPromises()
    emitter.emit('songsDeleted', { songs: ['x'], albums: [] })
    await flushPromises()
    expect(listDeleted).toHaveBeenCalledTimes(2)
  })

  it('says what was kept because its library is out of reach', async () => {
    vi.mocked(emptyTrash).mockResolvedValue({ files: 1, songs: 1, waiting: 0, outOfReach: 2 })
    const wrapper = mountIt()
    await flushPromises()
    buttonIn(wrapper.element, 'Empty the trash now').click()
    await flushPromises()
    buttonIn(document.querySelector('.v-overlay')!, 'Empty the trash now').click()
    await flushPromises()
    expect(said.at(-1)).toContain("2 files were kept: their library's folder is empty.")
  })
})
