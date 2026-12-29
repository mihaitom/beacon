import { fetchConnect, ConnectApiError } from './http'
import type { ImportDoubt } from './importing'
import { describeTagRefusal, type AlbumFilter, type ReleaseCandidate } from './tagging'

/** Many albums of the library matched and tagged in one go
 * (docs/plans/tagging.md). There is one run at a time, kept by the library
 * until it is discarded or another search takes its place. */

/** What is taken from a match: only values a song has none for, or all. */
export type BulkMode = 'missing' | 'all'

/** How the songs are listened to: not at all, by the AcoustIDs the files name
 * and only the others by ear, or every one by ear. */
export type BulkListen = '' | 'known' | 'all'

export type BulkRunState = 'searching' | 'stopped' | 'ready' | 'writing' | 'undoing'

export type BulkAlbumState =
  /** `unavailable`: MusicBrainz is away, and asked again later. */
  | 'waiting'
  | 'unavailable'
  | 'none'
  | 'found'
  | 'queued'
  | 'writing'
  | 'written'
  | 'failed'
  | 'undone'
  /** Settled by hand, or put aside. */
  | 'done'

/** What taking a match over would do to an album. */
export interface BulkEffect {
  fields: string[]
  songs: number
  cover: boolean
  /** It would tear the album apart or join it with another: not done here. */
  regroups: boolean
}

/** One of the library's albums that a joined one is made of. */
export interface BulkPart {
  id: string
  name: string
  artist: string
  coverArt: string
  songs: number
}

export interface BulkAlbum {
  id: string
  name: string
  artist: string
  coverArt: string
  songs: number
  state: BulkAlbumState
  /** Its id at MusicBrainz, '' without one. */
  release: string
  clear: boolean
  /** Sure as well, only songs of the album are missing. */
  incomplete: boolean
  doubts: ImportDoubt[]
  missing: BulkEffect
  all: BulkEffect
  /** Songs that cannot be written. */
  locked: number
  /** Songs whose file has a second name, whether they are written or not. */
  hardlinked?: number
  error: string
  detail: string
  changeId: string
  /** Undone but for values somebody changed since. */
  kept?: boolean
  /** What trying a failed one again does: `search` when its files are other
   * ones by now. '' for nothing. */
  retry: '' | 'write' | 'search' | 'undo'
  /** Albums searched for as one, whose id is that of the largest. This and
   * what follows is absent from an older library. */
  parts?: BulkPart[]
  /** One release has a place for every song of the parts. */
  joins?: boolean
  /** Of the run, looked for together without a proof that they are one. */
  akin?: { id: string; name: string }[]
  /** Not in the run, but by all appearances a part of the same album. */
  beside?: { id: string; name: string }[]
  /** Songs listened to that AcoustID does not know. */
  unknown?: number
}

export interface BulkRun {
  id: string
  /** Unix seconds. */
  createdAt: number
  state: BulkRunState
  searched: number
  total: number
  /** Of the write or undo under way. */
  writing: { done: number; total: number }
  /** How many albums an undo would take back. */
  undoable: number
  /** The music folder cannot be reached, and all waits for it. */
  unreachable: boolean
  /** Stopped, as AcoustID has to be connected first. */
  keyNeeded?: boolean
  /** Files with a second name are written too. Absent from an older library. */
  hardlinks?: boolean
  /** Asked with it, the next answer has only what changed since. */
  rev: string
  full: boolean
  albums: BulkAlbum[]
}

const PATH = '/own-library/tagging/bulk'

async function answered(call: Promise<{ run: BulkRun | null }>): Promise<BulkRun | null> {
  return (await call).run
}

/** Undefined for a library from before there were runs. */
export async function getBulkRun(since = ''): Promise<BulkRun | null | undefined> {
  try {
    const query = since ? `?since=${encodeURIComponent(since)}` : ''
    return await answered(fetchConnect(`${PATH}${query}`))
  } catch (error) {
    if (error instanceof ConnectApiError && error.status === 404) return undefined
    throw error
  }
}

/** The albums named, or all a filter of the overview finds. */
export type BulkTarget = { albums: string[] } | { lacks: AlbumFilter; q: string }

function post(what: string, body?: object): Promise<BulkRun | null> {
  return answered(fetchConnect(`${PATH}/${what}`, { method: 'POST', ...(body ? { body } : {}) }))
}

/** Refused with `busy` while tags are written, `nothing` without albums. */
export const searchBulk = (target: BulkTarget, listen: BulkListen = '') =>
  post('search', { ...target, listen })
export const stopBulk = () => post('stop')
export const resumeBulk = () => post('resume')
export const writeBulk = (albums: string[], mode: BulkMode) => post('write', { albums, mode })
/** The albums with such files are looked at anew. */
export const setBulkHardlinks = (on: boolean) => post('hardlinks', { on })
export const undoBulk = () => post('undo')
/** The parts are albums of their own again, for as long as the run is. */
export const splitBulk = (album: string) => post('split', { album })
export const settleBulk = (albums: string[]) => post('done', { albums })
/** Those settled are searched for anew. */
export const unsettleBulk = (albums: string[]) => post('done', { albums, back: true })

export async function discardBulk(): Promise<void> {
  await fetchConnect(PATH, { method: 'DELETE' })
}

export type BulkRelease = ReleaseCandidate & { releaseGroup: string }

/** The release found for an album, null without one. */
export async function getBulkRelease(album: string): Promise<BulkRelease | null> {
  const { release } = await fetchConnect<{ release: BulkRelease | null }>(
    `${PATH}/albums/${encodeURIComponent(album)}`,
  )
  return release
}

export type BulkGroup =
  'clear' | 'join' | 'check' | 'loose' | 'failed' | 'searching' | 'unchanged' | 'none' | 'written'

export function hasEffect({ fields, cover }: BulkEffect): boolean {
  return fields.length > 0 || cover
}

/** What songs that are on no album together are filed under: by the library,
 * by Picard and by rippers. */
const NO_ALBUM = new Set([
  '',
  '[unknown album]',
  'unknown album',
  '[standalone recordings]',
  '[non-album tracks]',
])

/** Single songs rather than an album. A folder of an album nobody tagged looks
 * the same, so a match that is sure counts more than the name. */
export function isLoose({ name, state, clear, incomplete, joins }: BulkAlbum): boolean {
  if (!NO_ALBUM.has(name.trim().toLowerCase())) return false
  return state === 'none' || (state === 'found' && !clear && !incomplete && !joins)
}

/** What there is to do about an album, null while it is being written. One
 * that joins others replaces values too, so it is never among the clear. */
export function bulkGroup(album: BulkAlbum, mode: BulkMode): BulkGroup | null {
  if (isLoose(album)) return 'loose'
  switch (album.state) {
    case 'queued':
    case 'writing':
      return null
    case 'waiting':
    case 'unavailable':
      return 'searching'
    case 'written':
    case 'undone':
    case 'done':
      return 'written'
    case 'none':
      return album.akin?.length ? 'check' : 'none'
    case 'found':
      if (album.akin?.length) return 'check'
      if (!hasEffect(album[mode])) return 'unchanged'
      if (album[mode].regroups) return 'check'
      if (!album.clear && !album.incomplete) return 'check'
      return album.joins ? 'join' : 'clear'
    default:
      return album.state
  }
}

/** Whether it can be written from the list, rather than on its page. A
 * failed one is tried again, each in the way `retry` says. */
export function canWrite(album: BulkAlbum, mode: BulkMode): boolean {
  if (album.retry === 'search' || album.retry === 'undo') return true
  if (album.state !== 'found' && album.state !== 'failed') return false
  return hasEffect(album[mode]) && !album[mode].regroups && album.error !== 'confirm'
}

/** Still waiting for a decision. */
export function isOpen(album: BulkAlbum): boolean {
  if (album.state === 'found') return hasEffect(album.all)
  return album.state === 'waiting' || album.state === 'unavailable' || album.state === 'failed'
}

/** An album AcoustID knows not one song of. Rare music is like that, and so
 * are files of another album than their tags say. */
export function isUnheardOf({ unknown = 0, songs }: BulkAlbum): boolean {
  return songs >= 3 && unknown >= songs
}

type Translate = (key: string, named: Record<string, unknown>) => string

export function describeBulkRefusal(key: string, detail: string, t: Translate): string {
  return key === 'confirm' ? t('tagging.bulk.regroups', {}) : describeTagRefusal(key, detail, t)
}
