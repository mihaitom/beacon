import { describe, expect, it } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Album, Artist, Song } from '@/types/library'
import {
  topAlbums,
  topArtists,
  topGenres,
  topSongs,
  withCrate,
  withMovement,
  type ChartItem,
  type RankingInput,
} from '../statsCharts'

const input = (songs: Song[], recentPlays: Record<string, number> | null = null): RankingInput => ({
  songs,
  locale: 'en',
  recentPlays,
})

const artist = (id: string, over: Partial<Artist> = {}): Artist =>
  ({ id, name: id, coverArtId: `cover-${id}`, imageUrl: null, ...over }) as Artist

describe('topSongs', () => {
  it('ranks songs by their own play count and links to the album', () => {
    const items = topSongs(
      input([
        makeSong('quiet', { playCount: 0 }),
        makeSong('mid', { playCount: 3 }),
        makeSong('loud', { playCount: 1200, albumId: 'alb-9' }),
      ]),
    )

    expect(items.map((item) => item.id)).toEqual(['loud', 'mid'])
    // There is no standalone song page in this app.
    expect(items[0]?.to).toBe('/albums/alb-9')
    expect(items[0]?.valueLabel).toBe('1,200')
  })

  it('leaves the library in its own order', () => {
    const songs = [makeSong('a', { playCount: 1 }), makeSong('b', { playCount: 5 })]
    topSongs(input(songs))
    expect(songs.map((song) => song.id)).toEqual(['a', 'b'])
  })

  it('keeps only the top of a long list', () => {
    const songs = Array.from({ length: 30 }, (_, i) => makeSong(`${i}`, { playCount: i + 1 }))
    const items = topSongs(input(songs))
    expect(items.length).toBeLessThan(songs.length)
    // Whatever the cut, what is left is the most played.
    expect(items[0]?.id).toBe('29')
    expect(items.every((item) => item.value > 30 - items.length)).toBe(true)
  })
})

describe('topArtists', () => {
  it('sums plays across every song of the same artist', () => {
    const items = topArtists(
      input([
        makeSong('1', { artistId: 'a', artist: 'A', playCount: 3 }),
        makeSong('2', { artistId: 'a', artist: 'A', playCount: 4 }),
        makeSong('3', { artistId: 'b', artist: 'B', playCount: 5 }),
      ]),
      new Map(),
    )

    // A totals 7 and must outrank B's single 5 — a ranking that compared
    // per-song counts would put B first.
    expect(items.map((i) => [i.label, i.value])).toEqual([
      ['A', 7],
      ['B', 5],
    ])
  })

  it('leaves out songs with no artist instead of making a null bucket', () => {
    const items = topArtists(
      input([
        makeSong('1', { artistId: '', artist: '', playCount: 9 }),
        makeSong('2', { artistId: 'a', artist: 'A', playCount: 1 }),
      ]),
      new Map(),
    )
    expect(items.map((item) => item.id)).toEqual(['a'])
  })

  it('leaves out artists nobody ever played', () => {
    const items = topArtists(
      input([
        makeSong('1', { artistId: 'a', artist: 'A', playCount: 0 }),
        makeSong('2', { artistId: 'b', artist: 'B', playCount: 2 }),
      ]),
      new Map(),
    )
    expect(items.map((item) => item.id)).toEqual(['b'])
  })

  it("takes name and art from the artist, not from a song's credit or album", () => {
    const items = topArtists(
      input([
        makeSong('1', { artistId: 'a', artist: 'A, B & C', playCount: 2, coverArtId: 'album' }),
      ]),
      new Map([['a', artist('a', { name: 'A', imageUrl: 'photo' })]]),
    )

    expect(items[0]).toMatchObject({
      label: 'A',
      artistId: 'a',
      coverArtId: 'cover-a',
      imageUrl: 'photo',
      to: '/artists/a',
    })
    expect(items[0]?.artist?.id).toBe('a')
  })

  it('falls back on the credit, with art null rather than undefined, while artists load', () => {
    const items = topArtists(
      input([makeSong('1', { artistId: 'a', artist: 'A', playCount: 2 })]),
      new Map(),
    )

    expect(items[0]?.label).toBe('A')
    // null keeps the chart's art column reserved; undefined would drop it
    // and make the whole row reflow once artists arrive.
    expect(items[0]?.coverArtId).toBeNull()
    expect(items[0]?.imageUrl).toBeNull()
  })
})

describe('topAlbums', () => {
  it('carries the album, its cover and its link', () => {
    const album = { id: 'alb', name: 'Alb' } as Album
    const items = topAlbums(
      input([
        makeSong('1', { albumId: 'alb', album: 'Alb', playCount: 3, coverArtId: 'c1' }),
        makeSong('2', { albumId: 'alb', album: 'Alb', playCount: 1, coverArtId: 'c1' }),
      ]),
      new Map([['alb', album]]),
    )

    expect(items[0]).toMatchObject({ id: 'alb', value: 4, coverArtId: 'c1', to: '/albums/alb' })
    expect(items[0]?.album).toBe(album)
  })
})

describe('topGenres', () => {
  it('escapes a genre name in the link it builds', () => {
    const items = topGenres(input([makeSong('1', { genre: 'Drum & Bass/Jungle', playCount: 4 })]))

    // An unescaped name would produce a path segment with a stray slash.
    expect(items[0]?.to).toBe('/genres/Drum%20%26%20Bass%2FJungle')
  })

  it('has no artwork column and no bucket for untagged songs', () => {
    const items = topGenres(
      input([
        makeSong('1', { genre: 'Rock', playCount: 3, coverArtId: 'c1' }),
        makeSong('2', { genre: null, playCount: 9 }),
      ]),
    )

    expect(items.map((item) => item.id)).toEqual(['Rock'])
    expect(items[0]?.coverArtId).toBeUndefined()
  })
})

describe('movement', () => {
  const songs = [
    makeSong('old', { artistId: 'x', playCount: 10 }),
    makeSong('new', { artistId: 'y', playCount: 12 }),
  ]

  it('marks each line with its climb once the log reaches back far enough', () => {
    const items = topSongs(input(songs, { new: 8 }))
    expect(Object.fromEntries(items.map((item) => [item.id, item.move]))).toEqual({
      new: 1,
      old: -1,
    })
  })

  it('groups the climb the way the ranking groups', () => {
    const items = topArtists(input(songs, { new: 8 }), new Map())
    expect(items.find((item) => item.id === 'y')?.move).toBe(1)
  })

  it('says nothing while the log is too short', () => {
    const items = topSongs(input(songs, null))
    expect(items.every((item) => item.move === undefined)).toBe(true)
  })

  it('leaves the lines alone without recent plays', () => {
    const items: ChartItem[] = [{ id: 'a', label: 'A', value: 1, valueLabel: '1' }]
    expect(withMovement(items, songs, null, (song) => song.id)).toBe(items)
  })
})

describe('withCrate', () => {
  const line = (label: string): ChartItem => ({ id: label, label, value: 1, valueLabel: '1' })

  it('stands the number one genre on its records, the most played in front', () => {
    const items = withCrate(
      [line('Rock'), line('Jazz')],
      [
        makeSong('1', { genre: 'Rock', coverArtId: 'loud', playCount: 9 }),
        makeSong('2', { genre: 'Rock', coverArtId: 'middle', playCount: 3 }),
        // A record's songs add up, tagged in whatever case.
        makeSong('3', { genre: 'Rock', coverArtId: 'summed', playCount: 1 }),
        makeSong('4', { genre: 'rock', coverArtId: 'summed', playCount: 5 }),
        makeSong('5', { genre: 'Rock', coverArtId: null, playCount: 50 }),
        makeSong('6', { genre: 'Jazz', coverArtId: 'other', playCount: 2 }),
      ],
    )

    expect(items[0]?.covers).toEqual(['loud', 'summed', 'middle'])
    expect(items[1]?.covers).toBeUndefined()
  })

  it('leaves an empty chart empty', () => {
    expect(withCrate([], [makeSong('1', { genre: 'Rock' })])).toEqual([])
  })
})
