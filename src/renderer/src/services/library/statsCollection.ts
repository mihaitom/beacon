import type { Song } from '@/types/library'
import type { ChartItem } from './statsCharts'
import {
  formatBigDuration,
  formatBytes,
  formatNumber,
  formatRating,
  formatShare,
  type Translate,
} from './statsFormat'

/** The Stats page's figures about the collection itself and how much of it
 * has been heard. */

export type AudioQuality = 'hires' | 'lossless' | 'lossy'

const QUALITY_ORDER: AudioQuality[] = ['hires', 'lossless', 'lossy']
const LOSSLESS_FORMATS = new Set(['flac', 'alac', 'wav', 'aif', 'aiff', 'ape', 'wv', 'tta'])
const DSD_FORMATS = new Set(['dsf', 'dff'])
// ALAC ships as .m4a just like AAC, so the suffix alone can't tell them
// apart. AAC tops out at 320 kbps in practice, ALAC of CD audio rarely goes
// below ~600 - anything past this is lossless.
const ALAC_MIN_BITRATE = 500

export interface CollectionTotals {
  songs: number
  artists: number
  albums: number
  genres: number
  /** Seconds, every song once. */
  duration: number
  bytes: number
}

export interface ListeningTotals {
  plays: number
  /** duration × playCount is an estimate: a play counts once past the
   * scrobble threshold, not necessarily start to finish. */
  seconds: number
  /** Songs played at least once. */
  played: number
}

export interface Ratings {
  count: number
  average: number
}

export interface CollectionFact {
  value: string
  label: string
}

/** Hi-Res means more than CD: past 16 bit or past 48 kHz. Null when the
 * server reports no format at all. */
export function audioQuality(song: Song): AudioQuality | null {
  const format = song.format?.toLowerCase()
  if (!format) return null
  if (DSD_FORMATS.has(format)) return 'hires'
  const lossless =
    LOSSLESS_FORMATS.has(format) || (format === 'm4a' && (song.bitRate ?? 0) >= ALAC_MIN_BITRATE)
  if (!lossless) return 'lossy'
  return (song.bitDepth ?? 0) > 16 || (song.sampleRate ?? 0) > 48000 ? 'hires' : 'lossless'
}

function distinct(values: (string | null | undefined)[]): number {
  return new Set(values.filter(Boolean)).size
}

/** A field a server left out counts as zero, never as NaN. */
export function collectionTotals(songs: Song[]): CollectionTotals {
  return {
    songs: songs.length,
    artists: distinct(songs.map((song) => song.artistId)),
    albums: distinct(songs.map((song) => song.albumId)),
    genres: distinct(songs.map((song) => song.genre)),
    duration: songs.reduce((sum, song) => sum + (song.duration || 0), 0),
    bytes: songs.reduce((sum, song) => sum + (song.size || 0), 0),
  }
}

export function listeningTotals(songs: Song[]): ListeningTotals {
  return {
    plays: songs.reduce((sum, song) => sum + (song.playCount || 0), 0),
    seconds: songs.reduce((sum, song) => sum + (song.duration || 0) * (song.playCount || 0), 0),
    played: songs.filter((song) => (song.playCount || 0) > 0).length,
  }
}

/** Over rated songs only: an unrated one is 0 in the model. */
export function ratings(songs: Song[]): Ratings {
  const rated = songs.filter((song) => song.rating > 0)
  if (rated.length === 0) return { count: 0, average: 0 }
  const total = rated.reduce((sum, song) => sum + song.rating, 0)
  return { count: rated.length, average: total / rated.length }
}

export function collectionFacts(
  totals: CollectionTotals,
  /** The signed-in account's favourites and ratings, or null on someone
   * else's page: they are not the viewed account's. */
  own: { favourites: number; ratings: Ratings } | null,
  locale: string,
  t: Translate,
): CollectionFact[] {
  const facts = [
    { value: formatNumber(totals.songs, locale), label: t('stats.songs') },
    { value: formatNumber(totals.artists, locale), label: t('stats.artists') },
    { value: formatNumber(totals.albums, locale), label: t('stats.albums') },
    { value: formatNumber(totals.genres, locale), label: t('stats.genres') },
    { value: formatBigDuration(totals.duration, t), label: t('stats.libraryDuration') },
  ]
  if (totals.bytes > 0) {
    facts.push({ value: formatBytes(totals.bytes, locale), label: t('stats.storage') })
  }
  if (own) {
    facts.push({ value: formatNumber(own.favourites, locale), label: t('stats.favoriteSongs') })
    if (own.ratings.count > 0) {
      facts.push({
        value: formatRating(own.ratings.average, locale),
        label: t('stats.averageRating'),
      })
    }
  }
  return facts
}

/** What a breakdown's shares are taken of: the whole library, not just the
 * rows shown. */
export interface ShareBase {
  librarySize: number
  locale: string
}

function shareItem(id: string, label: string, count: number, base: ShareBase): ChartItem {
  return {
    id,
    label,
    value: count,
    valueLabel: formatShare(count, base.librarySize || 1, base.locale),
  }
}

function countBy<K>(songs: Song[], keyOf: (song: Song) => K | null): Map<K, number> {
  const counts = new Map<K, number>()
  for (const song of songs) {
    const key = keyOf(song)
    if (key !== null) counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  return counts
}

/** Most common first. A song with no format is counted, under a dash. */
export function formatBreakdown(songs: Song[], base: ShareBase): ChartItem[] {
  const counts = countBy(songs, (song) => (song.format || '—').toUpperCase())
  return [...counts.entries()]
    .sort(([, a], [, b]) => b - a)
    .map(([format, count]) => shareItem(format, format, count, base))
}

/** Best first. A song with no format is left out. */
export function qualityBreakdown(songs: Song[], base: ShareBase, t: Translate): ChartItem[] {
  const counts = countBy(songs, audioQuality)
  return QUALITY_ORDER.filter((quality) => counts.has(quality)).map((quality) =>
    shareItem(quality, t(`stats.quality.${quality}`), counts.get(quality) ?? 0, base),
  )
}

/** Songs with no year tag are left out rather than lumped into an "unknown"
 * bucket sized by tagging gaps. Oldest first: it is a timeline. */
export function decadeBreakdown(songs: Song[], base: ShareBase, t: Translate): ChartItem[] {
  const counts = countBy(songs, (song) => (song.year ? Math.floor(song.year / 10) * 10 : null))
  return [...counts.entries()]
    .sort(([a], [b]) => a - b)
    .map(([decade, count]) => shareItem(String(decade), t('stats.decade', { decade }), count, base))
}
