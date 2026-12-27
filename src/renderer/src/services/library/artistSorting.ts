import type { SortRun, SortSong, SortTarget } from '@/services/connect/artistSort'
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

/** On how many albums the songs of a run were, and are once it is written.
 * Null where none moves. */
export function sortAlbumCounts(
  songs: readonly SortSong[],
): { before: number; after: number } | null {
  const before = new Set<string>()
  const after = new Set<string>()
  let moves = false
  for (const song of songs) {
    if (song.why === 'gone') continue
    const was = song.release || `album ${song.albumId}`
    const goal = goalOf(song)
    before.add(was)
    after.add(goal || was)
    moves ||= Boolean(goal)
  }
  return moves ? { before: before.size, after: after.size } : null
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
