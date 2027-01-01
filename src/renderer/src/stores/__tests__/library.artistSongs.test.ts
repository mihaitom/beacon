import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLibraryStore } from '../library'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album, Artist } from '@/types/library'
import { makeSong } from './fixtures'

/**
 * An artist's songs are not the same set as the songs on their albums, and
 * treating them as one left a whole kind of artist with a blank page: a
 * performer on a compilation owns no album (it belongs to "Various
 * Artists"), so there was nothing to walk and nothing to show.
 */
function artist(overrides: Partial<Artist> = {}): Artist {
  return {
    id: 'yyy',
    name: 'Yeah Yeah Yeahs',
    albumCount: 0,
    coverArtId: null,
    imageUrl: null,
    starred: false,
    rating: 0,
    albums: [],
    ...overrides,
  }
}

function album(id: string): Album {
  return {
    id,
    name: `Album ${id}`,
    artist: 'Yeah Yeah Yeahs',
    artistId: 'yyy',
    coverArtId: null,
    songCount: 1,
    duration: 180,
    year: 2024,
    genre: null,
    starred: false,
    rating: 0,
    songs: [],
  }
}

/** The catalogue the app loads on startup - what an artist's guest
 * appearances are actually found in, no request involved. */
function seedCatalogue(songs: ReturnType<typeof makeSong>[]) {
  const store = useLibraryStore()
  store.allSongs = songs
  store.allSongsLoaded = true
  return store
}

beforeEach(() => {
  setActivePinia(createPinia())
  vi.restoreAllMocks()
})

describe('fetchAllSongsForArtist', () => {
  it('finds the songs of an artist who owns no album at all', async () => {
    const store = seedCatalogue([
      makeSong('compilation-track', {
        title: 'Heads Will Roll (A-Trak remix)',
        artist: 'Yeah Yeah Yeahs',
        artistId: 'yyy',
        album: 'Project X',
      }),
    ])

    const songs = await store.fetchAllSongsForArtist(artist())

    expect(songs.map((s) => s.id)).toEqual(['compilation-track'])
  })

  it('drops what the search turned up that is not theirs', async () => {
    // A search for a name matches titles and albums too - showing those
    // would put a stranger's song on the page.
    const store = seedCatalogue([
      makeSong('theirs', { artist: 'Yeah Yeah Yeahs', artistId: 'yyy' }),
      makeSong('not-theirs', { artist: 'Bruce Springsteen', artistId: 'boss' }),
    ])

    const songs = await store.fetchAllSongsForArtist(artist())

    expect(songs.map((s) => s.id)).toEqual(['theirs'])
  })

  it('adds guest appearances to the songs on their own albums, once each', async () => {
    const own = makeSong('own', { artist: 'Yeah Yeah Yeahs', artistId: 'yyy' })
    const store = seedCatalogue([
      own,
      makeSong('guest', { artist: 'Someone & Yeah Yeah Yeahs', artistId: 'x' }),
    ])
    vi.spyOn(store, 'fetchAlbum').mockResolvedValue({ ...album('a1'), songs: [own] })

    const songs = await store.fetchAllSongsForArtist(artist({ albums: [album('a1')] }))

    expect(songs.map((s) => s.id).sort()).toEqual(['guest', 'own'])
  })

  it('asks the server for nothing beyond the albums themselves', async () => {
    // The guest appearances come out of the catalogue this client already
    // holds. A search per artist page would have cost seconds on Jellyfin,
    // whose bridge measures ~9ms per item returned.
    const store = seedCatalogue([makeSong('guest', { artist: 'Someone & Yeah Yeah Yeahs' })])
    const client = { search3: vi.fn() }
    vi.spyOn(store, 'client').mockReturnValue(client as unknown as SubsonicClient)

    const songs = await store.fetchAllSongsForArtist(artist())

    expect(songs.map((s) => s.id)).toEqual(['guest'])
    expect(client.search3).not.toHaveBeenCalled()
  })

  it('takes the songs of their albums from the catalogue, whoever sings them', async () => {
    const store = seedCatalogue([
      makeSong('1', { albumId: 'a1', artist: 'Someone', artistId: 'x' }),
      makeSong('2', { albumId: 'a2', artist: 'Someone', artistId: 'x' }),
    ])
    const fetchAlbum = vi.spyOn(store, 'fetchAlbum')

    const songs = await store.fetchAllSongsForArtist(artist({ albums: [album('a1'), album('a2')] }))

    expect(songs.map((s) => s.id)).toEqual(['1', '2'])
    expect(fetchAlbum).not.toHaveBeenCalled()
  })

  it('asks for an album the catalogue does not have in full', async () => {
    const store = seedCatalogue([
      makeSong('1', { albumId: 'a1' }),
      makeSong('2', { albumId: 'a2', artist: 'Someone', artistId: 'x' }),
    ])
    const longer = { ...album('a2'), songCount: 2 }
    const songsOf = ['2', '3'].map((id) => makeSong(id, { albumId: 'a2' }))
    const fetchAlbum = vi
      .spyOn(store, 'fetchAlbum')
      .mockResolvedValue({ ...longer, songs: songsOf })

    const songs = await store.fetchAllSongsForArtist(artist({ albums: [album('a1'), longer] }))

    expect(songs.map((s) => s.id).sort()).toEqual(['1', '2', '3'])
    expect(fetchAlbum.mock.calls).toEqual([['a2']])
  })
})

describe('artists of one name', () => {
  const singer = { id: 'singer', name: 'Fergie' }
  const dj = { id: 'dj', name: 'Fergie' }

  function setUp() {
    const store = seedCatalogue([
      makeSong('1', { artist: 'Fergie', artistId: 'singer', credits: [singer] }),
      makeSong('2', { artist: 'Fergie', artistId: 'dj', credits: [dj] }),
      makeSong('3', {
        artist: 'Moon & Fergie',
        artistId: 'moon',
        credits: [{ id: 'moon', name: 'Moon' }, dj],
      }),
    ])
    store.artists = [artist(singer), artist(dj)]
    return store
  }

  it('each have their own songs on their page', async () => {
    const store = setUp()
    const songs = async (who: Partial<Artist>) =>
      (await store.fetchAllSongsForArtist(artist(who))).map(({ id }) => id)
    expect(await songs(singer)).toEqual(['1'])
    expect(await songs(dj)).toEqual(['2', '3'])
  })

  it('are linked from a song by the one it means', () => {
    const store = setUp()
    expect(store.artistCredit('Fergie', 'singer')).toEqual([{ name: 'Fergie', id: 'singer' }])
    expect(store.artistCredit('Fergie', 'dj')).toEqual([{ name: 'Fergie', id: 'dj' }])
  })

  it('are linked by the credits where a song names several', () => {
    const store = setUp()
    const credits = [{ id: 'moon', name: 'Moon' }, singer]
    store.artists.push(artist({ id: 'moon', name: 'Moon' }))
    for (const [named, id] of [
      [credits, 'singer'],
      [[credits[0]!, dj], 'dj'],
    ] as const) {
      expect(store.artistCredit('Moon & Fergie', 'moon', named)).toEqual([
        { name: 'Moon', id: 'moon' },
        { name: 'Fergie', id },
      ])
    }
  })

  it('are asked about by id, others by name', () => {
    const store = setUp()
    store.artists = [
      artist({ ...singer, musicBrainzId: 'mb-singer' }),
      artist({ ...dj, musicBrainzId: 'mb-dj' }),
      artist({ id: 'moon', name: 'Moon', musicBrainzId: 'mb-moon' }),
    ]
    expect(['singer', 'dj', 'moon', null].map((id) => store.namesakeMbid(id))).toEqual([
      'mb-singer',
      'mb-dj',
      undefined,
      undefined,
    ])
  })

  it('are told apart for others by titles of their own', async () => {
    const store = setUp()
    store.allSongs = [
      makeSong('1', { title: 'Glamorous', artist: 'Fergie', credits: [singer] }),
      makeSong('2', { title: 'Teknoise', artist: 'Fergie', credits: [dj] }),
      makeSong('3', { title: 'Dreamer', artist: 'Ian M', albumId: 'anthems' }),
      makeSong('4', { title: 'Alone', artist: 'Moon', credits: [{ id: 'moon', name: 'Moon' }] }),
    ]
    const anthems = { ...album('anthems'), name: 'Anthems' }
    expect(await store.fetchTellingTitles(artist({ ...dj, albums: [anthems] }))).toEqual([
      'Anthems',
      'Teknoise',
    ])
    expect(await store.fetchTellingTitles(artist({ id: 'moon', name: 'Moon' }))).toEqual([])
  })
})

describe('fetchTopSongsForArtist', () => {
  const mix = { ...album('mix'), songCount: 2 }
  const others = [
    makeSong('1', { artist: 'Ian M', albumId: 'mix', playCount: 9 }),
    makeSong('2', { artist: 'Moon', albumId: 'mix', playCount: 1 }),
  ]
  const ids = async (songs: typeof others) => {
    const store = seedCatalogue(songs)
    return (await store.fetchTopSongsForArtist(artist({ albums: [mix] }))).map(({ id }) => id)
  }

  it("leaves out other people's songs on the artist's own mix album", async () => {
    const own = [
      makeSong('3', { artist: 'Yeah Yeah Yeahs', playCount: 2 }),
      makeSong('4', { artist: 'Moon feat. Yeah Yeah Yeahs', playCount: 5 }),
    ]
    expect(await ids([...others, ...own])).toEqual(['4', '3'])
  })

  it('has them for an artist without a song of their own', async () => {
    expect(await ids(others)).toEqual(['1', '2'])
  })

  it('has everything on the albums of Various Artists, and counts it', async () => {
    const mixed = makeSong('3', { artist: 'Various Artists', albumId: 'mix', playCount: 4 })
    const store = seedCatalogue([...others, mixed, makeSong('5', { artist: 'Moon' })])
    const various = artist({
      id: 'va',
      name: 'Various Artists',
      albums: [{ ...mix, songCount: 3 }],
    })
    store.artists = [various]
    store.allSongs.push(makeSong('6', { artist: '[Various Artists]', albumId: 'mix2' }))
    store.allSongs.push(makeSong('7', { artist: 'Sun', albumId: 'mix3' }))
    store.albums = [
      { ...mix, artist: 'Various Artists', artistId: 'va' },
      { ...album('mix2'), artist: '[Various Artists]', artistId: 'va' },
      { ...album('mix3'), artist: 'Various Artists & Moon', artistId: 'va' },
    ]
    const songs = await store.fetchTopSongsForArtist(various)
    expect(songs.map(({ id }) => id)).toEqual(['1', '3', '2'])
    expect(store.artistStatsOf(various)?.songCount).toBe(5)
    expect(store.artistStatsOf({ id: 'moon', name: 'Moon' })?.songCount).toBe(2)
  })
})

describe('fetchArtistsWithStats', () => {
  it('has the artists even where the albums do not load', async () => {
    const store = useLibraryStore()
    store.fetchArtists = vi.fn().mockResolvedValue(undefined)
    store.fetchAlbums = vi.fn().mockRejectedValue(new Error('down'))
    await store.fetchArtistsWithStats()
    expect(store.fetchArtists).toHaveBeenCalled()
    expect(store.fetchAlbums).toHaveBeenCalled()
  })
})
