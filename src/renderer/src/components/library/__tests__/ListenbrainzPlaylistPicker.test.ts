import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import * as api from '@/services/connect/listenbrainz'
import ListenbrainzPlaylistPicker from '../ListenbrainzPlaylistPicker.vue'

const vuetify = createVuetify({ components, directives })

const jams = { id: 'a', title: 'Weekly Jams', owner: 'listenbrainz', changed: '2026-08-23' }
const own = { id: 'b', title: 'My own', owner: 'rob', changed: '' }

function mountPicker(props: Record<string, unknown> = {}) {
  return mount(ListenbrainzPlaylistPicker, { props, global: { plugins: [vuetify, i18n] } })
}

type Picker = ReturnType<typeof mountPicker>

async function searchFor(picker: Picker, text: string): Promise<void> {
  const input = picker.find('input')
  await input.setValue(text)
  await input.trigger('keydown', { key: 'Enter' })
  await flushPromises()
}

function lastPick(picker: Picker): unknown {
  return picker.emitted('update:modelValue')?.at(-1)?.[0]
}

describe('ListenbrainzPlaylistPicker', () => {
  beforeEach(() => setActivePinia(createPinia()))
  afterEach(() => vi.restoreAllMocks())

  it('searches on Enter only, and picks the playlist clicked', async () => {
    const search = vi.spyOn(api, 'searchListenbrainzPlaylists').mockResolvedValue([jams, own])
    const picker = mountPicker()
    await picker.find('input').setValue('jams')
    expect(search).not.toHaveBeenCalled()

    await searchFor(picker, 'jams')
    expect(search).toHaveBeenCalledWith('jams')
    // One of a typed search is the user's to choose.
    expect(lastPick(picker)).toBeNull()
    await picker.findAll('.v-list-item')[1]!.trigger('click')
    expect(lastPick(picker)).toEqual(own)
  })

  it('picks the playlist behind a pasted link straight away', async () => {
    vi.spyOn(api, 'searchListenbrainzPlaylists').mockResolvedValue([jams])
    const picker = mountPicker()
    await searchFor(picker, 'https://listenbrainz.org/playlist/a')
    expect(lastPick(picker)).toEqual(jams)
  })

  it('keeps the later search when an earlier one answers last', async () => {
    let answerFirst: (found: api.ListenbrainzPlaylist[]) => void = () => {}
    vi.spyOn(api, 'searchListenbrainzPlaylists')
      .mockReturnValueOnce(new Promise((resolve) => (answerFirst = resolve)))
      .mockResolvedValueOnce([own])
    const picker = mountPicker()
    await searchFor(picker, 'first')
    await searchFor(picker, 'second')
    answerFirst([jams])
    await flushPromises()
    expect(picker.text()).toContain('My own')
    expect(picker.text()).not.toContain('Weekly Jams')
  })

  it("lists the known user's playlists at once, without searching", async () => {
    const list = vi.spyOn(api, 'getUserListenbrainzPlaylists').mockResolvedValue([jams])
    const picker = mountPicker({ mine: true, username: 'rob' })
    await flushPromises()
    expect(list).toHaveBeenCalledWith('rob')
    expect(picker.text()).toContain('Weekly Jams')
  })

  it('asks nothing until there is a name', async () => {
    const list = vi.spyOn(api, 'getUserListenbrainzPlaylists')
    mountPicker({ mine: true })
    await flushPromises()
    expect(list).not.toHaveBeenCalled()
  })

  it("shows ListenBrainz's own reason when it refuses", async () => {
    vi.spyOn(api, 'getUserListenbrainzPlaylists').mockRejectedValue(
      new ConnectApiError('404', { detail: 'no such user' }, 404),
    )
    const picker = mountPicker({ mine: true, username: 'nobody' })
    await flushPromises()
    expect(picker.text()).toContain('no such user')
  })
})
