import type { Song } from '@/types/library'

const DAY_MS = 24 * 60 * 60 * 1000

/** AudioMuse's Sonic Fingerprint weights its seeds the same way: a song
 * counts half as much for every month it has gone unplayed. */
export const RECENCY_HALF_LIFE_DAYS = 30
const NO_DATE_WEIGHT = 0.25
const BAD_DATE_WEIGHT = 0.5

/** How much a song's last play still says about what someone listens to
 * now: 1 for today, halving every RECENCY_HALF_LIFE_DAYS. */
export function recencyWeight(lastPlayed: string | null | undefined, now: number): number {
  if (!lastPlayed) return NO_DATE_WEIGHT
  const playedAt = Date.parse(lastPlayed)
  if (Number.isNaN(playedAt)) return BAD_DATE_WEIGHT
  const days = Math.max(0, (now - playedAt) / DAY_MS)
  return 0.5 ** (days / RECENCY_HALF_LIFE_DAYS)
}

export interface SeedOptions {
  count: number
  now?: number
  random?: () => number
}

/** "Sounds like you"'s seeds: a draw from the most played songs, weighted by
 * recencyWeight(). AudioMuse's Alchemy takes no weight per song, so the
 * weight decides which songs are drawn instead of how much each one counts
 * in the blend. */
export function pickSoundsLikeYouSeeds(songs: Song[], options: SeedOptions): Song[] {
  const now = options.now ?? Date.now()
  const random = options.random ?? Math.random
  // Efraimidis-Spirakis, in log space: a weight of a song unplayed for years
  // is small enough that random() ** (1 / weight) is 0 for all of them, and
  // their weights relative to each other would be lost.
  return songs
    .map((song) => ({ song, key: Math.log(random()) / recencyWeight(song.lastPlayed, now) }))
    .sort((a, b) => b.key - a.key)
    .slice(0, options.count)
    .map(({ song }) => song)
}
