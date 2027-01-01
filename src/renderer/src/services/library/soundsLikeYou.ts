import { followSongFields, pickRaw } from '@/services/library/rawPass'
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

/** How many of the most played songs the seeds are drawn from. Far more
 * than Home's top-songs row: the recency weight can only favour what is
 * listened to now if it is in the pool, and a song that has been on repeat
 * for a few weeks rarely has the play count of an old favourite yet. */
export const SEED_POOL_SIZE = 50
/** AudioMuse's cap for its Navidrome seed pool, for the same reason: one
 * album played through again and again would otherwise fill the pool. */
export const MAX_PER_ALBUM = 3

/** The songs "Sounds like you" draws its seeds from: the most played ones,
 * at most MAX_PER_ALBUM of any album. */
export function soundsLikeYouPool(songs: Song[]): Song[] {
  followSongFields(['playCount'])
  return pickRaw(songs, poolOf)
}

function poolOf(songs: Song[]): Song[] {
  const perAlbum = new Map<string, number>()
  const pool: Song[] = []
  const byPlays = songs
    .filter((song) => song.playCount > 0)
    .sort((a, b) => b.playCount - a.playCount)
  for (const song of byPlays) {
    if (pool.length >= SEED_POOL_SIZE) break
    const album = song.albumId || song.album.toLowerCase()
    const count = perAlbum.get(album) ?? 0
    if (count >= MAX_PER_ALBUM) continue
    perAlbum.set(album, count + 1)
    pool.push(song)
  }
  return pool
}

export interface SeedOptions {
  count: number
  now?: number
  random?: () => number
}

/** "Sounds like you"'s seeds: a draw from soundsLikeYouPool(), weighted by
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
