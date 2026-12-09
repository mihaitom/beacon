import { describe, expect, it } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { PlayHistoryPlay, PlayHistoryTop } from '@/services/connect/playHistory'
import type { Album, Artist, Song } from '@/types/library'
import { LibraryNames } from '../libraryNames'
import { dayPlay, logCharts, logItem, type LogLookup } from '../statsLog'

const artist = (id: string, name: string): Artist =>
  ({ id, name, coverArtId: `cover-${id}`, imageUrl: `photo-${id}` }) as Artist

const song = makeSong('lib', {
  title: 'Song',
  artist: 'Artist',
  artistId: 'ar',
  album: 'Record',
  albumId: 'alb',
  coverArtId: 'cov',
  genre: 'Rock',
  duration: 200,
  playCount: 4,
})
const album = { id: 'alb', name: 'Record' } as Album

function lookup(songs: Song[] = [song], artists: Artist[] = [artist('ar', 'Artist')]): LogLookup {
  return {
    songs,
    artistsById: new Map(artists.map((a) => [a.id, a])),
    albumsById: new Map([[album.id, album]]),
    names: new LibraryNames(songs, artists),
    locale: 'en',
  }
}

function top(over: Partial<PlayHistoryTop> = {}): PlayHistoryTop {
  return { id: 'line', value: 1200, label: 'Song', ...over }
}

describe('logItem', () => {
  it('writes the count in the locale', () => {
    expect(logItem(top(), 'genres', lookup()).valueLabel).toBe('1,200')
  })

  it('links a genre by its escaped name', () => {
    expect(logItem(top({ label: 'Drum & Bass/Jungle' }), 'genres', lookup()).to).toBe(
      '/genres/Drum%20%26%20Bass%2FJungle',
    )
  })

  it("finds an imported song's cover, link and library song by its names", () => {
    const item = logItem(top({ sublabel: 'Artist' }), 'songs', lookup())

    expect(item).toMatchObject({ to: '/albums/alb', coverArtId: 'cov', artistId: 'ar' })
    expect(item.song).toBe(song)
  })

  it("keeps the log's own album and cover on a song it played itself", () => {
    const item = logItem(
      top({ sublabel: 'Artist', album_id: 'live', cover_art_id: 'live-cov' }),
      'songs',
      lookup(),
    )

    expect(item).toMatchObject({ to: '/albums/live', coverArtId: 'live-cov' })
    expect(item.song).toBe(song)
  })

  it('does not link a line the library does not have', () => {
    const item = logItem(top({ label: 'Unknown', sublabel: 'Nobody' }), 'songs', lookup())

    expect(item.to).toBeUndefined()
    expect(item.coverArtId).toBeNull()
    expect(item.song).toBeUndefined()
  })

  it("prefers the log's own ids and cover for an album, with the library's album", () => {
    const item = logItem(
      top({ label: 'Other', sublabel: 'Nobody', album_id: 'alb', cover_art_id: 'log-cover' }),
      'albums',
      lookup(),
    )

    expect(item).toMatchObject({ to: '/albums/alb', coverArtId: 'log-cover' })
    expect(item.album).toBe(album)
  })

  it('looks an album up by its names when the log has no id', () => {
    const item = logItem(top({ label: 'Record', sublabel: 'Artist' }), 'albums', lookup())
    expect(item).toMatchObject({ to: '/albums/alb', coverArtId: 'cov' })
  })

  it("takes an artist by the log's id, else by name", () => {
    const byId = logItem(top({ label: 'Renamed', artist_id: 'ar' }), 'artists', lookup())
    expect(byId).toMatchObject({ to: '/artists/ar', coverArtId: 'cover-ar', imageUrl: 'photo-ar' })

    const byName = logItem(top({ label: 'Artist' }), 'artists', lookup())
    expect(byName.artist?.id).toBe('ar')
    expect(byName.to).toBe('/artists/ar')
  })

  it('keeps an unknown artist unlinked, its art column still reserved', () => {
    const item = logItem(top({ label: 'Nobody' }), 'artists', lookup())
    expect(item.to).toBeUndefined()
    expect(item.coverArtId).toBeNull()
    expect(item.imageUrl).toBeNull()
  })

  it('drops an empty sublabel rather than showing a blank credit', () => {
    expect(logItem(top({ sublabel: '' }), 'songs', lookup()).sublabel).toBeUndefined()
  })
})

describe('logCharts', () => {
  it('builds every chart, the genres stood on their records', () => {
    const charts = logCharts(
      {
        songs: [top({ sublabel: 'Artist' })],
        artists: [top({ label: 'Artist' })],
        albums: [top({ label: 'Record', sublabel: 'Artist' })],
        genres: [top({ label: 'Rock' })],
      },
      lookup(),
    )

    expect(charts.songs[0]?.song).toBe(song)
    expect(charts.artists[0]?.artistId).toBe('ar')
    expect(charts.albums[0]?.to).toBe('/albums/alb')
    expect(charts.genres[0]?.covers).toEqual(['cov'])
  })

  it('has empty charts without an answer', () => {
    expect(logCharts(undefined, lookup())).toEqual({
      songs: [],
      artists: [],
      albums: [],
      genres: [],
    })
  })
})

describe('dayPlay', () => {
  function play(over: Partial<PlayHistoryPlay> = {}): PlayHistoryPlay {
    return {
      id: 'p1',
      ts: new Date(2026, 10, 8, 21, 15).getTime() / 1000,
      source: 'beacon',
      song_id: '',
      title: 'Song',
      artist: 'Artist',
      artist_id: '',
      album: '',
      album_id: '',
      cover_art_id: '',
      genre: '',
      duration: 0,
      ...over,
    }
  }
  const songsById = new Map([[song.id, song]])
  const names = new LibraryNames([song], [])

  it('fills an imported play in from the library', () => {
    const filled = dayPlay(play({ source: 'lastfm' }), songsById, names)

    expect(filled).toMatchObject({
      artistId: 'ar',
      albumId: 'alb',
      coverArtId: 'cov',
      album: 'Record',
      genre: 'Rock',
      duration: 200,
      source: 'lastfm',
    })
    expect(filled.time).toEqual(new Date(2026, 10, 8, 21, 15))
    expect(filled.song).toBe(song)
  })

  it("finds the library's song by id before its names", () => {
    const filled = dayPlay(play({ song_id: 'lib', title: 'Renamed' }), songsById, names)
    expect(filled.song).toBe(song)
  })

  it("keeps what the log itself knows over the library's", () => {
    const filled = dayPlay(
      play({ album: 'Live', album_id: 'live', cover_art_id: 'live-cov', duration: 99 }),
      songsById,
      names,
    )
    expect(filled).toMatchObject({
      album: 'Live',
      albumId: 'live',
      coverArtId: 'live-cov',
      duration: 99,
    })
  })

  it('leaves a play the library lacks without song, link or cover', () => {
    const missing = dayPlay(play({ title: 'Unknown', artist: 'Nobody' }), songsById, names)

    expect(missing.song).toBeUndefined()
    expect(missing.albumId).toBeUndefined()
    expect(missing.coverArtId).toBeNull()
    expect(missing.duration).toBe(0)
    expect(missing.album).toBe('')
  })
})
