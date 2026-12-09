import type { Album, Artist, Song } from '@/types/library'
import { chartMovement } from './chartMovement'
import { STACK_COVERS } from './stackCovers'
import { formatNumber } from './statsFormat'

/** The Stats page's rankings, counted from the media server's own all-time
 * play counts. */

export interface ChartItem {
  id: string
  label: string
  /** Always an artist credit where there is one. */
  sublabel?: string
  /** The server's id for that credit, or for the artist of an artist line. */
  artistId?: string | null
  value: number
  valueLabel: string
  to?: string
  /** undefined: this kind has no artwork, so no column is kept for it. null:
   * it has, and it is not known yet. */
  coverArtId?: string | null
  imageUrl?: string | null
  /** A kind with no artwork of its own: the number one stands as a crate of
   * its records instead. */
  covers?: string[]
  /** Places climbed (negative: fallen) in the last 30 days. */
  move?: number
  /** What the line is in the library, for its right-click menu. A line
   * the library does not have (an imported play) gets none. */
  song?: Song
  album?: Album
  artist?: Artist
}

export type ChartKind = 'songs' | 'artists' | 'albums' | 'genres'

export const TOP_N = 10

/** What every library ranking is counted from. */
export interface RankingInput {
  songs: Song[]
  locale: string
  /** Plays per song id in the last 30 days, or null while the log does not
   * reach back that far: then no line carries a movement. */
  recentPlays: Record<string, number> | null
}

interface PlayGroup {
  label: string
  plays: number
  coverArtId: string | null
}

type KeyOf = (song: Song) => string | null

const artistKey: KeyOf = (song) => song.artistId || null
const albumKey: KeyOf = (song) => song.albumId || null
const genreKey: KeyOf = (song) => song.genre

/** Plays summed per group (album/artist id, genre name), the shape every
 * "top N by plays" ranking needs. A song without a key belongs to none. */
function aggregateByPlays(
  songs: Song[],
  keyOf: KeyOf,
  labelOf: (song: Song) => string,
): Map<string, PlayGroup> {
  const groups = new Map<string, PlayGroup>()
  for (const song of songs) {
    const key = keyOf(song)
    if (!key) continue
    const entry = groups.get(key) ?? {
      label: labelOf(song),
      plays: 0,
      // From the first song seen for this group — every song on the same
      // album shares the same cover, so it doesn't matter which one "wins".
      coverArtId: song.coverArtId,
    }
    entry.plays += song.playCount || 0
    groups.set(key, entry)
  }
  return groups
}

function topFromGroups(
  groups: Map<string, PlayGroup>,
  locale: string,
  linkTo: (id: string) => string,
  includeCoverArt = false,
): ChartItem[] {
  return [...groups.entries()]
    .filter(([, group]) => group.plays > 0)
    .sort(([, a], [, b]) => b.plays - a.plays)
    .slice(0, TOP_N)
    .map(([id, group]) => ({
      id,
      label: group.label,
      value: group.plays,
      valueLabel: formatNumber(group.plays, locale),
      to: linkTo(id),
      coverArtId: includeCoverArt ? group.coverArtId : undefined,
    }))
}

/** Each line's rank change over the last 30 days, where the log can tell. */
export function withMovement(
  items: ChartItem[],
  songs: Song[],
  recentPlays: Record<string, number> | null,
  keyOf: KeyOf,
): ChartItem[] {
  if (!recentPlays) return items
  const movement = chartMovement(songs, recentPlays, keyOf)
  return items.map((item) => ({ ...item, move: movement.get(item.id) }))
}

export function topSongs({ songs, locale, recentPlays }: RankingInput): ChartItem[] {
  const items = songs
    .filter((song) => song.playCount > 0)
    .sort((a, b) => b.playCount - a.playCount)
    .slice(0, TOP_N)
    .map((song) => ({
      id: song.id,
      label: song.title,
      sublabel: song.artist,
      value: song.playCount,
      valueLabel: formatNumber(song.playCount, locale),
      // No standalone song page in this app; the album is the closest.
      to: `/albums/${song.albumId}`,
      artistId: song.artistId,
      coverArtId: song.coverArtId,
      song,
    }))
  return withMovement(items, songs, recentPlays, (song) => song.id)
}

/** A song's cover is its album's art, which beside an artist's name would be
 * misleading, so artists draw from the artist list instead. */
export function topArtists(input: RankingInput, artistsById: Map<string, Artist>): ChartItem[] {
  const groups = aggregateByPlays(input.songs, artistKey, (song) => song.artist)
  const items = topFromGroups(groups, input.locale, (id) => `/artists/${id}`).map((item) => {
    const artist = artistsById.get(item.id)
    return {
      ...item,
      // A song's own artist field is its whole credit ("A, B & C").
      label: artist?.name ?? item.label,
      artistId: item.id,
      // Null, not undefined, while the list loads: the art column stays
      // and the rows do not reflow when it arrives.
      coverArtId: artist?.coverArtId ?? null,
      imageUrl: artist?.imageUrl ?? null,
      artist,
    }
  })
  return withMovement(items, input.songs, input.recentPlays, artistKey)
}

export function topAlbums(input: RankingInput, albumsById: Map<string, Album>): ChartItem[] {
  const groups = aggregateByPlays(input.songs, albumKey, (song) => song.album)
  const items = topFromGroups(groups, input.locale, (id) => `/albums/${id}`, true).map((item) => ({
    ...item,
    album: albumsById.get(item.id),
  }))
  return withMovement(items, input.songs, input.recentPlays, albumKey)
}

export function topGenres(input: RankingInput): ChartItem[] {
  const groups = aggregateByPlays(input.songs, genreKey, (song) => song.genre ?? '')
  const items = topFromGroups(groups, input.locale, (name) => `/genres/${encodeURIComponent(name)}`)
  return withMovement(items, input.songs, input.recentPlays, genreKey)
}

/** A genre has no picture, so its number one shows the records it is made
 * of, the most played in front. */
export function withCrate(items: ChartItem[], songs: Song[]): ChartItem[] {
  const [first, ...rest] = items
  if (!first) return items
  const name = first.label.toLowerCase()
  const plays = new Map<string, number>()
  for (const song of songs) {
    if (!song.coverArtId || song.genre?.toLowerCase() !== name) continue
    plays.set(song.coverArtId, (plays.get(song.coverArtId) ?? 0) + (song.playCount || 0))
  }
  const covers = [...plays.entries()]
    .sort(([, a], [, b]) => b - a)
    .slice(0, STACK_COVERS)
    .map(([cover]) => cover)
  return [{ ...first, covers }, ...rest]
}
