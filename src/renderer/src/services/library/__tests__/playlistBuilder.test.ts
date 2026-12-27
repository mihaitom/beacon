import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '@/i18n'
import { makeSong } from '@/stores/__tests__/fixtures'
import * as appleMusicApi from '@/services/connect/appleMusic'
import * as audiomuseApi from '@/services/connect/audiomuse'
import { ConnectApiError } from '@/services/connect/http'
import * as deezerApi from '@/services/connect/deezer'
import * as listenbrainzApi from '@/services/connect/listenbrainz'
import {
  canSearch,
  defaultName,
  fetchServiceTracks,
  loadProvider,
  opsFor,
  runBuilderSearch,
  saveProvider,
  serviceMessage,
  type BuilderQuery,
} from '../playlistBuilder'

const t = i18n.global.t as (key: string, params?: Record<string, unknown>) => string

function query(overrides: Partial<BuilderQuery> = {}): BuilderQuery {
  return {
    source: 'listenbrainz',
    op: 'charts',
    limit: 50,
    deezerGenre: 0,
    deezerPlaylist: null,
    listenbrainzPlaylist: null,
    chartCountry: 'DE',
    tag: '',
    artist: '',
    username: '',
    lbPeriod: 'month',
    seedSong: null,
    pathEnd: null,
    sonicMood: '',
    sonicTheme: '',
    description: '',
    ...overrides,
  }
}

const roads = makeSong('a', { title: 'Roads', artist: 'Portishead' })
const teardrop = makeSong('b', { title: 'Teardrop', artist: 'Massive Attack' })
const angel = makeSong('c', { title: 'Angel', artist: 'Massive Attack' })

function track(title: string, artist: string) {
  return { title, artist, mbid: '', album: '', coverArtUrl: '', duration: 0 }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('canSearch', () => {
  it('needs what each op asks for, and nothing else', () => {
    expect(canSearch(query({ op: 'genre', tag: '  ' }), 0)).toBe(false)
    expect(canSearch(query({ op: 'genre', tag: 'jazz' }), 0)).toBe(true)
    expect(canSearch(query({ op: 'artist', artist: '' }), 0)).toBe(false)
    expect(canSearch(query({ source: 'deezer', op: 'radio', artist: 'Cher' }), 0)).toBe(true)
    expect(canSearch(query({ source: 'deezer', op: 'playlist' }), 0)).toBe(false)
    expect(canSearch(query({ op: 'mytop', username: ' ' }), 0)).toBe(false)
    expect(canSearch(query({ source: 'listenbrainz', op: 'recommended', username: 'x' }), 0)).toBe(
      true,
    )
    expect(canSearch(query({ source: 'deezer', op: 'charts' }), 0)).toBe(true)
  })

  it.each(['similar', 'discovery'] as const)(
    'cannot search for a %s mix until a seed song is picked',
    (op) => {
      const mix = { source: 'audiomuse', op } as const
      expect(canSearch(query(mix), 0)).toBe(false)
      expect(canSearch(query({ ...mix, seedSong: roads }), 0)).toBe(true)
    },
  )

  it('needs two different songs for a path', () => {
    const path = { source: 'audiomuse', op: 'path' } as const
    expect(canSearch(query({ ...path, seedSong: roads }), 0)).toBe(false)
    expect(canSearch(query({ ...path, seedSong: roads, pathEnd: roads }), 0)).toBe(false)
    expect(canSearch(query({ ...path, seedSong: roads, pathEnd: angel }), 0)).toBe(true)
  })

  it('cannot blend without any played songs', () => {
    const blend = query({ source: 'audiomuse', op: 'soundsLikeYou' })
    expect(canSearch(blend, 0)).toBe(false)
    expect(canSearch(blend, 3)).toBe(true)
  })

  it('needs a mood, a theme or a description for those AudioMuse ops', () => {
    const sonic = { source: 'audiomuse' } as const
    expect(canSearch(query({ ...sonic, op: 'mood' }), 0)).toBe(false)
    expect(canSearch(query({ ...sonic, op: 'mood', sonicMood: 'happy' }), 0)).toBe(true)
    expect(canSearch(query({ ...sonic, op: 'theme', sonicTheme: 'onTheRoad' }), 0)).toBe(true)
    expect(canSearch(query({ ...sonic, op: 'describe', description: '  ' }), 0)).toBe(false)
  })
})

describe('fetchServiceTracks', () => {
  it('sends the username and ListenBrainz range for a listening history', async () => {
    const getTracks = vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
    await fetchServiceTracks(
      query({ source: 'listenbrainz', op: 'mytop', username: ' listener ', lbPeriod: 'year' }),
    )

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'mytop', username: 'listener', period: 'year' }),
    )
  })

  it('sends the tag for a ListenBrainz genre', async () => {
    const getTracks = vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
    await fetchServiceTracks(query({ source: 'listenbrainz', op: 'genre', tag: 'vaporwave ' }))

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'genre', tag: 'vaporwave' }),
    )
  })

  it('sends the Deezer genre, artist and playlist', async () => {
    const getTracks = vi.spyOn(deezerApi, 'getDeezerTracks').mockResolvedValue([])
    const playlist = { id: 77, title: 'Deep House', owner: '', trackCount: 1, pictureUrl: '' }
    await fetchServiceTracks(
      query({ source: 'deezer', op: 'playlist', deezerGenre: 116, deezerPlaylist: playlist }),
    )

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'playlist', genre: 116, playlist: 77 }),
    )
  })
})

describe('runBuilderSearch', () => {
  const searchLibrary = vi.fn()

  beforeEach(() => {
    searchLibrary.mockReset()
  })

  it('matches what the service named against the library, reporting the count first', async () => {
    vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([
      track('Roads', 'Portishead'),
      track('Nowhere', 'Nobody'),
    ])
    searchLibrary.mockImplementation(async (q: string) => (q.includes('Roads') ? [roads] : []))
    const progress: [number, number][] = []

    const resolved = await runBuilderSearch(query(), {
      searchLibrary,
      soundsLikeYouPool: [],
      onProgress: (done, total) => progress.push([done, total]),
    })

    expect(resolved.map((entry) => entry.match?.song.id ?? null)).toEqual(['a', null])
    expect(progress[0]).toEqual([0, 2])
    expect(progress.at(-1)).toEqual([2, 2])
  })

  it('is empty when the service named nothing, without searching the library', async () => {
    vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
    const resolved = await runBuilderSearch(query(), { searchLibrary, soundsLikeYouPool: [] })

    expect(resolved).toEqual([])
    expect(searchLibrary).not.toHaveBeenCalled()
  })

  it('does not start matching once the dialog has gone', async () => {
    vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([
      track('Roads', 'Portishead'),
    ])
    await runBuilderSearch(query(), {
      searchLibrary,
      soundsLikeYouPool: [],
      signal: { aborted: true },
    })

    expect(searchLibrary).not.toHaveBeenCalled()
  })

  it("takes AudioMuse's songs as exact matches without searching", async () => {
    const mood = vi.spyOn(audiomuseApi, 'sonicMood').mockResolvedValue([roads, teardrop])
    const resolved = await runBuilderSearch(
      query({ source: 'audiomuse', op: 'mood', sonicMood: 'happy', limit: 30 }),
      { searchLibrary, soundsLikeYouPool: [] },
    )

    expect(mood).toHaveBeenCalledWith('happy', 30)
    expect(searchLibrary).not.toHaveBeenCalled()
    expect(resolved.map((entry) => entry.match)).toEqual([
      { song: roads, confidence: 'exact' },
      { song: teardrop, confidence: 'exact' },
    ])
  })

  it('walks a path from the first song to the second, start included', async () => {
    const path = vi.spyOn(audiomuseApi, 'sonicPath').mockResolvedValue([teardrop, angel])
    const resolved = await runBuilderSearch(
      query({ source: 'audiomuse', op: 'path', seedSong: roads, pathEnd: angel, limit: 150 }),
      { searchLibrary, soundsLikeYouPool: [] },
    )

    expect(path).toHaveBeenCalledWith('a', 'c', 150)
    expect(resolved.map((entry) => entry.match?.song.id)).toEqual(['a', 'b', 'c'])
  })

  it('starts a discovery mix with its seed and keeps the seed out of the mix', async () => {
    const mix = vi.spyOn(audiomuseApi, 'sonicMix').mockResolvedValue([teardrop])
    const resolved = await runBuilderSearch(
      query({ source: 'audiomuse', op: 'discovery', seedSong: roads, limit: 20 }),
      { searchLibrary, soundsLikeYouPool: [] },
    )

    expect(mix).toHaveBeenCalledWith({
      method: 'discovery',
      add: [{ id: 'a' }],
      n: 19,
      exclude: ['a'],
    })
    expect(resolved.map((entry) => entry.match?.song.id)).toEqual(['a', 'b'])
  })

  it('blends a few songs of the pool for "Sounds like you"', async () => {
    const mix = vi.spyOn(audiomuseApi, 'sonicMix').mockResolvedValue([angel])
    const pool = Array.from({ length: 8 }, (_, i) =>
      makeSong(`p${i}`, { albumId: `a${i}`, playCount: 10 + i }),
    )
    await runBuilderSearch(query({ source: 'audiomuse', op: 'soundsLikeYou' }), {
      searchLibrary,
      soundsLikeYouPool: pool,
    })

    const request = mix.mock.calls[0]![0]
    expect(request.method).toBe('blend')
    expect(request.add).toHaveLength(5)
    expect(request.add.every((item) => item.id.startsWith('p'))).toBe(true)
  })
})

describe('defaultName', () => {
  it('names a listening history after its range', () => {
    expect(
      defaultName(query({ source: 'listenbrainz', op: 'mytop', lbPeriod: 'year' }), t, [], 'en'),
    ).toBe(t('listenbrainz.nameMyTop', { period: t('listenbrainz.periodYear') }))
  })

  it('names a Deezer chart after its genre, once the genre list knows it', () => {
    const genres = [{ id: 116, name: 'Rap/Hip Hop' }]
    const chart = query({ source: 'deezer', deezerGenre: 116 })
    expect(defaultName(chart, t, genres, 'en')).toBe(
      t('deezer.nameGenreCharts', { genre: 'Rap/Hip Hop' }),
    )
    expect(defaultName(chart, t, [], 'en')).toBe(t('deezer.nameCharts'))
    const overall = query({ source: 'deezer', deezerGenre: 0 })
    expect(defaultName(overall, t, [{ id: 0, name: 'All' }, ...genres], 'en')).toBe(
      t('deezer.nameCharts'),
    )
  })

  it('names an AudioMuse list after what it was built from', () => {
    expect(
      defaultName(query({ source: 'audiomuse', op: 'mood', sonicMood: 'happy' }), t, [], 'en'),
    ).toBe(t('builder.nameMood', { mood: t('home.moods.happy') }))
    expect(
      defaultName(
        query({ source: 'audiomuse', op: 'path', seedSong: roads, pathEnd: angel }),
        t,
        [],
        'en',
      ),
    ).toBe(t('builder.namePath', { from: 'Roads', to: 'Angel' }))
    expect(
      defaultName(
        query({ source: 'audiomuse', op: 'describe', description: ' rainy ' }),
        t,
        [],
        'en',
      ),
    ).toBe('rainy')
  })
})

describe('opsFor', () => {
  it('offers only what each service can build from', () => {
    // Apple Music has nothing but its charts, a listening history is
    // ListenBrainz's.
    expect(opsFor('appleMusic').map((option) => option.value)).not.toContain('playlist')
    expect(opsFor('deezer').map((option) => option.value)).not.toContain('mytop')
  })
})

describe('the remembered service', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('comes back as saved, and an unknown value not at all', () => {
    expect(loadProvider()).toBeNull()
    saveProvider('listenbrainz')
    expect(loadProvider()).toBe('listenbrainz')
    localStorage.setItem('beacon.playlist-builder-provider', 'spotify')
    expect(loadProvider()).toBeNull()
    // Offered until Beacon dropped it.
    localStorage.setItem('beacon.playlist-builder-provider', 'lastfm')
    expect(loadProvider()).toBeNull()
  })

  it('names an Apple Music chart after its country, in the given language', () => {
    const chart = query({ source: 'appleMusic', chartCountry: 'DE' })
    expect(defaultName(chart, t, [], 'fr')).toBe(
      t('appleMusic.nameCharts', { country: 'Allemagne' }),
    )
  })
})

describe('the Apple Music chart', () => {
  it('asks for the picked country, and needs one', async () => {
    const getChart = vi.spyOn(appleMusicApi, 'getAppleChart').mockResolvedValue([])
    const chart = query({ source: 'appleMusic', chartCountry: 'JP', limit: 70 })
    expect(canSearch(chart, 0)).toBe(true)
    expect(canSearch({ ...chart, chartCountry: '' }, 0)).toBe(false)
    await fetchServiceTracks(chart)
    expect(getChart).toHaveBeenCalledWith('JP', 70)
  })
})

describe('a ListenBrainz playlist', () => {
  const picked = { id: 'pl-1', title: 'Weekly Jams', owner: 'listenbrainz', changed: '' }

  it.each(['playlist', 'mine'] as const)(
    'is fetched by its id once one is picked, and names the result (%s)',
    async (op) => {
      const getTracks = vi.spyOn(listenbrainzApi, 'getListenbrainzTracks').mockResolvedValue([])
      const search = query({ source: 'listenbrainz', op })
      expect(canSearch(search, 0)).toBe(false)
      const ready = { ...search, listenbrainzPlaylist: picked }
      expect(canSearch(ready, 0)).toBe(true)
      await fetchServiceTracks(ready)
      expect(getTracks).toHaveBeenCalledWith(
        expect.objectContaining({ op: 'playlist', playlist: 'pl-1' }),
      )
      expect(defaultName(ready, t, [], 'en')).toBe('Weekly Jams')
    },
  )
})

describe('serviceMessage', () => {
  it('passes on a reason the user can act on, not that a service is down', () => {
    const refused = new ConnectApiError('x', { detail: 'No such user' }, 404)
    const down = new ConnectApiError('x', { detail: 'request failed:' }, 502)
    expect(serviceMessage(refused, 'Not reachable')).toBe('No such user')
    expect(serviceMessage(down, 'Not reachable')).toBe('Not reachable')
    expect(serviceMessage(new Error('offline'), 'Not reachable')).toBe('Not reachable')
  })
})
