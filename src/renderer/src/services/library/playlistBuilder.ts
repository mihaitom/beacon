// The playlist builder's search, apart from its dialog
// (components/library/PlaylistBuilderDialog.vue): what each source and
// query asks which service, which form is complete enough to send, and what
// the result is called before anyone renames it.
import {
  sonicMix,
  sonicMood,
  sonicPath,
  sonicSearch,
  sonicTheme,
} from '@/services/connect/audiomuse'
import {
  getDeezerTracks,
  type DeezerGenre,
  type DeezerOp,
  type DeezerPlaylist,
} from '@/services/connect/deezer'
import {
  getLastfmTracks,
  type LastfmOp,
  type LastfmPeriod,
  type LastfmTrack,
} from '@/services/connect/lastfm'
import {
  getListenbrainzTracks,
  type ListenbrainzOp,
  type ListenbrainzPeriod,
} from '@/services/connect/listenbrainz'
import { LASTFM_COUNTRIES } from '@/services/lastfmCountries'
import { resolveTracks, type ResolvedTrack } from '@/services/library/lastfmMatcher'
import { pickSoundsLikeYouSeeds } from '@/services/library/soundsLikeYou'
import type { Translate } from '@/services/library/statsFormat'
import type { Song } from '@/types/library'

/** Which service the builder reads from. Deezer, Last.fm and ListenBrainz
 * answer in names that still have to be matched against the library;
 * AudioMuse answers in library songs, so it skips the matching. */
export type BuilderSource = 'deezer' | 'lastfm' | 'listenbrainz' | 'audiomuse'
export type AudioMuseOp =
  'mood' | 'theme' | 'describe' | 'similar' | 'discovery' | 'path' | 'soundsLikeYou'
export type BuilderOp = LastfmOp | ListenbrainzOp | DeezerOp | AudioMuseOp
export type BuilderPeriod = LastfmPeriod | ListenbrainzPeriod

// The same draw as Home's "Sounds like you": a blend of all the most
// played songs averages out into the library's middle.
const SOUNDS_LIKE_YOU_SEEDS = 5

// Service names are brands, not copy, so they are not translated.
export const PROVIDER_NAMES: Record<BuilderSource, string> = {
  deezer: 'Deezer',
  lastfm: 'Last.fm',
  listenbrainz: 'ListenBrainz',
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

// Common Last.fm tags, offered as suggestions rather than as the only
// choices - the field is a combobox, and anything typed into it is sent
// as-is. Deliberately international: the list a German listener wants is
// not the one a Spanish or Italian one wants. Grouped by family rather than
// sorted alphabetically - the combobox filters as you type, so the list is
// for browsing. Not translated: they go out as the search term itself, and
// Last.fm's tags are the English ones (case-insensitive, so the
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
    { value: 'mytop', key: 'listenbrainz.sourceMyTop' },
    { value: 'recommended', key: 'listenbrainz.sourceRecommended' },
  ],
  lastfm: [
    { value: 'charts', key: 'lastfm.sourceCharts' },
    { value: 'genre', key: 'lastfm.sourceGenre' },
    { value: 'artist', key: 'lastfm.sourceArtist' },
    { value: 'similar', key: 'lastfm.sourceSimilar' },
    { value: 'mytop', key: 'lastfm.sourceMyTop' },
  ],
}

/** What a service can build from, first one being the default. */
export function opsFor(source: BuilderSource): KeyedOption<BuilderOp>[] {
  return OPS[source]
}

const LASTFM_PERIODS: KeyedOption<LastfmPeriod>[] = [
  { value: '7day', key: 'lastfm.period7day' },
  { value: '1month', key: 'lastfm.period1month' },
  { value: '3month', key: 'lastfm.period3month' },
  { value: '6month', key: 'lastfm.period6month' },
  { value: '12month', key: 'lastfm.period12month' },
  { value: 'overall', key: 'lastfm.periodOverall' },
]

const LISTENBRAINZ_PERIODS: KeyedOption<ListenbrainzPeriod>[] = [
  { value: 'week', key: 'listenbrainz.periodWeek' },
  { value: 'month', key: 'listenbrainz.periodMonth' },
  { value: 'quarter', key: 'listenbrainz.periodQuarter' },
  { value: 'half_yearly', key: 'listenbrainz.periodHalfYearly' },
  { value: 'year', key: 'listenbrainz.periodYear' },
  { value: 'all_time', key: 'listenbrainz.periodAllTime' },
]

/** The listening-history ranges a service accepts. */
export function periodsFor(source: BuilderSource): KeyedOption<BuilderPeriod>[] {
  return source === 'listenbrainz' ? LISTENBRAINZ_PERIODS : LASTFM_PERIODS
}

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
  /** Last.fm's chart: a country's or the global one. */
  chartScope: 'country' | 'global'
  /** The Last.fm spelling of the country, the picker's value. */
  country: string
  tag: string
  artist: string
  username: string
  /** Last.fm's range. */
  period: LastfmPeriod
  /** ListenBrainz's range - a different set of values. */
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
  if (op === 'genre') return !!query.tag.trim()
  if (op === 'artist' || op === 'radio') return !!query.artist.trim()
  if (op === 'playlist') return !!query.deezerPlaylist
  if (op === 'similar') return !!query.seedSong
  if (op === 'mytop' || op === 'recommended') return !!query.username.trim()
  if (op === 'charts' && query.source === 'lastfm' && query.chartScope === 'country') {
    return !!query.country.trim()
  }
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

/** The tracks Deezer, Last.fm or ListenBrainz name for the query, not yet
 * matched against anything. */
export function fetchServiceTracks(query: BuilderQuery): Promise<LastfmTrack[]> {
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
  if (query.source === 'listenbrainz') {
    return getListenbrainzTracks({
      op: query.op as ListenbrainzOp,
      limit: query.limit,
      tag: query.tag.trim(),
      artist,
      username: query.username.trim(),
      period: query.lbPeriod,
    })
  }
  // "similar" sends the picked seed song, not the artist text field - that
  // field belongs to the "top tracks of an artist" source.
  const seed = query.op === 'similar' ? query.seedSong : null
  return getLastfmTracks({
    op: query.op as LastfmOp,
    limit: query.limit,
    country: query.op === 'charts' && query.chartScope === 'country' ? query.country.trim() : '',
    tag: query.tag.trim(),
    artist: seed ? seed.artist : artist,
    track: seed ? seed.title : '',
    username: query.username.trim(),
    period: query.period,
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

/** The picked Last.fm country as it should read in a playlist name: the
 * friendly label, not the API's own spelling ("Libya", not "Libyan Arab
 * Jamahiriya"). */
function countryName(country: string): string {
  return LASTFM_COUNTRIES.find((option) => option.value === country)?.name ?? country
}

function periodTitle(query: BuilderQuery, t: Translate): string {
  const value = query.source === 'listenbrainz' ? query.lbPeriod : query.period
  const option = periodsFor(query.source).find((entry) => entry.value === value)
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
 * that three imports don't sit in the list as "Last.fm", "Last.fm (1)" and
 * "Last.fm (2)". `deezerGenres` is the genre list as loaded, for the name
 * of the picked one. */
export function defaultName(
  query: BuilderQuery,
  t: Translate,
  deezerGenres: DeezerGenre[],
): string {
  const { op } = query
  const artist = query.artist.trim()
  if (query.source === 'audiomuse') return sonicName(query, t)
  if (query.source === 'deezer') {
    if (op === 'artist') return t('deezer.nameArtist', { artist })
    if (op === 'radio') return t('deezer.nameRadio', { artist })
    if (op === 'playlist') return query.deezerPlaylist?.title ?? ''
    const genre = deezerGenres.find((entry) => entry.id === query.deezerGenre)
    return query.deezerGenre && genre
      ? t('deezer.nameGenreCharts', { genre: genre.name })
      : t('deezer.nameCharts')
  }
  if (query.source === 'listenbrainz') {
    if (op === 'genre') return t('listenbrainz.nameGenre', { tag: query.tag.trim() })
    if (op === 'artist') return t('listenbrainz.nameArtist', { artist })
    if (op === 'mytop') return t('listenbrainz.nameMyTop', { period: periodTitle(query, t) })
    if (op === 'recommended') return t('listenbrainz.nameRecommended')
    return t('listenbrainz.nameCharts')
  }
  if (op === 'genre') return t('lastfm.nameGenre', { tag: query.tag.trim() })
  if (op === 'artist') return t('lastfm.nameArtist', { artist })
  if (op === 'similar') return t('lastfm.nameSimilar', { title: query.seedSong?.title ?? '' })
  if (op === 'mytop') return t('lastfm.nameMyTop', { period: periodTitle(query, t) })
  return query.chartScope === 'global'
    ? t('lastfm.nameGlobalCharts')
    : t('lastfm.nameCountryCharts', { country: countryName(query.country).trim() })
}
