// The playlist builder's search, apart from its dialog
// (components/library/PlaylistBuilderDialog.vue): what each source and
// query asks which service, which form is complete enough to send, and what
// the result is called before anyone renames it.
import { APPLE_CHART_LIMIT, getAppleChart } from '@/services/connect/appleMusic'
import {
  sonicMix,
  sonicMood,
  sonicPath,
  sonicSearch,
  sonicTheme,
} from '@/services/connect/audiomuse'
import { ConnectApiError } from '@/services/connect/http'
import {
  getDeezerTracks,
  type DeezerGenre,
  type DeezerOp,
  type DeezerPlaylist,
} from '@/services/connect/deezer'
import {
  getListenbrainzTracks,
  type ListenbrainzOp,
  type ListenbrainzPeriod,
  type ListenbrainzPlaylist,
} from '@/services/connect/listenbrainz'
import { resolveTracks, type NamedTrack, type ResolvedTrack } from '@/services/library/trackMatcher'
import { pickSoundsLikeYouSeeds } from '@/services/library/soundsLikeYou'
import { countryName } from '@/services/library/releaseCountries'
import type { Translate } from '@/services/library/statsFormat'
import type { Song } from '@/types/library'

/** What to tell the user about a failure: the backend's own reason where it is
 * one they can act on (an unknown ListenBrainz name), otherwise `fallback`,
 * which is in their language. A service that is down has no such reason. */
export function serviceMessage(error: unknown, fallback: string): string {
  if (!(error instanceof ConnectApiError) || error.status >= 500) return fallback
  const detail = (error.body as { detail?: unknown } | null)?.detail
  return typeof detail === 'string' && detail ? detail : fallback
}

/** Which service the builder reads from. All but AudioMuse answer in
 * names that still have to be matched against the library;
 * AudioMuse answers in library songs, so it skips the matching. */
export type BuilderSource = 'deezer' | 'listenbrainz' | 'appleMusic' | 'audiomuse'
export type AudioMuseOp =
  'mood' | 'theme' | 'describe' | 'similar' | 'discovery' | 'path' | 'soundsLikeYou'
/** 'mine' is a ListenBrainz playlist too, picked from a user's instead of
 * searched for. */
export type BuilderOp = ListenbrainzOp | DeezerOp | AudioMuseOp | 'mine'

// The same draw as Home's "Sounds like you": a blend of all the most
// played songs averages out into the library's middle.
const SOUNDS_LIKE_YOU_SEEDS = 5

// Service names are brands, not copy, so they are not translated.
export const PROVIDER_NAMES: Record<BuilderSource, string> = {
  deezer: 'Deezer',
  listenbrainz: 'ListenBrainz',
  appleMusic: 'Apple Music',
  audiomuse: 'AudioMuse',
}

// The service picked last, so the builder opens on it again. A per-device
// convenience, not an account setting.
const PROVIDER_KEY = 'beacon.playlist-builder-provider'

export function loadProvider(): BuilderSource | null {
  try {
    const stored = localStorage.getItem(PROVIDER_KEY)
    return stored && stored in PROVIDER_NAMES ? (stored as BuilderSource) : null
  } catch {
    return null
  }
}

export function saveProvider(source: BuilderSource): void {
  try {
    localStorage.setItem(PROVIDER_KEY, source)
  } catch {
    // Only costs opening on the default next time.
  }
}

// Common genre tags, offered as suggestions rather than as the only
// choices - the field is a combobox, and anything typed into it is sent
// as-is. Deliberately international: the list a German listener wants is
// not the one a Spanish or Italian one wants. Grouped by family rather than
// sorted alphabetically - the combobox filters as you type, so the list is
// for browsing. Not translated: they go out as the search term itself, and
// ListenBrainz' tags are the English ones (case-insensitive, so the
// capitalisation here is cosmetic).
export const GENRE_SUGGESTIONS = [
  'Rock',
  'Classic Rock',
  'Alternative',
  'Indie',
  'Punk',
  'Metal',
  'Hard Rock',
  'Pop',
  'Dance',
  'Disco',
  'Electronic',
  'House',
  'Techno',
  'Trance',
  'Drum And Bass',
  'Dubstep',
  'Ambient',
  'Hip Hop',
  'Rap',
  'RnB',
  'Soul',
  'Funk',
  'Reggae',
  'Latin',
  'Jazz',
  'Blues',
  'Classical',
  'Country',
  'Folk',
  'Singer-Songwriter',
  'Soundtrack',
]

/** An option as the form offers it: the value, and the i18n key of its
 * label. */
export interface KeyedOption<T> {
  value: T
  key: string
}

const OPS: Record<BuilderSource, KeyedOption<BuilderOp>[]> = {
  audiomuse: [
    { value: 'mood', key: 'builder.sourceMood' },
    { value: 'theme', key: 'builder.sourceTheme' },
    { value: 'describe', key: 'builder.sourceDescribe' },
    { value: 'similar', key: 'builder.sourceSimilar' },
    { value: 'discovery', key: 'builder.sourceDiscovery' },
    { value: 'path', key: 'builder.sourcePath' },
    { value: 'soundsLikeYou', key: 'builder.sourceSoundsLikeYou' },
  ],
  appleMusic: [{ value: 'charts', key: 'appleMusic.sourceCharts' }],
  deezer: [
    { value: 'charts', key: 'deezer.sourceCharts' },
    { value: 'artist', key: 'deezer.sourceArtist' },
    { value: 'radio', key: 'deezer.sourceRadio' },
    { value: 'playlist', key: 'deezer.sourcePlaylist' },
  ],
  listenbrainz: [
    { value: 'charts', key: 'listenbrainz.sourceCharts' },
    { value: 'genre', key: 'listenbrainz.sourceGenre' },
    { value: 'artist', key: 'listenbrainz.sourceArtist' },
    { value: 'radio', key: 'listenbrainz.sourceRadio' },
    { value: 'mytop', key: 'listenbrainz.sourceMyTop' },
    { value: 'recommended', key: 'listenbrainz.sourceRecommended' },
    { value: 'mine', key: 'listenbrainz.sourceMine' },
    { value: 'playlist', key: 'listenbrainz.sourcePlaylist' },
  ],
}

/** What a service can build from, first one being the default. */
export function opsFor(source: BuilderSource): KeyedOption<BuilderOp>[] {
  return OPS[source]
}

/** Whether the op is a playlist, which is matched whole: it has no track
 * count to pick. */
export function isPlaylistOp(op: BuilderOp): boolean {
  return op === 'playlist' || op === 'mine'
}

/** The most songs a service can be asked for. */
export function maxLimit(source: BuilderSource): number {
  return source === 'appleMusic' ? APPLE_CHART_LIMIT : 200
}

/** The listening-history ranges ListenBrainz accepts. */
export const LISTENBRAINZ_PERIODS: KeyedOption<ListenbrainzPeriod>[] = [
  { value: 'week', key: 'listenbrainz.periodWeek' },
  { value: 'month', key: 'listenbrainz.periodMonth' },
  { value: 'quarter', key: 'listenbrainz.periodQuarter' },
  { value: 'half_yearly', key: 'listenbrainz.periodHalfYearly' },
  { value: 'year', key: 'listenbrainz.periodYear' },
  { value: 'all_time', key: 'listenbrainz.periodAllTime' },
]

/** Everything the form says, whichever service it is for. Fields another
 * source or op has no use for are ignored rather than cleared, so switching
 * back and forth keeps what was typed. */
export interface BuilderQuery {
  source: BuilderSource
  op: BuilderOp
  limit: number
  /** Deezer's chart genre; 0 is the overall chart. */
  deezerGenre: number
  deezerPlaylist: DeezerPlaylist | null
  /** The one picked for the current op. */
  listenbrainzPlaylist: ListenbrainzPlaylist | null
  /** The country of Apple Music's chart. */
  chartCountry: string
  tag: string
  artist: string
  username: string
  /** ListenBrainz's range. */
  lbPeriod: ListenbrainzPeriod
  /** The seed of a "similar" list, or where an AudioMuse path starts. */
  seedSong: Song | null
  pathEnd: Song | null
  sonicMood: string
  sonicTheme: string
  description: string
}

/** Whether the form holds everything its source and op need. "Sounds like
 * you" needs played songs to draw from, hence the count. */
export function canSearch(query: BuilderQuery, playedSongs: number): boolean {
  const { op } = query
  if (query.source === 'audiomuse') {
    if (op === 'mood') return !!query.sonicMood
    if (op === 'theme') return !!query.sonicTheme
    if (op === 'describe') return !!query.description.trim()
    if (op === 'path') {
      return !!query.seedSong && !!query.pathEnd && query.seedSong.id !== query.pathEnd.id
    }
    if (op === 'soundsLikeYou') return playedSongs > 0
  }
  if (query.source === 'appleMusic') return !!query.chartCountry
  if (query.source === 'listenbrainz' && isPlaylistOp(op)) return !!query.listenbrainzPlaylist
  if (op === 'genre') return !!query.tag.trim()
  if (op === 'artist' || op === 'radio') return !!query.artist.trim()
  if (op === 'playlist') return !!query.deezerPlaylist
  if (op === 'similar' || op === 'discovery') return !!query.seedSong
  if (op === 'mytop' || op === 'recommended') return !!query.username.trim()
  return true
}

/** The songs AudioMuse picks. A path, a similar and a discovery mix start
 * with the song they were built from; `pool` is what "Sounds like you"
 * draws its seeds from. */
async function fetchSonicSongs(query: BuilderQuery, pool: Song[]): Promise<Song[]> {
  const n = query.limit
  const seed = query.seedSong
  switch (query.op as AudioMuseOp) {
    case 'mood':
      return sonicMood(query.sonicMood, n)
    case 'theme':
      return sonicTheme(query.sonicTheme, n)
    case 'describe':
      return sonicSearch('sound', query.description.trim(), n)
    case 'path':
      return [seed!, ...(await sonicPath(seed!.id, query.pathEnd!.id, n))]
    case 'soundsLikeYou':
      return sonicMix({
        method: 'blend',
        add: pickSoundsLikeYouSeeds(pool, { count: SOUNDS_LIKE_YOU_SEEDS }).map((song) => ({
          id: song.id,
        })),
        n,
      })
    default:
      return [
        seed!,
        ...(await sonicMix({
          method: query.op === 'discovery' ? 'discovery' : 'similar',
          add: [{ id: seed!.id }],
          n: n - 1,
          exclude: [seed!.id],
        })),
      ]
  }
}

/** The tracks a service names for the query, not yet matched
 * against anything. */
export function fetchServiceTracks(query: BuilderQuery): Promise<NamedTrack[]> {
  const artist = query.artist.trim()
  if (query.source === 'deezer') {
    return getDeezerTracks({
      op: query.op as DeezerOp,
      limit: query.limit,
      genre: query.deezerGenre,
      artist,
      playlist: query.deezerPlaylist?.id,
    })
  }
  if (query.source === 'appleMusic') return getAppleChart(query.chartCountry, query.limit)
  return getListenbrainzTracks({
    op: isPlaylistOp(query.op) ? 'playlist' : (query.op as ListenbrainzOp),
    limit: query.limit,
    tag: query.tag.trim(),
    artist,
    username: query.username.trim(),
    period: query.lbPeriod,
    playlist: isPlaylistOp(query.op) ? query.listenbrainzPlaylist?.id : undefined,
  })
}

export interface BuilderSearchDeps {
  /** A library search, as the session's client runs it. */
  searchLibrary: (query: string, limit: number) => Promise<Song[]>
  /** The songs "Sounds like you" draws its seeds from. */
  soundsLikeYouPool: Song[]
  /** How far the matching is; `total` is how many tracks were asked for,
   * reported once with `done` at 0 before the first lookup. */
  onProgress?: (done: number, total: number) => void
  signal?: { aborted: boolean }
}

/** The result of a search: every track the service named, each with the
 * library song it matched or none. AudioMuse's songs are the library's own,
 * so every one of them counts as an exact match. Empty when the service
 * named nothing. */
export async function runBuilderSearch(
  query: BuilderQuery,
  deps: BuilderSearchDeps,
): Promise<ResolvedTrack[]> {
  if (query.source === 'audiomuse') {
    const songs = await fetchSonicSongs(query, deps.soundsLikeYouPool)
    return songs.map((song) => ({
      track: { title: song.title, artist: song.artist, mbid: '' },
      match: { song, confidence: 'exact' },
    }))
  }
  const tracks = await fetchServiceTracks(query)
  if (!tracks.length) return []
  deps.onProgress?.(0, tracks.length)
  return resolveTracks(tracks, deps.searchLibrary, deps.onProgress, deps.signal)
}

function periodTitle(query: BuilderQuery, t: Translate): string {
  const option = LISTENBRAINZ_PERIODS.find((entry) => entry.value === query.lbPeriod)
  return option ? t(option.key) : ''
}

function sonicName(query: BuilderQuery, t: Translate): string {
  const title = query.seedSong?.title ?? ''
  switch (query.op as AudioMuseOp) {
    case 'mood':
      return t('builder.nameMood', { mood: t(`home.moods.${query.sonicMood}`) })
    case 'theme':
      return t('builder.nameTheme', { theme: t(`home.themes.${query.sonicTheme}`) })
    case 'describe':
      return query.description.trim()
    case 'path':
      return t('builder.namePath', { from: title, to: query.pathEnd?.title ?? '' })
    case 'soundsLikeYou':
      return t('home.soundsLikeYou')
    case 'discovery':
      return t('builder.nameDiscovery', { title })
    default:
      return t('builder.nameSimilar', { title })
  }
}

/** The name a playlist gets before anyone edits it - descriptive enough
 * that three imports don't sit in the list as "Deezer", "Deezer (1)" and
 * "Deezer (2)". `deezerGenres` is the genre list as loaded, for the name
 * of the picked one, `locale` the language a country is named in. */
export function defaultName(
  query: BuilderQuery,
  t: Translate,
  deezerGenres: DeezerGenre[],
  locale: string,
): string {
  const { op } = query
  const artist = query.artist.trim()
  if (query.source === 'audiomuse') return sonicName(query, t)
  if (query.source === 'appleMusic') {
    return t('appleMusic.nameCharts', { country: countryName(query.chartCountry, locale, t) })
  }
  if (query.source === 'deezer') {
    if (op === 'artist') return t('deezer.nameArtist', { artist })
    if (op === 'radio') return t('deezer.nameRadio', { artist })
    if (op === 'playlist') return query.deezerPlaylist?.title ?? ''
    const genre = deezerGenres.find((entry) => entry.id === query.deezerGenre)
    return query.deezerGenre && genre
      ? t('deezer.nameGenreCharts', { genre: genre.name })
      : t('deezer.nameCharts')
  }
  if (isPlaylistOp(op)) return query.listenbrainzPlaylist?.title ?? ''
  if (op === 'genre') return t('listenbrainz.nameGenre', { tag: query.tag.trim() })
  if (op === 'artist') return t('listenbrainz.nameArtist', { artist })
  if (op === 'radio') return t('listenbrainz.nameRadio', { artist })
  if (op === 'mytop') return t('listenbrainz.nameMyTop', { period: periodTitle(query, t) })
  if (op === 'recommended') return t('listenbrainz.nameRecommended')
  return t('listenbrainz.nameCharts')
}
