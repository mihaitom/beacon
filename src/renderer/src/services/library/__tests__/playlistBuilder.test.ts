import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { i18n } from '@/i18n'
import { makeSong } from '@/stores/__tests__/fixtures'
import * as audiomuseApi from '@/services/connect/audiomuse'
import * as deezerApi from '@/services/connect/deezer'
import * as lastfmApi from '@/services/connect/lastfm'
import * as listenbrainzApi from '@/services/connect/listenbrainz'
import {
  canSearch,
  defaultName,
  fetchServiceTracks,
  loadProvider,
  opsFor,
  runBuilderSearch,
  saveProvider,
  type BuilderQuery,
} from '../playlistBuilder'

const t = i18n.global.t as (key: string, params?: Record<string, unknown>) => string

function query(overrides: Partial<BuilderQuery> = {}): BuilderQuery {
  return {
    source: 'lastfm',
    op: 'charts',
    limit: 50,
    deezerGenre: 0,
    deezerPlaylist: null,
    chartScope: 'global',
    country: '',
    tag: '',
    artist: '',
    username: '',
    period: '1month',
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
  return { title, artist, mbid: '' }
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

  it('cannot search for similar tracks until a seed song is picked', () => {
    expect(canSearch(query({ op: 'similar' }), 0)).toBe(false)
    expect(canSearch(query({ op: 'similar', seedSong: roads }), 0)).toBe(true)
  })

  it('needs a country only for a Last.fm country chart', () => {
    expect(canSearch(query({ chartScope: 'country' }), 0)).toBe(false)
    expect(canSearch(query({ chartScope: 'country', country: 'Spain' }), 0)).toBe(true)
    expect(canSearch(query({ chartScope: 'global' }), 0)).toBe(true)
    expect(canSearch(query({ source: 'listenbrainz', chartScope: 'country' }), 0)).toBe(true)
  })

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
  it('asks for the global chart even with a country left in the field', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    await fetchServiceTracks(query({ country: 'Spain', chartScope: 'global' }))

    expect(getTracks).toHaveBeenCalledWith(expect.objectContaining({ op: 'charts', country: '' }))
  })

  it('sends the country for a country chart', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    await fetchServiceTracks(query({ country: ' Spain ', chartScope: 'country' }))

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'charts', country: 'Spain' }),
    )
  })

  it('sends the picked seed song for similar tracks, not the artist field', async () => {
    const getTracks = vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    await fetchServiceTracks(query({ op: 'similar', seedSong: roads, artist: 'Cher' }))

    expect(getTracks).toHaveBeenCalledWith(
      expect.objectContaining({ op: 'similar', artist: 'Portishead', track: 'Roads' }),
    )
  })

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
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([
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
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([])
    const resolved = await runBuilderSearch(query(), { searchLibrary, soundsLikeYouPool: [] })

    expect(resolved).toEqual([])
    expect(searchLibrary).not.toHaveBeenCalled()
  })

  it('does not start matching once the dialog has gone', async () => {
    vi.spyOn(lastfmApi, 'getLastfmTracks').mockResolvedValue([track('Roads', 'Portishead')])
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
  it('names a chart after its country, as the picker spells it', () => {
    const name = defaultName(
      query({ chartScope: 'country', country: 'Libyan Arab Jamahiriya' }),
      t,
      [],
    )
    expect(name).toBe(t('lastfm.nameCountryCharts', { country: 'Libya' }))
    expect(defaultName(query({ chartScope: 'global' }), t, [])).toBe(t('lastfm.nameGlobalCharts'))
  })

  it('names a listening history after its range, per service', () => {
    expect(defaultName(query({ op: 'mytop', period: '7day' }), t, [])).toBe(
      t('lastfm.nameMyTop', { period: t('lastfm.period7day') }),
    )
    expect(
      defaultName(query({ source: 'listenbrainz', op: 'mytop', lbPeriod: 'year' }), t, []),
    ).toBe(t('listenbrainz.nameMyTop', { period: t('listenbrainz.periodYear') }))
  })

  it('names a Deezer chart after its genre, once the genre list knows it', () => {
    const genres = [{ id: 116, name: 'Rap/Hip Hop' }]
    const chart = query({ source: 'deezer', deezerGenre: 116 })
    expect(defaultName(chart, t, genres)).toBe(
      t('deezer.nameGenreCharts', { genre: 'Rap/Hip Hop' }),
    )
    expect(defaultName(chart, t, [])).toBe(t('deezer.nameCharts'))
    const overall = query({ source: 'deezer', deezerGenre: 0 })
    expect(defaultName(overall, t, [{ id: 0, name: 'All' }, ...genres])).toBe(
      t('deezer.nameCharts'),
    )
  })

  it('names an AudioMuse list after what it was built from', () => {
    expect(defaultName(query({ source: 'audiomuse', op: 'mood', sonicMood: 'happy' }), t, [])).toBe(
      t('builder.nameMood', { mood: t('home.moods.happy') }),
    )
    expect(
      defaultName(
        query({ source: 'audiomuse', op: 'path', seedSong: roads, pathEnd: angel }),
        t,
        [],
      ),
    ).toBe(t('builder.namePath', { from: 'Roads', to: 'Angel' }))
    expect(
      defaultName(query({ source: 'audiomuse', op: 'describe', description: ' rainy ' }), t, []),
    ).toBe('rainy')
  })
})

describe('opsFor', () => {
  it('offers only what each service can build from', () => {
    expect(opsFor('listenbrainz').map((option) => option.value)).toEqual([
      'charts',
      'genre',
      'artist',
      'mytop',
      'recommended',
    ])
    expect(opsFor('deezer').map((option) => option.value)).not.toContain('genre')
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
  })
})
