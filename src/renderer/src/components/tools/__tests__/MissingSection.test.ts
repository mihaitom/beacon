// The tools page's missing files: what is listed, what a removal asks the
// library for, and that all of them go only once confirmed.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import type { AppEvents } from '@/types/events'
import MissingSection from '../MissingSection.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  listLibraries,
  listMissing,
  listSuccessors,
  removeAllMissing,
  removeMissing,
  type MissingHeld,
  type MissingList,
  type MissingSong,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listLibraries: vi.fn(),
  listMissing: vi.fn(),
  listSuccessors: vi.fn(),
  takeOverMissing: vi.fn(),
  removeMissing: vi.fn(),
  removeAllMissing: vi.fn(),
}))

const NOTHING_HELD: MissingHeld = { favourites: 0, ratings: 0, plays: 0, playlists: 0 }

function listing(
  total: number,
  waiting: number,
  songs: MissingSong[],
  removable: MissingHeld = NOTHING_HELD,
): MissingList {
  return { total, waiting, removable, songs, state: `s${total}` }
}

function library(id: number, name: string): OwnLibrary {
  return { id, name, folder: name, songs: 1, read: true, unavailable: false, users: [] }
}

const vuetify = createVuetify({ components, directives })

function song(id: string, change: Partial<MissingSong> = {}): MissingSong {
  return {
    id,
    path: `A/${id}.flac`,
    title: `Title ${id}`,
    artist: 'Artist',
    album: 'Album',
    libraryId: 1,
    library: 'Music',
    size: 30_000_000,
    missingSince: 1_700_000_000,
    waiting: false,
    ...NOTHING_HELD,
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
  const wrapper = mount(MissingSection, {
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

type Mounted = ReturnType<typeof mountIt>

const rows = (wrapper: Mounted) => wrapper.findAll('[data-list-row]')
const detail = (wrapper: Mounted) => wrapper.find('.gone-song')

/** Of the song whose details are shown, the first one unless another was opened. */
function removeButton(wrapper: Mounted): DOMWrapper<Element> {
  return wrapper.findAll('.gone-song button').find((b) => b.text() === 'Remove for good')!
}

function bodyButton(text: string): HTMLButtonElement {
  const found = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!found) throw new Error(`no button "${text}"`)
  return found
}

describe('MissingSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    said.length = 0
    emitter.on('toast', hear)
    vi.mocked(listMissing)
      .mockReset()
      .mockResolvedValue(listing(2, 1, [song('a'), song('b', { waiting: true })]))
    vi.mocked(removeMissing).mockReset().mockResolvedValue({ removed: 1, waiting: 0 })
    vi.mocked(removeAllMissing).mockReset().mockResolvedValue({ removed: 1, waiting: 1 })
    vi.mocked(listLibraries)
      .mockReset()
      .mockResolvedValue([library(1, 'Music')])
    vi.mocked(listSuccessors).mockReset().mockResolvedValue({ songs: [] })
  })

  afterEach(() => {
    emitter.off('toast', hear)
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
  })

  it('tells the page how many are missing', async () => {
    vi.mocked(listMissing).mockResolvedValue(listing(3, 0, [song('a')]))
    const wrapper = mountIt()
    await flushPromises()
    expect(wrapper.emitted('count')?.at(-1)).toEqual([3])
  })

  it('says when nothing is missing', async () => {
    vi.mocked(listMissing).mockResolvedValue(listing(0, 0, []))
    const wrapper = mountIt()
    await flushPromises()
    expect(wrapper.text()).toContain('No file is missing')
    expect(wrapper.findAll('button')).toHaveLength(0)
  })

  it('removes one song by its id and lists again', async () => {
    const wrapper = mountIt()
    await flushPromises()
    await removeButton(wrapper).trigger('click')
    await flushPromises()
    expect(removeMissing).toHaveBeenCalledWith(['a'], expect.anything())
    expect(listMissing).toHaveBeenCalledTimes(2)
    expect(said).toEqual(['One song removed.'])
  })

  it('keeps a song with plays still to send from being removed', async () => {
    const wrapper = mountIt()
    await flushPromises()
    const waiting = rows(wrapper)[1]!
    expect(waiting.text()).toContain('Plays not sent on yet')
    await waiting.trigger('click')
    expect(detail(wrapper).text()).toContain('Title b')
    expect(removeButton(wrapper).attributes('disabled')).toBeDefined()
  })

  it('removes all only once confirmed', async () => {
    const wrapper = mountIt()
    await flushPromises()
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Remove all')!
      .trigger('click')
    await flushPromises()
    expect(removeAllMissing).not.toHaveBeenCalled()
    bodyButton('Cancel').click()
    await flushPromises()
    expect(removeAllMissing).not.toHaveBeenCalled()

    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Remove all')!
      .trigger('click')
    await flushPromises()
    const confirm = [...document.body.querySelectorAll('.v-overlay button')].find(
      (b) => b.textContent?.trim() === 'Remove all',
    ) as HTMLButtonElement
    confirm.click()
    await flushPromises()
    expect(removeAllMissing).toHaveBeenCalledOnce()
    // Counted without the waiting one, which the dialog says stays.
    expect(document.body.textContent).toContain('The missing song is forgotten for good')
    expect(document.body.textContent).toContain('One song waits for its plays')
    expect(wrapper.findComponent({ name: 'VDialog' }).props('modelValue')).toBe(false)
    expect(said.at(-1)).toContain('Not yet, their plays still to be sent on: 1')
  })

  it('removes nothing but what the list showed, and shows it anew', async () => {
    vi.mocked(removeAllMissing).mockRejectedValue(
      new ConnectApiError('x', { detail: 'list_changed' }),
    )
    const wrapper = mountIt()
    await flushPromises()
    const removeAll = () => wrapper.findAll('button').find((b) => b.text() === 'Remove all')!
    await removeAll().trigger('click')
    await flushPromises()
    vi.mocked(listMissing).mockResolvedValue(listing(3, 0, [song('a'), song('b'), song('c')]))
    const confirm = [...document.body.querySelectorAll('.v-overlay button')].find(
      (b) => b.textContent?.trim() === 'Remove all',
    ) as HTMLButtonElement
    confirm.click()
    await flushPromises()
    expect(removeAllMissing).toHaveBeenCalledWith(0, 's2', expect.anything())
    expect(said).toEqual([expect.stringContaining('Nothing was removed')])
    expect(rows(wrapper)).toHaveLength(3)
  })

  it('says nothing when it was called off', async () => {
    vi.mocked(removeMissing).mockRejectedValue(new ConnectApiError('x', { detail: 'cancelled' }))
    const wrapper = mountIt()
    await flushPromises()
    await removeButton(wrapper).trigger('click')
    await flushPromises()
    expect(said).toEqual([])
  })

  it('loads the next page after the ones there, not while removing', async () => {
    vi.mocked(listMissing).mockResolvedValue(listing(3, 0, [song('a'), song('b')]))
    const wrapper = mountIt()
    await flushPromises()
    const more = () => wrapper.findComponent({ name: 'InfiniteScrollTrigger' })
    let finish: (value: { removed: number; waiting: number }) => void = () => {}
    vi.mocked(removeMissing).mockReturnValue(new Promise((resolve) => (finish = resolve)))
    await removeButton(wrapper).trigger('click')
    expect(more().props('disabled')).toBe(true)
    finish({ removed: 0, waiting: 0 })
    await flushPromises()

    vi.mocked(listMissing)
      .mockReset()
      .mockResolvedValue(listing(3, 0, [song('c')]))
    expect(more().props('disabled')).toBe(false)
    more().vm.$emit('trigger')
    await flushPromises()
    expect(listMissing).toHaveBeenLastCalledWith(2, 0)
    expect(rows(wrapper)).toHaveLength(3)
    expect(more().props('disabled')).toBe(true)
  })

  it('goes on to the song after a removed one, however far down the list', async () => {
    const all = ['a', 'b', 'c', 'd'].map((id) => song(id))
    vi.mocked(listMissing).mockImplementation(async (offset = 0) =>
      listing(all.length, 0, all.slice(offset, offset + 2)),
    )
    const wrapper = mountIt()
    await flushPromises()
    wrapper.findComponent({ name: 'InfiniteScrollTrigger' }).vm.$emit('trigger')
    await flushPromises()
    await rows(wrapper)[2]!.trigger('click')
    vi.mocked(removeMissing).mockImplementation(async () => {
      all.splice(2, 1)
      return { removed: 1, waiting: 0 }
    })
    await removeButton(wrapper).trigger('click')
    await flushPromises()
    expect(removeMissing).toHaveBeenCalledWith(['c'], expect.anything())
    expect(detail(wrapper).text()).toContain('Title d')
  })

  it('shows the whole path beside the list', async () => {
    const wrapper = mountIt()
    await flushPromises()
    expect(detail(wrapper).text()).toContain('A/a.flac')
  })

  it('says why a removal failed', async () => {
    vi.mocked(removeMissing).mockRejectedValue(new Error('offline'))
    const wrapper = mountIt()
    await flushPromises()
    await removeButton(wrapper).trigger('click')
    await flushPromises()
    expect(said).toEqual(['Removing failed: Error: offline'])
  })

  it('says what hangs on a song and what removing all takes along', async () => {
    vi.mocked(listMissing).mockResolvedValue(
      listing(1, 0, [song('a', { favourites: 2, plays: 14 })], {
        ...NOTHING_HELD,
        favourites: 2,
        plays: 14,
      }),
    )
    const wrapper = mountIt()
    await flushPromises()
    expect(detail(wrapper).text()).toContain('2 favourites · 14 plays')
    // Which library only matters where there are several.
    expect(detail(wrapper).text()).not.toContain('Music')
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Remove all')!
      .trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('This takes along: 2 favourites · 14 plays.')
  })

  it('lists and removes one library when there are several', async () => {
    vi.mocked(listLibraries).mockResolvedValue([library(1, 'Music'), library(2, 'Import')])
    const wrapper = mountIt()
    await flushPromises()
    wrapper.findComponent({ name: 'VSelect' }).vm.$emit('update:modelValue', 2)
    await flushPromises()
    expect(listMissing).toHaveBeenLastCalledWith(0, 2)
    expect(detail(wrapper).text()).toContain('Music')
    await wrapper
      .findAll('button')
      .find((b) => b.text() === 'Remove all')!
      .trigger('click')
    await flushPromises()
    ;(
      [...document.body.querySelectorAll('.v-overlay button')].find(
        (b) => b.textContent?.trim() === 'Remove all',
      ) as HTMLButtonElement
    ).click()
    await flushPromises()
    expect(removeAllMissing).toHaveBeenCalledWith(2, expect.any(String), expect.anything())
  })

  it('offers no library filter with one library', async () => {
    const wrapper = mountIt()
    await flushPromises()
    expect(wrapper.findComponent({ name: 'VSelect' }).exists()).toBe(false)
  })

  it('asks for a new file for the song picked', async () => {
    const wrapper = mountIt()
    await flushPromises()
    await wrapper
      .findAll('.gone-song button')
      .find((b) => b.text() === 'Assign a new file')!
      .trigger('click')
    await flushPromises()
    expect(listSuccessors).toHaveBeenCalledWith('a', '')
  })

  it('shows the library picked last, whichever answer comes last', async () => {
    vi.mocked(listLibraries).mockResolvedValue([library(1, 'Music'), library(2, 'Import')])
    const wrapper = mountIt()
    await flushPromises()
    let slow: (list: MissingList) => void = () => {}
    vi.mocked(listMissing)
      .mockReturnValueOnce(new Promise((resolve) => (slow = resolve)))
      .mockResolvedValueOnce(listing(1, 0, [song('import')]))
    const select = wrapper.findComponent({ name: 'VSelect' })
    select.vm.$emit('update:modelValue', 1)
    await flushPromises()
    select.vm.$emit('update:modelValue', 2)
    await flushPromises()
    slow(listing(1, 0, [song('music')]))
    await flushPromises()
    expect(detail(wrapper).text()).toContain('Title import')
  })
})
