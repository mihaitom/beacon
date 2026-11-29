import { describe, expect, it } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import { pickSoundsLikeYouSeeds, recencyWeight } from '../soundsLikeYou'

const NOW = Date.parse('2026-11-29T12:00:00Z')
const DAY_MS = 24 * 60 * 60 * 1000

function daysAgo(days: number): string {
  return new Date(NOW - days * DAY_MS).toISOString()
}

/** A seeded generator, so a statistical test cannot flake. */
function seededRandom(seed = 1): () => number {
  let state = seed
  return () => {
    state = (state * 1664525 + 1013904223) % 2 ** 32
    return (state + 0.5) / 2 ** 32
  }
}

function winsOf(songs: ReturnType<typeof makeSong>[], draws: number): Map<string, number> {
  const random = seededRandom()
  const wins = new Map<string, number>()
  for (let i = 0; i < draws; i++) {
    const [seed] = pickSoundsLikeYouSeeds(songs, { count: 1, now: NOW, random })
    wins.set(seed!.id, (wins.get(seed!.id) ?? 0) + 1)
  }
  return wins
}

describe('recencyWeight', () => {
  it('halves for every thirty days unplayed', () => {
    expect(recencyWeight(daysAgo(0), NOW)).toBeCloseTo(1)
    expect(recencyWeight(daysAgo(30), NOW)).toBeCloseTo(0.5)
    expect(recencyWeight(daysAgo(60), NOW)).toBeCloseTo(0.25)
  })

  it('gives a song without a last play the weight AudioMuse gives it', () => {
    expect(recencyWeight(null, NOW)).toBe(0.25)
    expect(recencyWeight('not a date', NOW)).toBe(0.5)
  })

  it('counts a play from a clock ahead of this one as today', () => {
    expect(recencyWeight(daysAgo(-3), NOW)).toBe(1)
  })
})

describe('pickSoundsLikeYouSeeds', () => {
  it('draws the asked number of different songs from the ones given', () => {
    const songs = Array.from({ length: 15 }, (_, i) =>
      makeSong(`s${i}`, { playCount: 10, lastPlayed: daysAgo(i * 10) }),
    )
    const seeds = pickSoundsLikeYouSeeds(songs, { count: 5, now: NOW })
    expect(seeds).toHaveLength(5)
    expect(new Set(seeds.map((s) => s.id)).size).toBe(5)
    expect(seeds.every((s) => songs.includes(s))).toBe(true)
  })

  it('draws what was played lately more often than what was not', () => {
    // Weights 1 and 0.125: the recent one should win about 89% of draws.
    const songs = [
      makeSong('old', { playCount: 50, lastPlayed: daysAgo(90) }),
      makeSong('recent', { playCount: 10, lastPlayed: daysAgo(0) }),
    ]
    const wins = winsOf(songs, 2000)
    expect(wins.get('recent')! / 2000).toBeGreaterThan(0.85)
    expect(wins.get('old')! / 2000).toBeGreaterThan(0.05)
  })

  it('still prefers the more recent of songs unplayed for years', () => {
    const songs = [
      makeSong('four-years', { playCount: 50, lastPlayed: daysAgo(4 * 365) }),
      makeSong('three-years', { playCount: 10, lastPlayed: daysAgo(3 * 365) }),
    ]
    expect(winsOf(songs, 200).get('three-years')).toBeGreaterThan(190)
  })
})
