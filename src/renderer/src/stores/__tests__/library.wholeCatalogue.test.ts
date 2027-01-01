// The passes over the whole catalogue read it past Vue's proxies
// (services/library/rawPass.ts). That is only right as long as what they
// hand out still changes live, and they run again for what changed.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, isReactive, type DebuggerEvent } from 'vue'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import SongTable from '@/components/library/SongTable.vue'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import { artistStatsByName } from '@/services/library/artistStats'
import { filterSongs, sectionsFor, sortSongs, type SongSort } from '@/services/library/songBrowse'
import type { Artist, Song } from '@/types/library'
import { makeSong } from './fixtures'

const ids = (songs: Song[]) => songs.map((song) => song.id)
const artist = { id: '', name: 'Guest', albums: [], albumCount: 0 } as unknown as Artist

function library(songs: Song[]) {
  const store = useLibraryStore()
  store.allSongs = songs
  store.allSongsLoaded = true
  vi.spyOn(store, 'fetchAllSongs').mockResolvedValue()
  return store
}

describe('passes over the whole catalogue', () => {
  beforeEach(() => setActivePinia(createPinia()))

  describe('an order follows what it is sorted by', () => {
    const order = (store: ReturnType<typeof library>, key: SongSort['key']) =>
      computed(() => ids(sortSongs(store.visibleSongs, { key, direction: 'desc' })))

    it.each(['playCount', 'lastPlayed'] as const)('%s', (key) => {
      const long = '2020-01-01T00:00:00Z'
      const store = library([
        makeSong('a', { playCount: 2, lastPlayed: '2021-01-01T00:00:00Z' }),
        makeSong('b', { playCount: 1, lastPlayed: long }),
      ])
      const sorted = order(store, key)
      expect(sorted.value).toEqual(['a', 'b'])

      // From an album page: another object for the same song.
      store.notePlayed(makeSong('b'))
      store.notePlayed(makeSong('b'))
      expect(sorted.value).toEqual(['b', 'a'])
    })

    it('rating', () => {
      const store = library([makeSong('a', { rating: 3 }), makeSong('b', { rating: 1 })])
      const sorted = order(store, 'rating')
      expect(sorted.value).toEqual(['a', 'b'])

      store.markRating(store.allSongs[1]!, 5)
      expect(sorted.value).toEqual(['b', 'a'])
    })

    it('a new catalogue, and one added to', () => {
      const store = library([makeSong('b', { title: 'B' })])
      const sorted = computed(() =>
        ids(sortSongs(store.visibleSongs, { key: 'title', direction: 'asc' })),
      )
      expect(sorted.value).toEqual(['b'])

      store.allSongs.push(makeSong('a', { title: 'A' }))
      expect(sorted.value).toEqual(['a', 'b'])

      store.allSongs = [makeSong('b', { title: 'B' }), makeSong('a', { title: 'C' })]
      expect(sorted.value).toEqual(['b', 'a'])
    })
  })

  it('filters by a heart and by plays as they come', () => {
    const store = library([makeSong('a', { starred: true }), makeSong('b')])
    const starred = computed(() => ids(filterSongs(store.visibleSongs, { starred: ['yes'] })))
    const played = computed(() => ids(filterSongs(store.visibleSongs, { playCount: ['1'] })))
    expect([starred.value, played.value]).toEqual([['a'], []])

    store.markFavorite(store.allSongs[1]!, true)
    store.notePlayed(store.allSongs[1]!)
    expect([starred.value, played.value]).toEqual([['a', 'b'], ['b']])
  })

  it('counts a play into its artist, and into what Home draws from', () => {
    const store = library([makeSong('a', { artist: 'Loud' }), makeSong('b', { artist: 'Quiet' })])
    const plays = () => store.artistStatsByName.get('quiet')?.playCount
    expect(plays()).toBe(0)
    expect(store.soundsLikeYouPool).toEqual([])

    store.notePlayed(store.allSongs[1]!)
    expect(plays()).toBe(1)
    expect(store.artistStatsByName.get('quiet')?.lastPlayed).toBeTruthy()
    expect(ids(store.soundsLikeYouPool)).toEqual(['b'])
  })

  it('hands out the live songs', async () => {
    const store = library([
      makeSong('b', { title: 'B', artist: 'A feat. Guest', genre: 'Rock' }),
      makeSong('a', { title: 'A', artist: 'Guest', genre: 'Rock' }),
    ])
    for (const song of store.allSongs) {
      Object.assign(song, { playCount: 9, lastPlayed: '2001-01-01T00:00:00Z' })
    }
    const lists = {
      sorted: sortSongs(store.visibleSongs, { key: 'title', direction: 'asc' }),
      // What a library narrowed down to some folders is: a plain array.
      sortedPlain: sortSongs([...store.visibleSongs], { key: 'title', direction: 'asc' }),
      filtered: filterSongs(store.visibleSongs, { genre: ['Rock'] }),
      artist: await store.fetchAllSongsForArtist(artist),
      genre: await store.fetchSongsByGenre('rock'),
      rediscover: await store.fetchRediscoverSongs(5),
      mostPlayed: store.mostPlayedSongs,
      pool: store.soundsLikeYouPool,
    }
    for (const [name, songs] of Object.entries(lists)) {
      expect(ids(songs).sort(), name).toEqual(['a', 'b'])
      expect(songs.every(isReactive), name).toBe(true)
      expect(
        songs.every((song) => store.allSongs.includes(song)),
        name,
      ).toBe(true)
    }
  })

  it('shows a heart set elsewhere in a sorted table', async () => {
    const store = library([makeSong('b', { title: 'B' }), makeSong('a', { title: 'A' })])
    const wrapper = mount(SongTable, {
      props: { songs: store.visibleSongs },
      global: {
        plugins: [createVuetify({ components, directives }), i18n],
        mocks: { $emitter: emitter },
        stubs: { CoverArt: true },
      },
    })
    const filled = () => wrapper.findAll('.song-row').map((row) => row.find('.mdi-heart').exists())
    expect(filled()).toEqual([false, false])

    store.markFavorite(makeSong('b'), true)
    await wrapper.vm.$nextTick()
    expect(filled()).toEqual([false, true])
    wrapper.unmount()
  })

  describe('the kept order', () => {
    const byTitle: SongSort = { key: 'title', direction: 'asc' }

    it('is not worked out again on the next visit', () => {
      const read = vi.fn(() => 'A')
      const song = Object.defineProperty(makeSong('a'), 'title', { get: read, enumerable: true })
      const songs = [song, makeSong('b', { title: 'B' })]
      sortSongs(songs, byTitle)
      const reads = read.mock.calls.length
      expect(reads).toBeGreaterThan(0)

      expect(ids(sortSongs(songs, byTitle))).toEqual(['a', 'b'])
      expect(read).toHaveBeenCalledTimes(reads)
      expect(ids(sortSongs(songs, { ...byTitle, direction: 'desc' }))).toEqual(['b', 'a'])
    })

    it('survives what a caller does to the list it got', () => {
      const songs = [makeSong('b', { title: 'B' }), makeSong('a', { title: 'A' })]
      sortSongs(songs, byTitle).reverse()
      sortSongs(songs, byTitle).pop()
      expect(ids(sortSongs(songs, byTitle))).toEqual(['a', 'b'])
    })

    it('does not outlive a change to the list itself', () => {
      const songs = [makeSong('b', { title: 'B' }), makeSong('c', { title: 'C' })]
      sortSongs(songs, byTitle)
      songs[1] = makeSong('a', { title: 'A' })
      expect(ids(sortSongs(songs, byTitle))).toEqual(['a', 'b'])
    })
  })

  // A dependency per song and field is what made each of these slow.
  describe('follow the catalogue as a whole, not each song', () => {
    const SONGS = 200
    const computeds = SongTable.computed as unknown as Record<string, () => unknown>
    type Store = ReturnType<typeof library>
    const passes: Record<string, (store: Store) => unknown> = {
      sort: (store) => sortSongs(store.allSongs, { key: 'playCount', direction: 'desc' }),
      filter: (store) => filterSongs(store.allSongs, { starred: ['no'] }),
      sections: (store) => sectionsFor(store.allSongs, { key: 'year', direction: 'desc' }),
      'artist stats': (store) => artistStatsByName(store.allSongs),
      "the table's sections": ({ allSongs }) =>
        computeds.rowSections!.call({ sectioned: true, sortKey: 'title', sortedSongs: allSongs }),
      "the table's download column": ({ allSongs }) =>
        computeds.downloadable!.call({ listedSongs: allSongs }),
    }

    it.each(Object.keys(passes))('%s', (name) => {
      const store = library(Array.from({ length: SONGS }, (_, i) => makeSong(`s${i}`)))
      const onTrack = vi.fn<(event: DebuggerEvent) => void>()
      const pass = computed(() => passes[name]!(store), { onTrack })
      expect(pass.value).toBeDefined()
      expect(onTrack).toHaveBeenCalled()
      expect(onTrack.mock.calls.length).toBeLessThan(SONGS)
    })
  })
})
