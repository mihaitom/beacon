// Picking a missing song's new file: the likeliest suggested first, words
// searching instead, and what a takeover asks the library for.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import MissingSuccessorDialog from '../MissingSuccessorDialog.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  listSuccessors,
  takeOverMissing,
  type MissingSong,
  type Successor,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listSuccessors: vi.fn(),
  takeOverMissing: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

const MISSING: MissingSong = {
  id: 'gone',
  path: 'A/Song.mp3',
  title: 'Song',
  artist: 'Artist',
  album: 'Album',
  libraryId: 1,
  library: 'Music',
  size: 1,
  missingSince: 1_700_000_000,
  waiting: false,
  favourites: 1,
  ratings: 0,
  plays: 3,
  playlists: 0,
}

function successor(id: string, change: Partial<Successor> = {}): Successor {
  return {
    id,
    libraryId: 1,
    library: 'Music',
    path: `B/${id}.flac`,
    suffix: 'flac',
    bitrate: 900,
    sampleRate: 44100,
    bitDepth: 16,
    size: 30_000_000,
    duration: 200,
    title: 'Song',
    artist: 'Artist',
    album: 'Album',
    albumId: 'al',
    favourites: 0,
    ratings: 0,
    plays: 0,
    playlists: 0,
    reason: 'tags',
    losingReach: [],
    ...change,
  }
}

const mounted: { unmount(): void }[] = []

function mountIt() {
  const wrapper = mount(MissingSuccessorDialog, {
    props: { song: MISSING },
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  mounted.push(wrapper)
  return wrapper
}

function picked(): string | undefined {
  return (document.body.querySelector('input[type="radio"]:checked') as HTMLInputElement | null)
    ?.value
}

function takeButton(): HTMLButtonElement {
  return [...document.body.querySelectorAll('.v-overlay button')].find(
    (b) => b.textContent?.trim() === 'Assign',
  ) as HTMLButtonElement
}

describe('MissingSuccessorDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(listSuccessors)
      .mockReset()
      .mockResolvedValue({ songs: [successor('best'), successor('next')] })
    vi.mocked(takeOverMissing)
      .mockReset()
      .mockResolvedValue({ kept: successor('best'), moved: ['gone'] })
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
    vi.useRealTimers()
  })

  it('opens with the suggestions, the likeliest picked, and takes it over', async () => {
    const wrapper = mountIt()
    await flushPromises()
    expect(listSuccessors).toHaveBeenCalledWith('gone', '')
    expect(picked()).toBe('best')
    expect(document.body.textContent).toContain('Probably this file')
    takeButton().click()
    await flushPromises()
    expect(takeOverMissing).toHaveBeenCalledWith('gone', 'best', expect.anything())
    expect(wrapper.emitted('taken')?.[0]).toEqual([successor('best'), 'gone'])
  })

  it('picks nothing by itself among songs found by words', async () => {
    vi.useFakeTimers()
    mountIt()
    await flushPromises()
    vi.mocked(listSuccessors).mockResolvedValue({
      songs: [successor('found', { reason: '' })],
    })
    const field = document.body.querySelector('.v-overlay input[type="text"]') as HTMLInputElement
    field.value = 'some words'
    field.dispatchEvent(new Event('input'))
    await vi.advanceTimersByTimeAsync(400)
    await flushPromises()
    expect(listSuccessors).toHaveBeenLastCalledWith('gone', 'some words')
    expect(picked()).toBeUndefined()
    expect(takeButton().disabled).toBe(true)
  })

  it('names the accounts the new file is out of reach for', async () => {
    vi.mocked(listSuccessors).mockResolvedValue({
      songs: [successor('elsewhere', { losingReach: ['anna', 'ben'] })],
    })
    mountIt()
    await flushPromises()
    expect(document.body.textContent).toContain('Not visible to anna, ben')
  })

  it('can be closed while it waits, and says elsewhere what became of it', async () => {
    let refuse: (error: unknown) => void
    vi.mocked(takeOverMissing).mockImplementation((_song, _successor, turn) => {
      turn.onWaiting({ for: 'scan', done: 0, total: 0, ahead: 0 })
      return new Promise((_, reject) => (refuse = reject))
    })
    const toasts: unknown[] = []
    const hear = (toast: unknown) => toasts.push(toast)
    emitter.on('toast', hear)
    const wrapper = mountIt()
    await flushPromises()
    takeButton().click()
    await flushPromises()
    expect(document.body.textContent).toContain(i18n.global.t('turns.for.scan'))
    wrapper.findComponent({ name: 'VDialog' }).vm.$emit('update:modelValue', false)
    expect(wrapper.emitted('close')).toHaveLength(1)
    await wrapper.setProps({ song: null })
    refuse!(new ConnectApiError('gone', { detail: 'successor_gone' }))
    await flushPromises()
    expect(toasts).toEqual([
      ['error', 'Artist – Song', i18n.global.t('tools.missing.successorGone')],
    ])
    emitter.off('toast', hear)
  })

  it('asks again when the song picked went meanwhile', async () => {
    vi.mocked(takeOverMissing).mockRejectedValue(
      new ConnectApiError('gone', { detail: 'successor_gone' }),
    )
    const wrapper = mountIt()
    await flushPromises()
    takeButton().click()
    await flushPromises()
    expect(document.body.textContent).toContain('The song picked is no longer there.')
    expect(listSuccessors).toHaveBeenCalledTimes(2)
    expect(wrapper.emitted('taken')).toBeUndefined()
  })

  it('gives up when the missing song itself is gone', async () => {
    vi.mocked(takeOverMissing).mockRejectedValue(
      new ConnectApiError('gone', { detail: 'not_found' }),
    )
    const wrapper = mountIt()
    await flushPromises()
    takeButton().click()
    await flushPromises()
    expect(wrapper.emitted('gone')).toHaveLength(1)
  })

  it('keeps nothing picked when a new list fails to load', async () => {
    const wrapper = mountIt()
    await flushPromises()
    expect(picked()).toBe('best')
    vi.mocked(listSuccessors).mockRejectedValue(new Error('offline'))
    await (wrapper.vm as unknown as { load(): Promise<void> }).load()
    await flushPromises()
    expect(takeButton().disabled).toBe(true)
  })

  it('asks once for another song, without a search behind it', async () => {
    vi.useFakeTimers()
    const wrapper = mountIt()
    await flushPromises()
    const field = document.body.querySelector('.v-overlay input[type="text"]') as HTMLInputElement
    field.value = 'words'
    field.dispatchEvent(new Event('input'))
    await vi.advanceTimersByTimeAsync(400)
    vi.mocked(listSuccessors).mockClear()
    await wrapper.setProps({ song: { ...MISSING, id: 'other' } })
    await vi.advanceTimersByTimeAsync(400)
    await flushPromises()
    expect(listSuccessors).toHaveBeenCalledOnce()
    expect(listSuccessors).toHaveBeenCalledWith('other', '')
    expect(picked()).toBe('best')
  })
})
