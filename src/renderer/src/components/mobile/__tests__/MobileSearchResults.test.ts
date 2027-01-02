// The grouped search results: each row and tile reports its own action to the
// page that owns the playing, and "show all" asks for the whole kind.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import MobileSearchResults from '../MobileSearchResults.vue'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { SearchSection } from '@/services/library/searchEverything'
import type { Album, Artist, Playlist, RadioStation } from '@/types/library'

const vuetify = createVuetify({ components, directives })

const album = { id: 'al1', name: 'Blue Lines', artist: 'Massive' } as Album
const artist = { id: 'ar1', name: 'Blue Oyster', coverArtId: null, imageUrl: null } as Artist
const playlist = { id: 'p1', name: 'Blue Hour' } as Playlist
const station = { id: 'r1', name: 'Blue FM', streamUrl: 'http://x' } as RadioStation
const song = makeSong('s1', { title: 'Blue Monday' })

const sections: SearchSection[] = [
  { kind: 'artists', items: [artist], total: 1 },
  { kind: 'albums', items: [album], total: 5 },
  { kind: 'songs', items: [song], total: 1 },
  { kind: 'playlists', items: [playlist], total: 1 },
  { kind: 'stations', items: [station], total: 1 },
] as SearchSection[]

function mountResults() {
  return mount(MobileSearchResults, {
    props: { sections },
    global: {
      plugins: [vuetify, i18n],
      stubs: {
        CoverArt: true,
        MobileCoverTile: true,
        MobileSongRow: true,
        MobileAlbumRow: true,
        MobilePlaylistRow: true,
        MobileRadioRow: true,
      },
    },
  })
}

describe('MobileSearchResults', () => {
  it('reports a played album from its shelf tile to the page', () => {
    const wrapper = mountResults()
    const tile = wrapper
      .findAllComponents({ name: 'MobileCoverTile' })
      .find((t) => t.props('title') === 'Blue Lines')!
    tile.vm.$emit('play')

    expect(wrapper.emitted('play-album')).toEqual([[album]])
  })

  it('reports a song row opened for its actions', () => {
    const wrapper = mountResults()
    wrapper.findComponent({ name: 'MobileSongRow' }).vm.$emit('open-actions')

    expect(wrapper.emitted('open-actions')).toEqual([[song]])
  })

  it('reports a played song row to the page', () => {
    const wrapper = mountResults()
    wrapper.findComponent({ name: 'MobileSongRow' }).vm.$emit('play')

    expect(wrapper.emitted('play-song')).toEqual([[song]])
  })

  it('reports a played playlist and station to the page', () => {
    const wrapper = mountResults()
    wrapper.findComponent({ name: 'MobilePlaylistRow' }).vm.$emit('play')
    wrapper.findComponent({ name: 'MobileRadioRow' }).vm.$emit('play')

    expect(wrapper.emitted('play-playlist')).toEqual([[playlist]])
    expect(wrapper.emitted('play-station')).toEqual([[station]])
  })

  it('asks for a whole kind from its show-all, and only where it has its own list', () => {
    const wrapper = mountResults()
    const showAll = wrapper
      .findAll('button')
      .find((b) => b.text().includes(i18n.global.t('library.showAllMatches', { count: 5 })))!
    showAll.trigger('click')

    expect(wrapper.emitted('show-all')).toEqual([['albums']])
    // Only albums has more matches than it shows; the rest have no button.
    expect(wrapper.findAll('button')).toHaveLength(1)
  })
})
