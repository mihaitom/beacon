import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { makeSong } from '@/stores/__tests__/fixtures'
import { DEFAULT_SONG_COLUMNS, resolveSongColumns } from '@/services/library/songColumns'
import MobileRadioRow from '@/components/mobile/MobileRadioRow.vue'
import AlbumCard from '../AlbumCard.vue'
import ArtistCard from '../ArtistCard.vue'
import MissingSongRow from '../MissingSongRow.vue'
import PlaylistCard from '../PlaylistCard.vue'
import RadioStationCard from '../RadioStationCard.vue'
import SongCard from '../SongCard.vue'
import SongRow from '../SongRow.vue'
import TileContextMenu from '../TileContextMenu.vue'

const vuetify = createVuetify({ components, directives })

const named = { id: 'x', name: 'X', coverArtId: null, starred: false, rating: 0 }
const station = { id: 'r', name: 'R', streamUrl: 'https://radio.test/a', homePageUrl: '' }
const columns = resolveSongColumns(DEFAULT_SONG_COLUMNS)

const hosts: [string, object, object][] = [
  ['AlbumCard', AlbumCard, { album: { ...named, artist: 'A', artistId: 'a' } }],
  ['ArtistCard', ArtistCard, { artist: { ...named, albumCount: 1 } }],
  ['SongCard', SongCard, { song: makeSong('s1') }],
  ['SongRow', SongRow, { song: makeSong('s1'), index: 0, columns }],
  ['MissingSongRow', MissingSongRow, { track: { title: 'T', artist: 'A' }, columns }],
  ['PlaylistCard', PlaylistCard, { playlist: { ...named, songCount: 1, duration: 1 } }],
  ['RadioStationCard', RadioStationCard, { station }],
  ['MobileRadioRow', MobileRadioRow, { station }],
]

describe.each(hosts)("%s's menu", (_name, host, props) => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useAuthStore().isAdmin = true
    vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue()
  })

  const mountHost = () =>
    mount(host as typeof AlbumCard, {
      props: props as never,
      global: {
        plugins: [vuetify, i18n],
        stubs: { CoverArt: true, RecordStack: true, RouterLink: { template: '<a><slot /></a>' } },
      },
    })

  /** Some of them start with a comment, which would be wrapper.element. */
  const rowOf = (wrapper: ReturnType<typeof mountHost>) => wrapper.find('*')

  const menuOf = (wrapper: ReturnType<typeof mountHost>) =>
    wrapper.findComponent(TileContextMenu) as unknown as {
      exists(): boolean
      vm: { menuOpen: boolean; menuTarget: [number, number]; close(): void }
    }

  it('costs a row nothing until it is opened, and opens at the first right-click', async () => {
    const wrapper = mountHost()
    await flushPromises()
    expect(menuOf(wrapper).exists()).toBe(false)

    const event = new MouseEvent('contextmenu', {
      bubbles: true,
      cancelable: true,
      clientX: 120,
      clientY: 80,
    })
    rowOf(wrapper).element.dispatchEvent(event)

    // At once, or the browser's own menu is up already.
    expect(event.defaultPrevented).toBe(true)
    await flushPromises()
    expect(menuOf(wrapper).vm.menuOpen).toBe(true)
    expect(menuOf(wrapper).vm.menuTarget).toEqual([120, 80])
  })

  it('opens again after it was closed', async () => {
    const wrapper = mountHost()
    await rowOf(wrapper).trigger('contextmenu')
    const first = menuOf(wrapper).vm
    first.close()

    await rowOf(wrapper).trigger('contextmenu', { clientX: 7, clientY: 8 })

    expect(menuOf(wrapper).vm).toBe(first)
    expect(first.menuOpen).toBe(true)
    expect(first.menuTarget).toEqual([7, 8])
  })
})
