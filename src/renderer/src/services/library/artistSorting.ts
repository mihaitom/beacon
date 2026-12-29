import type { SortOptions, SortRun, SortSong, SortTarget } from '@/services/connect/artistSort'
import type { TidyArtist } from '@/services/connect/tidySteps'
import { releaseTypeName } from './releaseTypes'
import { formatDuration } from './songFormat'

/** How songs are sorted: the albums there are completed, editions of one album
 * joined, or everything placed anew. */
export type SortWay = 'fill' | 'join' | 'fresh'

export function sortWayOf({ join, fresh }: SortOptions): SortWay {
  if (join) return 'join'
  return fresh ? 'fresh' : 'fill'
}

export const sortWayOptions = (way: SortWay): Pick<SortOptions, 'join' | 'fresh'> => ({
  join: way === 'join',
  fresh: way === 'fresh',
})

/** Up to this many seconds a song is looked up for, with the pauses
 * MusicBrainz asks for. */
const LOOK_UP_SECONDS = 2

/** How long looking songs up takes at most, in the words of the language. */
export function sortLookUpTime(songs: number, locale: string): string {
  const minutes = Math.max(1, Math.ceil((songs * LOOK_UP_SECONDS) / 60))
  const [n, unit] = minutes < 60 ? [minutes, 'minute'] : [Math.ceil(minutes / 60), 'hour']
  return new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'long' }).format(n)
}

/** Why an artist is named: albums there twice, songs on many albums, or both. */
export function sortReasons(artist: TidyArtist, t: Translate, n: Count): string[] {
  const { doubles, scattered, albums, single } = artist
  return [
    ...(doubles ? [t('tools.sort.artists.twice', { n: n(doubles) }, doubles)] : []),
    // Of one found by name, it says at least what is there.
    ...(scattered || !doubles
      ? [t('tools.steps.artists.spread', { n: n(albums), single: n(single) }, albums)]
      : []),
  ]
}

/** An artist of a run with several, and what is moved for them. */
export interface SortedArtist {
  id: string
  name: string
  albums: SortAlbum[]
  songs: SortSong[]
}

/** The artists the songs are sorted for, by name. */
export function sortedArtists(
  artists: SortRun['artists'],
  songs: readonly SortSong[],
): SortedArtist[] {
  const own = new Map<string, SortSong[]>(artists.map(({ id }) => [id, []]))
  for (const song of songs) own.get(song.for)?.push(song)
  return artists
    .map(({ id, name }) => ({ id, name, songs: own.get(id)! }))
    .filter(({ songs: some }) => some.length)
    .sort((a, b) => a.name.localeCompare(b.name))
    .map((artist) => ({ ...artist, albums: sortAlbums(artist.songs) }))
}

/** "5 songs move · one album goes into another" */
export function sortArtistSum(
  { songs }: SortedArtist,
  fates: ReadonlyMap<string, SortAlbumFate>,
  t: Translate,
  n: Count,
): string {
  const moving = songs.filter(isMoving)
  if (!moving.length) return t('tools.sort.nothing')
  const gone = sortOrigins(moving).filter(({ key }) => {
    const fate = fates.get(key)
    return fate && sortThen(fate) <= 0
  }).length
  return [
    t('tools.sort.artists.moves', { n: n(moving.length) }, moving.length),
    ...(gone ? [t('tools.sort.artists.joined', { n: n(gone) }, gone)] : []),
  ].join(' · ')
}

/** The songs of a sorting that go to one album. */
export interface SortAlbum {
  key: string
  /** Null for the album of those out on compilations only. */
  target: SortTarget | null
  artist: string
  songs: SortSong[]
}

export type SortGroup = 'failed' | 'moves' | 'maybe' | 'there' | 'stays' | 'done'

export const SORT_GROUPS: readonly SortGroup[] = [
  'failed',
  'moves',
  'maybe',
  'there',
  'stays',
  'done',
]

/** Whether it is going to be moved: skipped ones are not. */
export function isMoving(song: SortSong): boolean {
  if (song.state === 'written' || song.choice === 'skip') return false
  return (
    song.why === 'moves' || song.why === 'alone' || (song.choice === 'take' && Boolean(song.maybe))
  )
}

/** The album a song is given by the run, '' where it stays. */
function goalOf(song: SortSong): string {
  if (song.state !== 'written' && !isMoving(song)) return ''
  if (song.choice === 'take' && song.maybe) return song.maybe.release
  if (song.why === 'moves' && song.to) return song.to.release
  return song.why === 'alone' ? aloneKey(song) : ''
}

const aloneKey = ({ by }: SortSong): string => `alone ${by?.id || by?.name}`

/** What a sorting does to one album, counted in songs in the library, those
 * of others on it included. */
export interface SortAlbumFate {
  name: string
  was: number
  leave: number
  come: number
  /** Its tracks, 0 where nobody knows. */
  of: number
}

/** What its songs are on now, as `sortAlbumFates` knows it. */
export function sortOrigin({ release, albumId }: SortSong): string {
  return release || `album ${albumId}`
}

/** The albums the songs of a run are on or go to, by the release or, without
 * one, the album in the library. */
export function sortAlbumFates(
  songs: readonly SortSong[],
  aloneName = '',
): Map<string, SortAlbumFate> {
  const fates = new Map<string, SortAlbumFate>()
  const fateOf = (key: string, name: string, others = 0, of = 0): SortAlbumFate => {
    const known = fates.get(key)
    if (known) {
      known.of ||= of
      return known
    }
    const fate = { name, was: others, leave: 0, come: 0, of }
    fates.set(key, fate)
    return fate
  }
  for (const song of songs) {
    if (song.why === 'gone') continue
    const { now, others } = song
    const from = fateOf(sortOrigin(song), now?.album || song.album, others, now?.of)
    from.was++
    const goal = goalOf(song)
    const to = [song.to, song.maybe].find((target) => target?.release === goal)
    // One that is left where it is still has its row, which says what is there.
    if (song.why === 'moves' && song.to)
      fateOf(song.to.release, song.to.album, song.to.others, song.to.of)
    if (!goal) continue
    from.leave++
    fateOf(goal, to?.album ?? aloneName, to?.others, to?.of).come++
  }
  return fates
}

export const sortThen = ({ was, leave, come }: SortAlbumFate): number => was - leave + come

/** What becomes of an album songs leave, in a few words. */
export function sortFateText(fate: SortAlbumFate, t: Translate, n: Count): string {
  const { was, leave } = fate
  if (!leave) return t('tools.sort.fate.stays')
  if (sortThen(fate) <= 0) return t('tools.sort.fate.gone')
  return t('tools.sort.fate.torn', { n: n(was - leave), of: n(was) })
}

/** How full an album is, and will be. */
export function sortFilling(fate: SortAlbumFate, t: Translate, n: Count): string {
  const { was, of } = fate
  const then = sortThen(fate)
  if (!of) return ''
  const said = { n: n(Math.min(was, of)), of: n(of), after: n(Math.min(then, of)) }
  if (then === was) return t('tools.sort.tracks', said)
  return t(`tools.sort.${was ? 'filling' : 'fillingNew'}`, said)
}

/** On how many albums the songs of a run are, and what becomes of those. */
export interface SortAlbumCounts {
  before: number
  after: number
  /** The names of those that go, are new, get songs or lose some. */
  gone: string[]
  added: string[]
  fuller: string[]
  torn: string[]
}

/** Null where none moves. */
export function sortAlbumCounts(fates: ReadonlyMap<string, SortAlbumFate>): SortAlbumCounts | null {
  const all = [...fates.values()]
  if (!all.some(({ leave }) => leave)) return null
  const names = (which: (fate: SortAlbumFate) => unknown): string[] =>
    all.filter(which).map(({ name }) => name)
  return {
    before: all.filter(({ was }) => was).length,
    after: all.filter(sortThen).length,
    gone: names((fate) => fate.was && !sortThen(fate)),
    added: names((fate) => !fate.was && sortThen(fate)),
    fuller: names(({ was, come }) => was && come),
    torn: names((fate) => fate.leave && !fate.come && sortThen(fate)),
  }
}

/** Songs that go to an album, by the one they are on. */
export interface SortOrigin {
  key: string
  song: SortSong
  songs: SortSong[]
}

export function sortOrigins(songs: readonly SortSong[]): SortOrigin[] {
  const origins = new Map<string, SortOrigin>()
  for (const song of songs) {
    const key = sortOrigin(song)
    const origin = origins.get(key)
    if (origin) origin.songs.push(song)
    else origins.set(key, { key, song, songs: [song] })
  }
  return [...origins.values()]
}

/** Whether a run has anything left to decide or to do. */
export function isSortOpen({ state, songs }: SortRun): boolean {
  return state !== 'ready' || songs.some(isMoving)
}

/** Whether it has to be looked up again, as others changed it. */
export function isSortStale({ why, state, error }: SortSong): boolean {
  return state !== 'written' && (why === 'changed' || error === 'changed_since')
}

export function sortGroupOf(song: SortSong): SortGroup | null {
  if (song.state === 'written') return 'done'
  if (song.state === 'failed') return 'failed'
  if (!song.why) return null
  // A better place by itself is worth more than another version.
  if (song.why === 'moves') return 'moves'
  if (song.maybe && song.choice !== 'skip') return 'maybe'
  if (song.why === 'alone') return 'moves'
  return song.why === 'there' ? 'there' : 'stays'
}

/** In what the version suggested differs, the likeliest to be the same first. */
export type SortDoubt = 'near' | 'length' | 'version'
export const SORT_DOUBTS: readonly SortDoubt[] = ['near', 'length', 'version']

/** Up to here a song is taken for the same one by itself (connect). */
const SURE_SECONDS = 7
/** Up to here it is mostly the same version, only faded out elsewhere. */
const NEAR_SECONDS = 20

export function sortDoubtOf({ duration, maybe }: SortSong): SortDoubt {
  const off = Math.abs((maybe?.length ?? 0) - duration)
  if (maybe?.types.includes('Live') || off <= SURE_SECONDS) return 'version'
  if (off > NEAR_SECONDS) return 'length'
  // Not among those that can all be moved at once.
  return maybe?.otherSound ? 'version' : 'near'
}

/** Seconds two versions may differ in length and still count as one. */
const SAME_LENGTH = 5

type Translate = (key: string, values?: Record<string, unknown>, n?: number) => string

/** What sets the version on another album apart from the song, in a few words. */
export function sortDifference(song: SortSong, target: SortTarget, t: Translate): string {
  const difference = namedDifference(song, target, t)
  // Of a much longer one that says nothing new.
  if (!target.otherSound || Math.abs(target.length - song.duration) > NEAR_SECONDS)
    return difference
  return `${difference} · ${t('tools.sort.differs.sound')}`
}

function namedDifference(song: SortSong, target: SortTarget, t: Translate): string {
  if (Math.abs(target.length - song.duration) >= SAME_LENGTH)
    return t('tools.sort.differs.length', {
      length: formatDuration(target.length) ?? '',
      yours: formatDuration(song.duration) ?? '',
    })
  if (target.types.includes('Live')) return t('tools.sort.differs.live')
  const plain = (title: string): string => title.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '')
  return plain(target.title) === plain(song.title)
    ? t('tools.sort.differs.edition')
    : t('tools.sort.differs.title', { title: target.title })
}

type Exists = (key: string) => boolean
type Count = (n: number) => string

/** Whether a suggestion was taken. */
export function isSortTaken(song: SortSong): boolean {
  return song.choice === 'take' && sortGroupOf(song) === 'maybe'
}

/** Whether somebody turned a suggestion down. */
export function isSortLeft({ maybe, choice, state }: SortSong): boolean {
  return Boolean(maybe) && choice === 'skip' && !state
}

const kindOf = (types: readonly string[], t: Translate, te: Exists): string =>
  types.map((type) => releaseTypeName(type, t, te)).join(' + ')

/** Whose album it is, when it came out and as what. */
export function sortAlbumLine({ target }: SortAlbum, t: Translate, te: Exists): string {
  return target ? sortReleaseLine(target, t, te) : t('tools.sort.aloneAlbum')
}

/** When an album came out, and as what. */
export function sortReleaseLine({ date, types }: SortTarget, t: Translate, te: Exists): string {
  return [date.slice(0, 4), kindOf(types, t, te)].filter(Boolean).join(' · ')
}

/** The same, and how much of it is there. */
export function sortTargetAbout(target: SortTarget, t: Translate, te: Exists, n: Count): string {
  const { of, have } = target
  const there = of ? t('tools.sort.tracks', { n: n(Math.min(have, of)), of: n(of) }) : ''
  return [sortReleaseLine(target, t, te), there].filter(Boolean).join(' · ')
}

/** Why a song is where it is, or what may become of it, in a few words. */
export function sortSongState(song: SortSong, t: Translate): string {
  const { why, to, maybe } = song
  if (maybe && sortGroupOf(song) === 'maybe') {
    return song.choice === 'take'
      ? `${t('tools.sort.willMove')}: ${maybe.album}`
      : `${maybe.album} · ${sortDifference(song, maybe, t)}`
  }
  if (isSortLeft(song)) return t('tools.sort.left')
  if (song.state) return ''
  if (why === 'there' && to) return `${to.albumArtist} - ${to.album}`
  return why ? t(`tools.sort.why.${why}`) : ''
}

/** Whether it is the album's fault that a song is not right where it is. */
export function isOnCompilation({ now }: SortSong): boolean {
  return Boolean(now && (now.various || now.types.includes('Compilation')))
}

/** Whether a song is right where it is, '' where nobody can say. */
export function sortVerdict(song: SortSong, t: Translate): string {
  const { fits, now, duration, why } = song
  if (!fits || why === 'unheard') return ''
  const what = fits === 'listed' && isOnCompilation(song) ? 'compilation' : fits
  return t(`tools.sort.fits.${what}`, {
    length: formatDuration(now?.length ?? 0) ?? '',
    yours: formatDuration(duration) ?? '',
  })
}

/** Whether its track on an album is free. */
export function sortRoom({ why }: SortSong, { at }: SortTarget, t: Translate): string {
  const what = why === 'there' ? 'taken' : 'free'
  const track = trackOf(at)
  return track ? t(`tools.sort.room.${what}Track`, { track }) : t(`tools.sort.room.${what}`)
}

function trackOf(at: SortTarget['at']): string {
  const [disc, before] = at ?? []
  if (typeof before !== 'number') return ''
  return (disc ?? 1) > 1 ? `${disc}-${before + 1}` : String(before + 1)
}

/** Which track of the album it goes to a song becomes, '' where nobody knows. */
export function sortBecomes(target: SortTarget | null, t: Translate): string {
  const track = trackOf(target?.at)
  return track && t('tools.sort.becomes', { track })
}

/** By the album they go to, the fullest first. */
export function sortAlbums(songs: readonly SortSong[]): SortAlbum[] {
  const albums = new Map<string, SortAlbum>()
  for (const song of songs) {
    const target = song.why === 'moves' ? (song.to ?? null) : null
    const key = target ? target.release : aloneKey(song)
    const album = albums.get(key)
    if (album) album.songs.push(song)
    else
      albums.set(key, {
        key,
        target,
        artist: target?.albumArtist ?? song.by?.name ?? '',
        songs: [song],
      })
  }
  const filled = ({ target, songs }: SortAlbum): number => (target?.have ?? 0) + songs.length
  return [...albums.values()].sort(
    (a, b) =>
      Number(!a.target) - Number(!b.target) ||
      filled(b) - filled(a) ||
      a.artist.localeCompare(b.artist) ||
      a.key.localeCompare(b.key),
  )
}
