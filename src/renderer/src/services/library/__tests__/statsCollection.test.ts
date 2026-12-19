import { describe, expect, it } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Song } from '@/types/library'
import {
  audioQuality,
  collectionFacts,
  collectionTotals,
  decadeBreakdown,
  formatBreakdown,
  listeningTotals,
  qualityBreakdown,
  ratings,
  type ShareBase,
} from '../statsCollection'
import type { Translate } from '../statsFormat'

const t: Translate = (key, params) => `${key} ${JSON.stringify(params ?? {})}`
const base = (librarySize: number): ShareBase => ({ librarySize, locale: 'en' })
const counts = (items: { id: string; value: number }[]) =>
  Object.fromEntries(items.map((item) => [item.id, item.value]))

describe('audioQuality', () => {
  it('splits lossless into CD and Hi-Res by bit depth and sample rate', () => {
    expect(audioQuality(makeSong('cd', { format: 'flac', bitDepth: 16, sampleRate: 44100 }))).toBe(
      'lossless',
    )
    expect(audioQuality(makeSong('deep', { format: 'flac', bitDepth: 24 }))).toBe('hires')
    expect(audioQuality(makeSong('fast', { format: 'flac', sampleRate: 96000 }))).toBe('hires')
    // 48 kHz is DVD/studio standard, not Hi-Res on its own.
    expect(audioQuality(makeSong('dvd', { format: 'flac', bitDepth: 16, sampleRate: 48000 }))).toBe(
      'lossless',
    )
  })

  it('reads the format case-insensitively', () => {
    expect(audioQuality(makeSong('1', { format: 'FLAC' }))).toBe('lossless')
    expect(audioQuality(makeSong('2', { format: 'MP3' }))).toBe('lossy')
  })

  it('tells ALAC from AAC inside .m4a by bitrate', () => {
    expect(audioQuality(makeSong('aac', { format: 'm4a', bitRate: 256 }))).toBe('lossy')
    expect(audioQuality(makeSong('alac', { format: 'm4a', bitRate: 900 }))).toBe('lossless')
    expect(audioQuality(makeSong('unknown', { format: 'm4a', bitRate: undefined }))).toBe('lossy')
  })

  it('counts DSD as Hi-Res and knows nothing without a format', () => {
    expect(audioQuality(makeSong('dsd', { format: 'dsf', bitDepth: 1 }))).toBe('hires')
    expect(audioQuality(makeSong('x', { format: null }))).toBeNull()
  })
})

describe('collectionTotals', () => {
  it('counts distinct artists, albums and genres', () => {
    const totals = collectionTotals([
      makeSong('1', { artistId: 'a', albumId: 'x', genre: 'Rock' }),
      makeSong('2', { artistId: 'a', albumId: 'y', genre: 'Rock' }),
      makeSong('3', { artistId: 'b', albumId: 'y', genre: 'Jazz' }),
    ])

    expect(totals).toMatchObject({ songs: 3, artists: 2, albums: 2, genres: 2 })
  })

  it('does not count a missing id or genre as its own entry', () => {
    const totals = collectionTotals([
      makeSong('1', { artistId: 'a', albumId: 'x', genre: 'Rock' }),
      makeSong('2', { artistId: '', albumId: '', genre: null }),
    ])

    expect(totals).toMatchObject({ artists: 1, albums: 1, genres: 1 })
  })

  it('sums durations and file sizes, a missing one as zero', () => {
    const partial = { ...makeSong('1'), duration: undefined, size: null } as unknown as Song
    const totals = collectionTotals([partial, makeSong('2', { duration: 60, size: 1000 })])

    expect(totals.duration).toBe(60)
    expect(totals.bytes).toBe(1000)
  })

  it('survives an empty library', () => {
    expect(collectionTotals([])).toEqual({
      songs: 0,
      artists: 0,
      albums: 0,
      genres: 0,
      duration: 0,
      bytes: 0,
    })
  })
})

describe('listeningTotals', () => {
  it('estimates listening time as duration times plays', () => {
    const totals = listeningTotals([
      makeSong('1', { duration: 100, playCount: 3 }),
      makeSong('2', { duration: 50, playCount: 2 }),
    ])

    expect(totals).toEqual({ plays: 5, seconds: 400, played: 2 })
  })

  it('counts songs played, not plays', () => {
    const totals = listeningTotals([
      makeSong('1', { playCount: 5 }),
      makeSong('2', { playCount: 0 }),
      makeSong('3', { playCount: 1 }),
    ])

    expect(totals.played).toBe(2)
  })

  it('treats fields a server left out as zero rather than producing NaN', () => {
    const partial = { ...makeSong('1'), duration: undefined, playCount: undefined }
    const totals = listeningTotals([
      partial as unknown as Song,
      makeSong('2', { duration: 60, playCount: 1 }),
    ])

    expect(totals).toEqual({ plays: 1, seconds: 60, played: 1 })
  })
})

describe('ratings', () => {
  it('averages over rated songs only', () => {
    // Unrated songs are 0 in the model; counting them would drag this to 2.7.
    expect(
      ratings([makeSong('1', { rating: 5 }), makeSong('2', { rating: 3 }), makeSong('3')]),
    ).toEqual({ count: 2, average: 4 })
  })

  it('has nothing to average without a rating', () => {
    expect(ratings([makeSong('1')])).toEqual({ count: 0, average: 0 })
  })
})

describe('collectionFacts', () => {
  const totals = collectionTotals([makeSong('1', { size: 2000 })])
  const labels = (facts: { label: string }[]) => facts.map((fact) => fact.label.split(' ')[0])

  it('shows storage only when the server reports sizes', () => {
    expect(labels(collectionFacts(totals, null, 'en', t))).toContain('stats.storage')
    const unsized = collectionTotals([makeSong('1')])
    expect(labels(collectionFacts(unsized, null, 'en', t))).not.toContain('stats.storage')
  })

  it("leaves favourites and ratings off someone else's page", () => {
    const shown = labels(collectionFacts(totals, null, 'en', t))
    expect(shown).not.toContain('stats.favoriteSongs')
    expect(shown).not.toContain('stats.averageRating')
  })

  it('shows the own favourites, and an average only once something is rated', () => {
    const unrated = labels(
      collectionFacts(totals, { favourites: 3, ratings: { count: 0, average: 0 } }, 'en', t),
    )
    expect(unrated).toContain('stats.favoriteSongs')
    expect(unrated).not.toContain('stats.averageRating')

    const rated = collectionFacts(
      totals,
      { favourites: 3, ratings: { count: 2, average: 4.5 } },
      'en',
      t,
    )
    expect(rated.find((fact) => fact.label.startsWith('stats.averageRating'))?.value).toBe('4.5 ★')
  })

  it('writes figures in the locale and the duration in its largest unit', () => {
    const big = collectionTotals(
      Array.from({ length: 1200 }, (_, i) => makeSong(`${i}`, { duration: 3600 })),
    )
    const facts = collectionFacts(big, null, 'de', t)
    expect(facts.find((fact) => fact.label.startsWith('stats.songs'))?.value).toBe('1.200')
    expect(facts.find((fact) => fact.label.startsWith('stats.libraryDuration'))?.value).toBe(
      t('stats.days', { days: 50, hours: 0 }),
    )
  })
})

describe('formatBreakdown', () => {
  it('folds formats together case-insensitively, most common first', () => {
    const items = formatBreakdown(
      [
        makeSong('1', { format: 'mp3' }),
        makeSong('2', { format: 'flac' }),
        makeSong('3', { format: 'FLAC' }),
      ],
      base(3),
    )

    expect(items.map((i) => [i.label, i.value])).toEqual([
      ['FLAC', 2],
      ['MP3', 1],
    ])
  })

  it('labels an untagged format rather than dropping the song', () => {
    const items = formatBreakdown([makeSong('1', { format: '' })], base(1))
    expect(items[0]?.label).toBe('—')
    expect(items[0]?.valueLabel).toBe('100%')
  })

  it('reports shares of the whole library, not of the rows counted', () => {
    const items = formatBreakdown(
      [makeSong('1', { format: 'flac' }), makeSong('2', { format: 'flac' })],
      base(4),
    )
    expect(items[0]?.valueLabel).toBe('50%')
  })

  it('survives an empty library without dividing by zero', () => {
    expect(formatBreakdown([], base(0))).toEqual([])
    expect(formatBreakdown([makeSong('1')], base(0))[0]?.valueLabel).toBe('100%')
  })
})

describe('qualityBreakdown', () => {
  it('counts each quality and leaves out songs with no format', () => {
    const items = qualityBreakdown(
      [
        makeSong('cd', { format: 'flac', bitDepth: 16 }),
        makeSong('deep', { format: 'flac', bitDepth: 24 }),
        makeSong('mp3', { format: 'mp3' }),
        makeSong('mp3b', { format: 'mp3' }),
        makeSong('x', { format: null }),
      ],
      base(5),
      t,
    )

    expect(counts(items)).toEqual({ hires: 1, lossless: 1, lossy: 2 })
    expect(items.find((item) => item.id === 'lossy')?.label).toBe(t('stats.quality.lossy'))
  })

  it('survives an empty library', () => {
    expect(qualityBreakdown([], base(0), t)).toEqual([])
  })
})

describe('decadeBreakdown', () => {
  it('groups years into decades, oldest first', () => {
    const items = decadeBreakdown(
      [makeSong('1', { year: 2000 }), makeSong('2', { year: 1999 }), makeSong('3', { year: 1990 })],
      base(3),
      t,
    )

    // 1999 belongs to the 1990s, 2000 starts the next one.
    expect(items.map((i) => [i.id, i.value])).toEqual([
      ['1990', 2],
      ['2000', 1],
    ])
    expect(items[0]?.label).toBe(t('stats.decade', { decade: 1990 }))
  })

  it('omits untagged years instead of inventing an unknown decade', () => {
    const items = decadeBreakdown(
      [makeSong('1', { year: 1985 }), makeSong('2', { year: 0 })],
      base(2),
      t,
    )
    expect(items.map((item) => item.id)).toEqual(['1980'])
  })
})
