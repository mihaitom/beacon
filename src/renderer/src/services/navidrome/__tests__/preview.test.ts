import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Album, Artist, Song } from '@/types/library'
import { previewRules, type PreviewContext } from '../preview'
import { parseRules } from '../smartRules'

const NOW = Date.parse('2026-10-11T12:00:00Z')
const context: PreviewContext = { now: NOW }

function ids(json: unknown, catalogue: Song[], extra: Partial<PreviewContext> = {}): string[] {
  return previewRules(parseRules(json), catalogue, { ...context, ...extra }).songs.map(
    (song) => song.id,
  )
}

const kindOfBlue = makeSong('kob', {
  title: 'So What',
  artist: 'Miles Davis',
  album: 'Kind of Blue',
  genre: 'Jazz',
  year: 1959,
  starred: true,
  rating: 5,
  playCount: 40,
  bpm: 136,
  format: 'flac',
  added: '2020-03-01T10:00:00Z',
  lastPlayed: '2026-10-01T20:00:00Z',
})
const duet = makeSong('duet', {
  title: 'Under Pressure',
  artist: 'Queen & David Bowie',
  album: 'Hot Space',
  genre: 'Rock',
  year: 1982,
  playCount: 3,
  format: 'mp3',
  added: '2026-10-05T10:00:00Z',
  lastPlayed: '2025-01-01T10:00:00Z',
})
const neverPlayed = makeSong('new', {
  title: 'Untitled',
  artist: 'Nobody',
  album: '',
  genre: null,
  year: null,
  added: '2026-10-10T10:00:00Z',
  lastPlayed: null,
})
const catalogue = [kindOfBlue, duet, neverPlayed]

describe('text rules', () => {
  it.each([
    [{ contains: { genre: 'JAZ' } }, ['kob']],
    [{ notContains: { genre: 'jazz' } }, ['duet', 'new']],
    [{ is: { album: 'kind of blue' } }, ['kob']],
    [{ isNot: { album: 'Kind of Blue' } }, ['duet', 'new']],
    [{ startsWith: { title: 'under' } }, ['duet']],
    [{ endsWith: { title: 'what' } }, ['kob']],
    [{ is: { filetype: 'MP3' } }, ['duet']],
  ])('%j picks %j', (rule, expected) => {
    expect(ids({ all: [rule] }, catalogue)).toEqual(expected)
  })

  it('looks at every genre of a song, not only the first', () => {
    const trance = makeSong('psy', { genre: 'Electronic', genres: ['Electronic', 'Psytrance'] })
    expect(ids({ all: [{ is: { genre: 'psytrance' } }] }, [trance])).toEqual(['psy'])
    expect(ids({ all: [{ isNot: { genre: 'psytrance' } }] }, [trance])).toEqual([])
  })

  it('finds each performer of a shared credit, as Navidrome does', () => {
    expect(ids({ all: [{ is: { artist: 'David Bowie' } }] }, catalogue)).toEqual(['duet'])
  })
})

describe('number rules', () => {
  it.each([
    [{ gt: { rating: 3 } }, ['kob']],
    [{ lt: { playcount: 5 } }, ['duet', 'new']],
    [{ is: { year: 1982 } }, ['duet']],
    [{ inTheRange: { year: [1950, 1960] } }, ['kob']],
    [{ inTheRange: { year: [1959, 1959] } }, ['kob']],
  ])('%j picks %j', (rule, expected) => {
    expect(ids({ all: [rule] }, catalogue)).toEqual(expected)
  })

  it('never matches a comparison with a song that has no value, like SQL', () => {
    const preview = previewRules(
      parseRules({ all: [{ isNot: { year: 1959 } }] }),
      catalogue,
      context,
    )

    expect(preview.songs.map((song) => song.id)).toEqual(['duet'])
    // A definite no, not a song left in doubt.
    expect(preview.uncertain).toBe(0)
  })
})

describe('date rules', () => {
  it('counts whole days back for "in the last"', () => {
    expect(ids({ all: [{ inTheLast: { dateadded: 7 } }] }, catalogue)).toEqual(['duet', 'new'])
  })

  it('includes what never happened in "not in the last", as Navidrome does', () => {
    expect(ids({ all: [{ notInTheLast: { lastplayed: 30 } }] }, catalogue)).toEqual(['duet', 'new'])
  })

  it('compares before and after by day', () => {
    expect(ids({ all: [{ before: { dateadded: '2021-01-01' } }] }, catalogue)).toEqual(['kob'])
    expect(ids({ all: [{ after: { lastplayed: '2026-01-01' } }] }, catalogue)).toEqual(['kob'])
  })
})

describe('other rules', () => {
  it('reads loved from the favourite flag', () => {
    expect(ids({ all: [{ is: { loved: true } }] }, catalogue)).toEqual(['kob'])
    expect(ids({ all: [{ is: { loved: false } }] }, catalogue)).toEqual(['duet', 'new'])
  })

  it.each([
    [{ isMissing: { genre: true } }, ['new']],
    [{ isPresent: { genre: true } }, ['duet', 'kob']],
    [{ isMissing: { album: true } }, ['new']],
    [{ isMissing: { bpm: true } }, ['new', 'duet']],
  ])('%j picks %j', (rule, expected) => {
    expect(ids({ all: [rule] }, catalogue).sort()).toEqual([...expected].sort())
  })

  it('reads a playlist rule from the songs it was given', () => {
    const playlistSongs = new Map([['pl-1', new Set(['duet'])]])

    expect(ids({ all: [{ inPlaylist: { id: 'pl-1' } }] }, catalogue, { playlistSongs })).toEqual([
      'duet',
    ])
    expect(
      ids({ all: [{ notInPlaylist: { id: 'pl-1' } }] }, catalogue, { playlistSongs }).sort(),
    ).toEqual(['kob', 'new'])
  })
})

describe('what the preview cannot tell', () => {
  it.each([
    ['the album artist', { contains: { albumartist: 'Miles' } }],
    ['the compilation flag', { is: { compilation: true } }],
    ['a rule it does not know', { contains: { mood: 'calm' } }],
    ['a playlist whose songs it was not given', { inPlaylist: { id: 'unknown' } }],
  ])('counts songs apart for %s instead of guessing', (_label, rule) => {
    const preview = previewRules(parseRules({ all: [rule] }), catalogue, context)

    expect(preview.matched).toBe(0)
    expect(preview.uncertain).toBe(3)
  })

  it('lets a definite "no" settle an all-rule despite an unknown part', () => {
    const rules = parseRules({ all: [{ is: { loved: true } }, { is: { compilation: true } }] })

    const preview = previewRules(rules, catalogue, context)

    // Only the loved song is left in doubt; the other two are definitely out.
    expect(preview).toMatchObject({ matched: 0, uncertain: 1 })
  })

  it('lets a definite "yes" settle an any-rule despite an unknown part', () => {
    const rules = parseRules({ any: [{ is: { loved: true } }, { is: { compilation: true } }] })

    expect(previewRules(rules, catalogue, context)).toMatchObject({ matched: 1, uncertain: 2 })
  })
})

describe('groups', () => {
  it('combines a group under the top-level rule', () => {
    const json = {
      all: [
        { gt: { year: 1950 } },
        { any: [{ contains: { genre: 'jazz' } }, { lt: { playcount: 5 } }] },
      ],
    }

    expect(ids(json, catalogue)).toEqual(['kob', 'duet'])
  })
})

describe('order and size', () => {
  it('sorts by title when the rules name no order, as Navidrome does', () => {
    expect(ids({ all: [] }, catalogue)).toEqual(['kob', 'duet', 'new'])
  })

  it('sorts by the field asked for, in either direction, empty values last', () => {
    // The song without a year first in, so it has to be moved.
    const shuffled = [neverPlayed, kindOfBlue, duet]

    expect(ids({ all: [], sort: 'year' }, shuffled)).toEqual(['kob', 'duet', 'new'])
    expect(ids({ all: [], sort: '-year' }, shuffled)).toEqual(['duet', 'kob', 'new'])
  })

  it('sorts names like the server: no article, an album in track order', () => {
    const song = (id: string, title: string, artist: string, album: string, track: number) =>
      makeSong(id, { title, artist, album, albumId: album, discNumber: 1, trackNumber: track })
    const songs = [
      song('w2', 'The End', 'The Beatles', 'The White Album', 2),
      song('w1', 'Zoo', 'The Beatles', 'The White Album', 1),
      song('cure', 'Élan', 'The Cure', 'Wish', 1),
      song('abba', 'Fernando', 'ABBA', 'Arrival', 1),
    ]

    expect(ids({ all: [], sort: 'artist' }, songs)).toEqual(['abba', 'w1', 'w2', 'cure'])
    expect(ids({ all: [], sort: 'album' }, songs)).toEqual(['abba', 'w1', 'w2', 'cure'])
    expect(ids({ all: [], sort: '-album' }, songs)).toEqual(['cure', 'w2', 'w1', 'abba'])
    // Neither server leaves the article out of a title.
    expect(ids({ all: [], sort: 'title' }, songs)).toEqual(['cure', 'abba', 'w2', 'w1'])
  })

  it('sorts by what only the album and the artist know', () => {
    const album = (id: string, artist: string, name: string, year: number) =>
      ({ id, artist, name, year }) as Album
    const albums = [
      album('late', 'The Zombies', 'Odessey', 1998),
      album('early', 'The Zombies', 'Odessey', 1968),
      album('mix', 'Alpha', 'Sampler', 2000),
    ]
    const artists = [{ id: 'z', name: 'The Zombies', sortName: 'zombies' } as Artist]
    const song = (id: string, albumId: string, overrides: Partial<Song> = {}) =>
      makeSong(id, {
        albumId,
        album: albums.find((a) => a.id === albumId)!.name,
        artist: 'The Zombies',
        artistId: 'z',
        ...overrides,
      })
    const songs = [
      song('late1', 'late'),
      // One credit of several: the server goes by its first artist.
      song('early2', 'early', { trackNumber: 2, artist: 'The Zombies & Guest' }),
      song('early1', 'early'),
      song('mix1', 'mix'),
    ]
    const sorted = (sort: string) => ids({ all: [], sort }, songs, { albums, artists })

    expect(sorted('albumartist')).toEqual(['mix1', 'early1', 'early2', 'late1'])
    expect(sorted('-albumartist')).toEqual(['late1', 'early2', 'early1', 'mix1'])
    expect(sorted('artist')).toEqual(['early1', 'early2', 'late1', 'mix1'])
  })

  it('settles an album without track numbers by artist, then title', () => {
    const song = (id: string, artist: string, title: string) =>
      makeSong(id, { artist, title, trackNumber: null, discNumber: null })
    const songs = [
      song('b2', 'Beta', 'Two'),
      song('b1', 'Beta', 'One'),
      song('a', 'The Alpha', 'Zoo'),
    ]

    expect(ids({ all: [], sort: 'album' }, songs)).toEqual(['a', 'b1', 'b2'])
  })

  it('keeps a random order stable while the rules are being edited', () => {
    const first = ids({ all: [], sort: 'random' }, catalogue)

    expect(ids({ all: [], sort: 'random' }, [...catalogue].reverse())).toEqual(first)
  })

  it('cuts to the limit after sorting but counts every match', () => {
    const preview = previewRules(
      parseRules({ all: [], sort: '-playcount', limit: 1 }),
      catalogue,
      context,
    )

    expect(preview.songs.map((song) => song.id)).toEqual(['kob'])
    expect(preview.matched).toBe(3)
  })
})

describe('an empty result', () => {
  it('names the rule that emptied it', () => {
    const rules = parseRules({ all: [{ is: { loved: true } }, { contains: { genre: 'polka' } }] })

    expect(previewRules(rules, catalogue, context).emptiedBy).toBe(rules.children[1]!.key)
  })

  it('names none while songs still match', () => {
    const rules = parseRules({ all: [{ is: { loved: true } }] })

    expect(previewRules(rules, catalogue, context).emptiedBy).toBeNull()
  })

  it('names none when the rules only clash in combination', () => {
    const rules = parseRules({ all: [{ is: { loved: true } }, { is: { year: 1982 } }] })

    const preview = previewRules(rules, catalogue, context)

    expect(preview.songs).toEqual([])
    expect(preview.emptiedBy).toBeNull()
  })
})

describe('days in local time', () => {
  // A zone away from UTC wherever the suite runs (CI is in UTC, where a
  // day counted in UTC and one counted locally are the same). Node reads a
  // changed TZ at once.
  const zone = process.env.TZ
  beforeAll(() => {
    process.env.TZ = 'America/New_York'
  })
  afterAll(() => {
    if (zone === undefined) delete process.env.TZ
    else process.env.TZ = zone
  })

  it('counts "in the last" from local midnight, as the server does', () => {
    // Shortly after midnight local time: yesterday's songs are inside
    // "the last 1 day" wherever the clock is.
    const now = new Date(2026, 11, 14, 0, 30).getTime()
    const yesterdayEvening = new Date(2026, 11, 13, 23, 0).toISOString()
    const twoDaysAgo = new Date(2026, 11, 12, 23, 0).toISOString()
    const songs = [
      { ...catalogue[0]!, id: 'yesterday', added: yesterdayEvening },
      { ...catalogue[0]!, id: 'before', added: twoDaysAgo },
    ]
    expect(ids({ all: [{ inTheLast: { dateadded: 1 } }] }, songs, { now })).toEqual(['yesterday'])
  })

  it('reads a rule’s date as local midnight', () => {
    const at = (y: number, m: number, d: number, h: number, min = 0) =>
      new Date(y, m - 1, d, h, min).toISOString()
    const songs = [
      { ...catalogue[0]!, id: 'newYearsEve', added: at(2023, 12, 31, 23, 59) },
      { ...catalogue[0]!, id: 'newYear', added: at(2024, 1, 1, 0, 1) },
      { ...catalogue[0]!, id: 'aprilEnd', added: at(2024, 4, 30, 23, 30) },
      { ...catalogue[0]!, id: 'mayFirst', added: at(2024, 5, 1, 0, 30) },
    ]
    expect(ids({ all: [{ before: { dateadded: '2024-01-01' } }] }, songs)).toEqual(['newYearsEve'])
    expect(ids({ all: [{ after: { dateadded: '2024-05-01' } }] }, songs)).toEqual(['mayFirst'])
  })
})
