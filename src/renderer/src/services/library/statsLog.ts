import type {
  PlayHistoryCharts,
  PlayHistoryPlay,
  PlayHistoryTop,
} from '@/services/connect/playHistory'
import type { Album, Artist, Song } from '@/types/library'
import type { LibraryNames } from './libraryNames'
import type { ImportSource } from './playHistoryImport'
import { withCrate, type ChartItem, type ChartKind } from './statsCharts'
import { formatNumber } from './statsFormat'

/** What connect's play log says, filled in from the library: a play that came
 * from an import knows names only, so its cover and links are looked up. */

export interface LogLookup {
  songs: Song[]
  artistsById: Map<string, Artist>
  albumsById: Map<string, Album>
  names: LibraryNames
  locale: string
}

/** One play of the day, with what the library adds to it. */
export interface DayPlay {
  id: string
  /** When the play counted, which is partway into the song. */
  time: Date
  title: string
  artist: string
  artistId?: string | null
  album: string
  albumId?: string
  coverArtId: string | null
  genre: string
  /** Seconds, 0 where the log does not know. */
  duration: number
  source: 'beacon' | ImportSource
  /** For the right-click menu; an imported play the library lacks has none. */
  song?: Song
}

/** A chart line counted from the log. A line the library does not have goes
 * without cover and link. */
export function logItem(item: PlayHistoryTop, kind: ChartKind, lookup: LogLookup): ChartItem {
  const base = {
    id: item.id,
    label: item.label,
    sublabel: item.sublabel || undefined,
    value: item.value,
    valueLabel: formatNumber(item.value, lookup.locale),
  }
  if (kind === 'genres') {
    return { ...base, to: `/genres/${encodeURIComponent(item.label)}` }
  }
  if (kind === 'artists') {
    const artist =
      (item.artist_id ? lookup.artistsById.get(item.artist_id) : undefined) ??
      lookup.names.artist(item.label)
    const artistId = item.artist_id || artist?.id
    return {
      ...base,
      to: artistId ? `/artists/${artistId}` : undefined,
      artistId,
      coverArtId: artist?.coverArtId ?? null,
      imageUrl: artist?.imageUrl ?? null,
      artist,
    }
  }
  // A song is looked up even where the log carries ids: its right-click
  // menu acts on the library's own song, and the log has no song id.
  const owned =
    kind === 'songs'
      ? lookup.names.song(item.sublabel ?? '', item.label)
      : item.album_id && item.cover_art_id
        ? undefined
        : lookup.names.album(item.sublabel ?? '', item.label)
  const albumId = item.album_id || owned?.albumId
  return {
    ...base,
    to: albumId ? `/albums/${albumId}` : undefined,
    artistId: owned?.artistId,
    coverArtId: item.cover_art_id || owned?.coverArtId || null,
    ...(kind === 'songs'
      ? { song: owned }
      : { album: albumId ? lookup.albumsById.get(albumId) : undefined }),
  }
}

/** All four rankings from one set of log counts. */
export function logCharts(
  top: PlayHistoryCharts['top'] | undefined,
  lookup: LogLookup,
): Record<ChartKind, ChartItem[]> {
  const lines = (kind: ChartKind): ChartItem[] =>
    (top?.[kind] ?? []).map((item) => logItem(item, kind, lookup))
  return {
    songs: lines('songs'),
    artists: lines('artists'),
    albums: lines('albums'),
    genres: withCrate(lines('genres'), lookup.songs),
  }
}

export function dayPlay(
  play: PlayHistoryPlay,
  songsById: Map<string, Song>,
  names: LibraryNames,
): DayPlay {
  const song =
    (play.song_id ? songsById.get(play.song_id) : undefined) ?? names.song(play.artist, play.title)
  return {
    id: play.id,
    time: new Date(play.ts * 1000),
    title: play.title,
    artist: play.artist,
    artistId: play.artist_id || song?.artistId,
    album: play.album || song?.album || '',
    albumId: play.album_id || song?.albumId,
    coverArtId: play.cover_art_id || song?.coverArtId || null,
    genre: play.genre || song?.genre || '',
    duration: play.duration || song?.duration || 0,
    source: play.source,
    song,
  }
}
