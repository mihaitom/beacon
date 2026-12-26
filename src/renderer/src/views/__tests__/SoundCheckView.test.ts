// The songs that sound like another one: each leads to its album's tags, can
// be taken off the list and back, and the list changes only when asked to.
import '@/stores/auth'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import {
  acceptSound,
  getSoundCheck,
  listOtherSongs,
  type OtherSong,
  type SoundCheckStatus,
} from '@/services/connect/soundCheck'
import { useAuthStore } from '@/stores/auth'
import { useSoundCheckStore } from '@/stores/soundCheck'
import SoundCheckView from '../SoundCheckView.vue'

vi.mock('@/services/connect/soundCheck', () => ({
  acceptSound: vi.fn(),
  getSoundCheck: vi.fn(),
  listOtherSongs: vi.fn(),
}))

const t = i18n.global.t
const vuetify = createVuetify({ components, directives })
const song = (id: string, albumId: string): OtherSong => ({
  id,
  title: `Song ${id}`,
  artist: 'Band',
  albumId,
  album: `Album ${albumId}`,
  path: `${id}.mp3`,
  duration: 100,
  heardTitle: `Heard ${id}`,
  heardArtist: 'Other',
})
const status = (other: number): SoundCheckStatus => ({
  running: false,
  waiting: false,
  keyNeeded: false,
  failure: '',
  songs: 100,
  checked: 100,
  other,
  unknown: 0,
  unreadable: 0,
})

let wrapper: VueWrapper
async function show(songs: OtherSong[], other = songs.length, stubs = {}) {
  vi.mocked(listOtherSongs).mockResolvedValue(songs)
  vi.mocked(getSoundCheck).mockResolvedValue(status(other))
  const page = { template: '<p />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/tools/:tool?', name: 'tools', component: page },
      { path: '/tools/albums/:id', name: 'tag-album', component: page },
      { path: '/tools/tags/sound/songs', name: 'sound-songs', component: page },
    ],
  })
  wrapper = mount(SoundCheckView, {
    global: {
      plugins: [vuetify, i18n, router],
      stubs: { SoundCheckPanel: true, ListenButton: true, CoverArt: true, ...stubs },
    },
  })
  await flushPromises()
}
const buttons = (text: string) => wrapper.findAll('button').filter((b) => b.text() === text)

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
})
afterEach(() => {
  wrapper.unmount()
  useSoundCheckStore().resetForLogout()
})

describe('SoundCheckView', () => {
  it('lists the songs of an album once under it, with what they sound like', async () => {
    await show([song('1', 'a'), song('2', 'a'), song('3', 'b')])
    const links = wrapper.findAll('a').map((a) => a.attributes('href'))
    expect(links.filter((href) => href?.startsWith('/tools/albums/'))).toEqual([
      '/tools/albums/a',
      '/tools/albums/b',
    ])
    expect(wrapper.text()).toContain('Heard 2')
    expect(links).toContain('/tools/tags/sound/songs')
  })

  it('takes a song off the list and back', async () => {
    await show([song('1', 'a'), song('2', 'a')])
    vi.mocked(acceptSound).mockResolvedValue(status(1))
    await buttons(t('tools.sound.accept'))[0]!.trigger('click')
    await flushPromises()
    expect(acceptSound).toHaveBeenLastCalledWith(['1'], true)
    // Still there to be taken back, and nothing new to be shown.
    expect(buttons(t('tools.sound.refresh'))).toHaveLength(0)
    vi.mocked(acceptSound).mockResolvedValue(status(2))
    await buttons(t('common.undo'))[0]!.trigger('click')
    await flushPromises()
    expect(acceptSound).toHaveBeenLastCalledWith(['1'], false)
    expect(buttons(t('tools.sound.accept'))).toHaveLength(2)
  })

  it('stays as it is until the new songs are asked for', async () => {
    await show([song('1', 'a')], 2)
    vi.mocked(listOtherSongs).mockResolvedValue([song('1', 'a'), song('2', 'b')])
    expect(wrapper.text()).not.toContain('Song 2')
    await buttons(t('tools.sound.refresh'))[0]!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Song 2')
    expect(buttons(t('tools.sound.refresh'))).toHaveLength(0)
  })

  it('says that there are more than one answer holds, and leads to them', async () => {
    await show(
      Array.from({ length: 1000 }, (_, i) => song(String(i), 'a')),
      1500,
      // A thousand of Vuetify's take seconds.
      { VBtn: { template: '<button><slot /></button>' }, VIcon: true },
    )
    expect(wrapper.text()).toContain(t('tools.sound.cut', { n: '1,000', of: '1,500' }))
    expect(buttons(t('tools.sound.refresh'))).toHaveLength(0)
    vi.mocked(acceptSound).mockResolvedValue(status(1499))
    await buttons(t('tools.sound.accept'))[0]!.trigger('click')
    await flushPromises()
    expect(buttons(t('tools.sound.refresh'))).toHaveLength(1)
  })

  it('says so when a song could not be taken off', async () => {
    await show([song('1', 'a')])
    vi.mocked(acceptSound).mockRejectedValue(new Error('away'))
    await buttons(t('tools.sound.accept'))[0]!.trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    expect(buttons(t('tools.sound.accept'))).toHaveLength(1)
  })

  it('is for administrators of the own library only', async () => {
    useAuthStore().$patch({ isAdmin: false })
    await show([song('1', 'a')])
    expect(listOtherSongs).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain(t('tools.notAllowed'))
  })
})
