import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import { createMemoryHistory, createRouter } from 'vue-router'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import MobileSearchView from '../MobileSearchView.vue'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Album, Artist, Playlist, RadioStation } from '@/types/library'

const vuetify = createVuetify({ components, directives })
const page = { template: '<div />' }
const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/m/search', name: 'm-search', component: page },
    { path: '/m/library', name: 'm-library', component: page },
    { path: '/:pathMatch(.*)*', component: page },
  ],
})

function stubLibrary() {
  const library = useLibraryStore()
  for (const action of [
    'fetchAllSongs',
    'fetchAlbums',
    'fetchArtists',
    'fetchPlaylists',
    'fetchRadioStations',
  ] as const) {
    vi.spyOn(library, action).mockResolvedValue()
  }
  library.allSongs = [makeSong('s1', { title: 'Blue Monday' }), makeSong('s2', { title: 'Red' })]
  library.albums = [{ id: 'al1', name: 'Blue Lines', artist: 'Massive' } as Album]
  library.artists = [{ id: 'ar1', name: 'Blue Oyster', albumCount: 2 } as Artist]
  library.playlists = [{ id: 'p1', name: 'Blue Hour', songCount: 3, duration: 600 } as Playlist]
  library.radioStations = [{ id: 'r1', name: 'Blue FM', streamUrl: 'http://x' } as RadioStation]
  return library
}

async function mountAt(q: string | null) {
  await router.replace(q === null ? '/m/search' : { path: '/m/search', query: { q } })
  const wrapper = mount(MobileSearchView, {
    global: {
      plugins: [vuetify, i18n, router],
      stubs: { CoverArt: true, MobileSongActionSheet: true, TileContextMenu: true },
    },
  })
  await flushPromises()
  return wrapper
}

describe('MobileSearchView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('finds every kind at once, bands and albums as covers to scroll', async () => {
    stubLibrary()
    const wrapper = await mountAt('blue')

    for (const row of ['MobileSongRow', 'MobilePlaylistRow', 'MobileRadioRow']) {
      expect(wrapper.findAllComponents({ name: row }), row).toHaveLength(1)
    }
    expect(wrapper.findAll('.mobile-search-results__shelf')).toHaveLength(2)
    const tiles = wrapper.findAllComponents({ name: 'MobileCoverTile' })
    expect(tiles.map((tile) => tile.props('title')).sort()).toEqual(['Blue Lines', 'Blue Oyster'])
  })

  it('offers a filter for each kind that has matches, with its count', async () => {
    stubLibrary()
    const wrapper = await mountAt('blue')

    const labels = wrapper.findAll('.mobile-search__filter').map((b) => b.text())
    expect(labels[0]).toContain(i18n.global.t('playlists.segmentAll'))
    expect(labels.some((text) => text.includes(i18n.global.t('search.albums')))).toBe(true)
    expect(labels.some((text) => text.includes(i18n.global.t('nav.radio')))).toBe(true)
    expect(wrapper.find('.mobile-search__filter[aria-pressed="true"]').text()).toContain(
      i18n.global.t('playlists.segmentAll'),
    )
  })

  it('shows no filters before anything is typed', async () => {
    stubLibrary()
    const wrapper = await mountAt(null)

    expect(wrapper.findAll('.mobile-search__filter')).toHaveLength(0)
  })

  it("a filter opens that kind's full list, and All goes back", async () => {
    stubLibrary()
    const wrapper = await mountAt('blue')

    const playlists = wrapper
      .findAll('.mobile-search__filter')
      .find((b) => b.text().includes(i18n.global.t('nav.playlists')))!
    await playlists.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.query).toEqual({ q: 'blue', kind: 'playlists' })
    expect(wrapper.findAllComponents({ name: 'MobilePlaylistRow' })).toHaveLength(1)
    expect(wrapper.findAllComponents({ name: 'MobileSongRow' })).toHaveLength(0)

    const all = wrapper
      .findAll('.mobile-search__filter')
      .find((b) => b.text().includes(i18n.global.t('playlists.segmentAll')))!
    await all.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.query).toEqual({ q: 'blue' })
    expect(wrapper.findAllComponents({ name: 'MobileSongRow' })).toHaveLength(1)
  })

  it("keeps the filters' counts while one kind is open", async () => {
    const library = stubLibrary()
    library.albums = Array.from(
      { length: 6 },
      (_, i) => ({ id: `al${i}`, name: `Blue ${i}` }) as Album,
    )
    const wrapper = await mountAt('blue')

    const albums = wrapper
      .findAll('.mobile-search__filter')
      .find((b) => b.text().includes(i18n.global.t('search.albums')))!
    await albums.trigger('click')
    await flushPromises()

    expect(albums.text()).toBe(`${i18n.global.t('search.albums')} (6)`)
    expect(wrapper.findAllComponents({ name: 'MobileAlbumRow' })).toHaveLength(6)
  })

  it('says what it searches before anything is typed', async () => {
    stubLibrary()
    const wrapper = await mountAt(null)

    expect(wrapper.text()).toContain(i18n.global.t('search.everythingHint'))
    expect(wrapper.findAllComponents({ name: 'MobileSongRow' })).toHaveLength(0)
  })

  it('says so when nothing matches', async () => {
    stubLibrary()
    const wrapper = await mountAt('zzz')

    expect(wrapper.text()).toContain(i18n.global.t('search.noResults', { query: 'zzz' }))
  })

  it("opens a kind's every match from its show-all, as a step back from", async () => {
    const library = stubLibrary()
    library.albums = Array.from(
      { length: 6 },
      (_, i) => ({ id: `al${i}`, name: `Blue ${i}` }) as Album,
    )
    const wrapper = await mountAt('blue')

    const showAll = wrapper.findAll('button').find((b) => b.text().includes('6'))!
    await showAll.trigger('click')
    await flushPromises()

    expect(router.currentRoute.value.query).toEqual({ q: 'blue', kind: 'albums' })
    expect(wrapper.findAllComponents({ name: 'MobileAlbumRow' })).toHaveLength(6)
    expect(wrapper.findAllComponents({ name: 'MobileSongRow' })).toHaveLength(0)

    router.back()
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ q: 'blue' })
    const albumTiles = wrapper
      .findAllComponents({ name: 'MobileCoverTile' })
      .filter((tile) => String(tile.props('to')).startsWith('/m/albums/'))
    expect(albumTiles).toHaveLength(4)
  })

  it('plays a matching song on its own', async () => {
    const library = stubLibrary()
    const playSongList = vi.spyOn(usePlaybackStore(), 'playSongList').mockResolvedValue()
    const wrapper = await mountAt('blue')

    await wrapper.get('.mobile-song-row').trigger('click')
    await flushPromises()

    expect(playSongList).toHaveBeenCalledWith([library.allSongs[0]], 0)
  })
})

/** The chip whose label starts with this, however the chips are ordered. */
function filterByLabel(
  wrapper: {
    findAll: (s: string) => { text: () => string; trigger: (e: string) => Promise<void> }[]
  },
  label: string,
) {
  const chip = wrapper.findAll('.mobile-search__filter').find((b) => b.text().startsWith(label))
  if (!chip) throw new Error(`no filter named ${label}`)
  return chip.trigger('click')
}

describe('MobileSearchView full lists', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('plays a song from its full list', async () => {
    stubLibrary()
    const playSongList = vi.spyOn(usePlaybackStore(), 'playSongList').mockResolvedValue()
    const wrapper = await mountAt('blue')
    await filterByLabel(wrapper, i18n.global.t('nav.songs'))
    await flushPromises()

    wrapper.findComponent({ name: 'MobileSongRow' }).vm.$emit('play')
    await flushPromises()
    expect(playSongList).toHaveBeenCalledWith([expect.objectContaining({ id: 's1' })], 0)
  })

  it('opens the song actions from its full list', async () => {
    stubLibrary()
    const wrapper = await mountAt('blue')
    await filterByLabel(wrapper, i18n.global.t('nav.songs'))
    await flushPromises()

    wrapper.findComponent({ name: 'MobileSongRow' }).vm.$emit('open-actions')
    await flushPromises()
    expect(wrapper.findComponent({ name: 'MobileSongActionSheet' }).props('modelValue')).toBe(true)
  })

  it('plays an album from its full list, with its songs', async () => {
    const library = stubLibrary()
    library.albums = [{ id: 'al1', name: 'Blue Lines', artist: 'Massive' } as Album]
    const fetchAlbum = vi
      .spyOn(library, 'fetchAlbum')
      .mockResolvedValue({ songs: [makeSong('s9')] } as unknown as Album)
    const playSongList = vi.spyOn(usePlaybackStore(), 'playSongList').mockResolvedValue()
    const wrapper = await mountAt('blue')
    await filterByLabel(wrapper, i18n.global.t('search.albums'))
    await flushPromises()

    wrapper.findComponent({ name: 'MobileAlbumRow' }).vm.$emit('play')
    await flushPromises()
    expect(fetchAlbum).toHaveBeenCalledWith('al1')
    expect(playSongList).toHaveBeenCalledWith(
      [expect.objectContaining({ id: 's9' })],
      0,
      false,
      true,
    )
  })

  it('plays a playlist and a station from their full lists', async () => {
    stubLibrary()
    const playlistSongs = vi
      .spyOn(useLibraryStore(), 'fetchPlaylist')
      .mockResolvedValue({ songs: [makeSong('s7')] } as unknown as Playlist)
    const playSongList = vi.spyOn(usePlaybackStore(), 'playSongList').mockResolvedValue()
    const playRadio = vi.spyOn(usePlaybackStore(), 'playRadioStation').mockResolvedValue()
    const wrapper = await mountAt('blue')

    await wrapper
      .findAll('.mobile-search__filter')
      .find((b) => b.text().includes(i18n.global.t('nav.playlists')))!
      .trigger('click')
    await flushPromises()
    wrapper.findComponent({ name: 'MobilePlaylistRow' }).vm.$emit('play')
    await flushPromises()
    expect(playlistSongs).toHaveBeenCalledWith('p1')
    expect(playSongList).toHaveBeenCalledWith([expect.objectContaining({ id: 's7' })], 0, false)

    await wrapper
      .findAll('.mobile-search__filter')
      .find((b) => b.text().includes(i18n.global.t('nav.radio')))!
      .trigger('click')
    await flushPromises()
    wrapper.findComponent({ name: 'MobileRadioRow' }).vm.$emit('play')
    expect(playRadio).toHaveBeenCalledWith(expect.objectContaining({ id: 'r1' }))
  })

  it('lists the artists of its full list as rows', async () => {
    stubLibrary()
    const wrapper = await mountAt('blue')
    await filterByLabel(wrapper, i18n.global.t('search.artists'))
    await flushPromises()

    expect(wrapper.findAllComponents({ name: 'MobileArtistRow' })).toHaveLength(1)
    expect(wrapper.find('.mobile-search__kind').text()).toBe(i18n.global.t('search.artists'))
  })

  it('shows the loader for an open kind while the library loads', async () => {
    const library = stubLibrary()
    library.allSongs = []
    library.loadingCount = 1
    const wrapper = await mountAt('blue')
    await router.push({ path: '/m/search', query: { q: 'blue', kind: 'songs' } })
    await flushPromises()

    expect(wrapper.findComponent({ name: 'PageLoader' }).exists()).toBe(true)
  })

  it('says so when the open kind has nothing to list', async () => {
    stubLibrary()
    const wrapper = await mountAt('zzz')
    await router.push({ path: '/m/search', query: { q: 'zzz', kind: 'songs' } })
    await flushPromises()

    expect(wrapper.text()).toContain(i18n.global.t('search.noResults', { query: 'zzz' }))
  })

  it('shows a loader while the library is still loading and nothing is found yet', async () => {
    const library = stubLibrary()
    library.allSongs = []
    library.albums = []
    library.artists = []
    library.playlists = []
    library.radioStations = []
    library.loadingCount = 1
    const wrapper = await mountAt('blue')

    expect(wrapper.findComponent({ name: 'PageLoader' }).exists()).toBe(true)
  })

  it('leaves radio out, and asks for no stations, when the account has no radio', async () => {
    const library = stubLibrary()
    const fetchRadio = vi.spyOn(library, 'fetchRadioStations').mockResolvedValue()
    library.radioStations = []
    useAuthStore().capabilities.internetRadio = false
    const wrapper = await mountAt('blue')

    expect(wrapper.findAllComponents({ name: 'MobileRadioRow' })).toHaveLength(0)
    expect(
      wrapper
        .findAll('.mobile-search__filter')
        .some((b) => b.text().includes(i18n.global.t('nav.radio'))),
    ).toBe(false)
    expect(fetchRadio).not.toHaveBeenCalled()
  })

  it('fetches the stations once when the account has radio and none are loaded', async () => {
    const library = stubLibrary()
    library.radioStations = []
    const fetchRadio = vi.spyOn(library, 'fetchRadioStations').mockResolvedValue()
    useAuthStore().capabilities.internetRadio = true
    await mountAt('blue')

    expect(fetchRadio).toHaveBeenCalledTimes(1)
  })
})
