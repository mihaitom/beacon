import type { SortRun, SortSong, SortTarget } from '@/services/connect/artistSort'
import { releaseTypeName } from './releaseTypes'
import { formatDuration } from './songFormat'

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

/** On how many albums the songs of a run are, and what becomes of those. */
export interface SortAlbumCounts {
  before: number
  after: number
  /** The names of those all songs leave, and of those that are new. */
  gone: string[]
  added: string[]
}

/** The albums the songs of a run were on, and are on once it is written.
 * Null where none moves. */
export function sortAlbumCounts(
  songs: readonly SortSong[],
  aloneName = '',
): SortAlbumCounts | null {
  const before = new Map<string, string>()
  const after = new Map<string, string>()
  let moves = false
  for (const song of songs) {
    if (song.why === 'gone') continue
    const was = song.release || `album ${song.albumId}`
    const goal = goalOf(song)
    const to = [song.to, song.maybe].find((target) => target?.release === goal)
    before.set(was, song.album)
    after.set(goal || was, goal ? (to?.album ?? aloneName) : song.album)
    moves ||= Boolean(goal)
  }
  if (!moves) return null
  const only = (albums: Map<string, string>, others: Map<string, string>): string[] =>
    [...albums].filter(([key]) => !others.has(key)).map(([, name]) => name)
  return {
    before: before.size,
    after: after.size,
    gone: only(before, after),
    added: only(after, before),
  }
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

type Translate = (key: string, values?: Record<string, unknown>) => string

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
  const about = target
    ? [target.date.slice(0, 4), kindOf(target.types, t, te)]
    : [t('tools.sort.aloneAlbum')]
  return about.filter(Boolean).join(' · ')
}

/** When an album came out, as what, and how much of it is there. */
export function sortTargetAbout(
  { date, types, of, have }: SortTarget,
  t: Translate,
  te: Exists,
  n: Count,
): string {
  const there = of ? t('tools.sort.tracks', { n: n(Math.min(have, of)), of: n(of) }) : ''
  return [date.slice(0, 4), kindOf(types, t, te), there].filter(Boolean).join(' · ')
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
  const [disc, before] = at ?? []
  if (typeof before !== 'number') return t(`tools.sort.room.${what}`)
  const track = String(before + 1)
  return t(`tools.sort.room.${what}Track`, {
    track: (disc ?? 1) > 1 ? `${disc}-${track}` : track,
  })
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
