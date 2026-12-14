// The tools page's missing files: what is listed, what a removal asks the
// library for, and that all of them go only once confirmed.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import MissingSection from '../MissingSection.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  listMissing,
  removeAllMissing,
  removeMissing,
  type MissingSong,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listMissing: vi.fn(),
  removeMissing: vi.fn(),
  removeAllMissing: vi.fn(),
}))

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
    missingSince: 1_700_000_000,
    waiting: false,
    ...change,
  }
}

const mounted: { unmount(): void }[] = []

function mountIt() {
  const wrapper = mount(MissingSection, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  mounted.push(wrapper)
  return wrapper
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
    vi.mocked(listMissing)
      .mockReset()
      .mockResolvedValue({ total: 2, waiting: 1, songs: [song('a'), song('b', { waiting: true })] })
    vi.mocked(removeMissing).mockReset().mockResolvedValue({ removed: 1, waiting: 0 })
    vi.mocked(removeAllMissing).mockReset().mockResolvedValue({ removed: 1, waiting: 1 })
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
  })

  it('tells the page how many are missing', async () => {
    vi.mocked(listMissing).mockResolvedValue({ total: 3, waiting: 0, songs: [song('a')] })
    const wrapper = mountIt()
    await flushPromises()
    expect(wrapper.emitted('count')?.at(-1)).toEqual([3])
  })

  it('says when nothing is missing', async () => {
    vi.mocked(listMissing).mockResolvedValue({ total: 0, waiting: 0, songs: [] })
    const wrapper = mountIt()
    await flushPromises()
    expect(wrapper.text()).toContain('No missing files.')
    expect(wrapper.findAll('button')).toHaveLength(0)
  })

  it('removes one song by its id and lists again', async () => {
    const wrapper = mountIt()
    await flushPromises()
    const rows = wrapper.findAll('li')
    await rows[0]!.find('button').trigger('click')
    await flushPromises()
    expect(removeMissing).toHaveBeenCalledWith(['a'])
    expect(listMissing).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('One song removed.')
  })

  it('keeps a song with plays still to send from being removed', async () => {
    const wrapper = mountIt()
    await flushPromises()
    const waiting = wrapper.findAll('li')[1]!
    expect(waiting.text()).toContain('Plays not sent on yet')
    expect(waiting.find('button').attributes('disabled')).toBeDefined()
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
    expect(wrapper.text()).toContain('Not yet, their plays still to be sent on: 1')
  })

  it('says a scan is in the way', async () => {
    vi.mocked(removeMissing).mockRejectedValue(new ConnectApiError('busy', { detail: 'busy' }))
    const wrapper = mountIt()
    await flushPromises()
    await wrapper.findAll('li')[0]!.find('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('A scan is running or a duplicate is being moved.')
  })

  it('loads the next page after the ones there, not while removing', async () => {
    vi.mocked(listMissing).mockResolvedValue({
      total: 3,
      waiting: 0,
      songs: [song('a'), song('b')],
    })
    const wrapper = mountIt()
    await flushPromises()
    const more = () => wrapper.findAll('button').find((b) => b.text() === 'Load more')
    let finish: (value: { removed: number; waiting: number }) => void = () => {}
    vi.mocked(removeMissing).mockReturnValue(new Promise((resolve) => (finish = resolve)))
    await wrapper.findAll('li')[0]!.find('button').trigger('click')
    expect(more()!.attributes('disabled')).toBeDefined()
    finish({ removed: 0, waiting: 0 })
    await flushPromises()

    vi.mocked(listMissing)
      .mockReset()
      .mockResolvedValue({ total: 3, waiting: 0, songs: [song('c')] })
    await more()!.trigger('click')
    await flushPromises()
    expect(listMissing).toHaveBeenLastCalledWith(2)
    expect(wrapper.findAll('li').map((li) => li.text())).toHaveLength(3)
    expect(more()).toBeUndefined()
  })

  it('says why a removal failed', async () => {
    vi.mocked(removeMissing).mockRejectedValue(new Error('offline'))
    const wrapper = mountIt()
    await flushPromises()
    await wrapper.findAll('li')[0]!.find('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Removing failed: Error: offline')
  })
})
