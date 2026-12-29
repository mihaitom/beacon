import { ConnectApiError, fetchConnect } from './http'
import {
  describeTagRefusal,
  type ReleaseCandidate,
  type TagChangeRequest,
  type TagFile,
  type TagSaveRequest,
} from './tagging'
import { ownLibraryErrorKey } from './ownLibrary'

/** The import folder of Beacon's own library (docs/plans/tagging.md, C):
 * music waiting there, and taking it into a library. */

/** `overlap`: the folder is part of a library, or holds one. */
export type ImportFolderState = 'off' | 'ok' | 'overlap' | 'unreachable'

/** `reading`: arrived, and its tags are being read. */
export type ImportAlbumState = 'arriving' | 'reading' | 'ready' | 'queued' | 'taking' | 'failed'

/** Why a match is worth a look: `have` songs of an edition with `of`, for
 * `score` points of 100. */
export interface ImportDoubt {
  /** A shop's name: only that has the album, so it comes without ids. */
  kind: 'missing' | 'extra' | 'pairs' | 'score' | 'lengths' | 'sound' | 'deezer' | 'itunes'
  have: number
  of: number
}

export interface ImportMatch {
  /** Its id at MusicBrainz. */
  release: string
  /** Nothing speaks against it. */
  clear: boolean
  /** Sure as well, only songs of the album are missing. */
  incomplete: boolean
  doubts: ImportDoubt[]
}

/** An album in the folder this one may belong with. */
export interface ImportAkin {
  id: string
  name: string
  folder: string
  /** Only of the album open on its own page; absent from an older library. */
  songs?: Pick<TagFile, 'id' | 'path' | 'fields'>[]
}

/** An album of a library: no name for none, no id until a scan has read it. */
export interface ImportAlbumIn {
  id: string
  name: string
}

export interface ImportAlbum {
  id: string
  /** Another one once a file in it changed. */
  revision: string
  /** '' for files lying loose at the top. */
  folder: string
  /** More than one for an album joined from several; absent from an older
   * library, as `akin` is. */
  folders?: string[]
  /** Looked for together, but nothing proved that they are one album. */
  akin?: ImportAkin[]
  name: string
  artist: string
  year: number
  songs: number
  /** Bytes. */
  size: number
  /** Seconds. */
  duration: number
  formats: string[]
  state: ImportAlbumState
  done: number
  total: number
  /** Why it failed; it can be taken in again. */
  error: string
  detail: string
  /** How many of its songs a library has already, by the library's id. */
  there: Record<string, number>
  /** How many of those are of better quality in the folder. */
  better: Record<string, number>
  /** The album of a library its songs would join, by the library's id: with
   * their own tags, and with those of the match. Absent from an older
   * library. */
  into?: Record<string, { own: ImportAlbumIn; matched: ImportAlbumIn }>
  unreadable: number
  /** How many name no title, artist or album. */
  untagged: number
  /** `unavailable`: MusicBrainz is away, and asked again later. */
  matching: 'waiting' | 'none' | 'found' | 'unavailable' | 'too_many'
  match: ImportMatch | null
}

/** An album taken in since the library started. */
export interface ImportTaken {
  id: string
  name: string
  artist: string
  library: string
  libraryId: number
  songs: number
  /** Songs not taken in, since the library has them. */
  left: number
  /** Songs that take the place of one the library had. */
  replaced: number
  /** '' until the library has read it. */
  albumId: string
  /** Unix seconds. */
  at: number
}

export interface ImportFolder {
  state: ImportFolderState
  /** False where the folder is read-only: files are copied and stay. */
  removes: boolean
  /** Files that were taken in and stayed there, listed no more. */
  kept: number
  /** Seen through for the first time: what is there is not known yet. */
  looking?: boolean
  /** So many of the `toRead` songs are read; both 0 with none to read. */
  read?: number
  toRead?: number
  /** So many of the `inLine` albums being added are done, or failed. */
  through?: number
  inLine?: number
  albums: ImportAlbum[]
  /** Newest first. */
  taken: ImportTaken[]
}

/** The song a library has already. */
export interface ImportThere {
  library: number
  /** The song's id, '' until a scan has read it: not to be replaced yet. */
  id: string
  path: string
  format: string
  /** kbit/s */
  bitrate: number
  /** Seconds. */
  duration: number
  /** Of the file in the folder, against this one. */
  quality: 'better' | 'same' | 'worse'
  /** The same recording, but longer or shorter. */
  otherCut: boolean
  /** It does not play to its end. */
  damaged: boolean
  /** Whether it is damaged could not be found out. */
  unheard: boolean
  /** Still being listened to: whether it is damaged, or the same song at
   * all, is not known yet. */
  checking: boolean
}

export interface ImportFile extends TagFile {
  format: string
  bitrate: number
  there: ImportThere[]
}

export interface ImportAlbumFiles {
  album: ImportAlbum
  /** The edition found for it. */
  release: ReleaseCandidate | null
  files: ImportFile[]
  /** What goes along with the songs: covers, lyrics, booklets. */
  beside: string[]
}

export interface ImportTake {
  id: string
  revision: string
  library: number
  /** With the match the library found itself, cover included. */
  matched: boolean
  /** Null for every song the library does not have yet. */
  files: string[] | null
  /** The library's song each of these files takes the place of, by id. */
  replace: Record<string, string>
  /** Without `files`: better songs take the place of the library's. */
  better: boolean
  changes: TagChangeRequest[]
  /** A cover's id from fetchReleaseCover(), '' to leave the covers. */
  cover: string
  coverMode: TagSaveRequest['coverMode']
}

export interface ImportRefusal {
  id: string
  error: string
  detail: string
}

const OFF: ImportFolder = { state: 'off', removes: true, kept: 0, albums: [], taken: [] }

/** Each album with the edition `library` has it in, 0 for the first one.
 * `off` as well for a library from before there was importing. */
export async function getImportFolder(library = 0): Promise<ImportFolder> {
  try {
    return await fetchConnect<ImportFolder>(`/own-library/import?library=${library}`)
  } catch (error) {
    if (error instanceof ConnectApiError && error.status === 404) return { ...OFF }
    throw error
  }
}

/** Refused with `not_found` once the album is gone from the folder. */
export async function getImportAlbum(id: string, library = 0): Promise<ImportAlbumFiles> {
  const answer = await fetchConnect<ImportAlbumFiles>(
    `/own-library/import/albums/${encodeURIComponent(id)}?library=${library}`,
  )
  // One that could not be read has none.
  const beside = answer.beside ?? []
  return {
    ...answer,
    beside,
    files: answer.files.map((file) => ({ ...file, fields: file.fields ?? {} })),
  }
}

/** How many the library takes in one request, with room to spare. */
const AT_ONCE = 500

/** Has albums taken in, one after the other. One that is refused does not
 * keep the others. */
export async function takeIn(albums: ImportTake[]): Promise<ImportRefusal[]> {
  const refused: ImportRefusal[] = []
  for (let from = 0; from < albums.length; from += AT_ONCE) {
    const answer = await fetchConnect<{ refused: ImportRefusal[] }>('/own-library/import/take', {
      method: 'POST',
      body: { albums: albums.slice(from, from + AT_ONCE) },
    })
    refused.push(...answer.refused)
  }
  return refused
}

/** What waits in line stays in the folder; the album under way is finished. */
export async function stopImport(): Promise<void> {
  await fetchConnect('/own-library/import/stop', { method: 'POST' })
}

/** Makes one album of several, which has an id of its own. Refused with
 * `overlap` when songs are there twice. */
export async function joinImports(albums: string[]): Promise<string> {
  const { id } = await fetchConnect<{ id: string }>('/own-library/import/join', {
    method: 'POST',
    body: { albums },
  })
  return id
}

/** These are not one album, and Beacon does not ask about them again. */
export async function keepImportsApart(albums: string[]): Promise<void> {
  await fetchConnect('/own-library/import/apart', { method: 'POST', body: { albums } })
}

/** Its parts are albums of their own again, and stay that. */
export async function splitImport(album: string): Promise<void> {
  await fetchConnect('/own-library/import/split', { method: 'POST', body: { album } })
}

/** One album refused, where only that one was asked for. */
export class ImportRefused extends Error {
  constructor(
    readonly key: string,
    readonly detail = '',
  ) {
    super(detail || key)
    this.name = 'ImportRefused'
  }
}

export function importErrorKey(error: unknown): string | null {
  return error instanceof ImportRefused ? error.key : ownLibraryErrorKey(error)
}

/** How many of its songs a library could still get. */
export function songsToTake(album: ImportAlbum, library: number): number {
  return Math.max(0, album.songs - album.unreadable - (album.there[library] ?? 0))
}

export type ImportGroup = 'new' | 'together' | 'better' | 'check' | 'failed' | 'there' | 'preparing'

export function isJoined({ folders }: ImportAlbum): boolean {
  return (folders?.length ?? 0) > 1
}

/** Where the tags of new albums come from. */
export type ImportTags = 'musicbrainz' | 'own'

/** MusicBrainz has not answered about it yet. */
export function isSearched({ matching }: ImportAlbum): boolean {
  return matching === 'waiting' || matching === 'unavailable'
}

/** What there is to do about an album, null while it is being added. With
 * tags wanted from MusicBrainz, one without a sure match is looked at; with
 * its own tags, only one whose files do not name themselves. One that may be
 * only a part is looked at before it is filed; with nothing to file, that
 * makes no difference. */
export function importGroup(
  album: ImportAlbum,
  library: number,
  tags: ImportTags = 'musicbrainz',
): ImportGroup | null {
  const { state, match, untagged, better, there } = album
  if (state === 'queued' || state === 'taking') return null
  if (state === 'arriving' || state === 'reading') return 'preparing'
  if (state === 'failed') return state
  if (songsToTake(album, library)) {
    if (album.akin?.length && !isJoined(album)) return 'together'
    if (match?.clear || match?.incomplete) return 'new'
    return !untagged && (tags === 'own' || isSearched(album)) ? 'new' : 'check'
  }
  if (better[library]) return 'better'
  return there[library] ? 'there' : 'check'
}

/** Whether Beacon suggests taking the new file for the old one. */
export function isUpgrade({ id, damaged, quality, otherCut, checking }: ImportThere): boolean {
  return !!id && !checking && (damaged || (quality === 'better' && !otherCut))
}

/** The albums that may be one with this one, itself among them, and the same
 * for each of them. Empty for an album on its own. */
export function togetherWith({ id, akin }: ImportAlbum): string[] {
  return akin?.length ? [id, ...akin.map((other) => other.id)].sort() : []
}

type Translate = (key: string, named: Record<string, unknown>, n?: number) => string

/** "May belong to X and 2 more", '' for an album on its own. */
export function describeAkin(akin: readonly { name: string }[] = [], t: Translate): string {
  const [first] = akin
  if (!first) return ''
  const name = first.name || t('tagging.unnamed', {})
  const more = akin.length - 1
  return more ? t('importing.akinMore', { name, n: more }, more) : t('importing.akin', { name })
}

/** Refusals that read differently here than when editing tags. */
const REFUSALS = [
  'no_library',
  'no_space',
  'not_found',
  'busy',
  'arriving',
  'changed',
  'nothing',
  'overlap',
  'cover_gone',
  'damaged',
  'unheard',
]

/** Why an album was not taken in, in words. */
export function describeImportRefusal(key: string, detail: string, t: Translate): string {
  if (REFUSALS.includes(key)) return t(`importing.refused.${key}`, {})
  return describeTagRefusal(key, detail, t)
}

export function describeImportError(error: unknown, t: Translate): string {
  if (error instanceof ImportRefused) return describeImportRefusal(error.key, error.detail, t)
  const key = ownLibraryErrorKey(error) ?? ''
  const body = error instanceof ConnectApiError ? (error.body as { reason?: unknown } | null) : null
  const reason = key && typeof body?.reason === 'string' ? body.reason : ''
  const message = error instanceof Error ? error.message : String(error)
  return describeImportRefusal(key, reason || message, t)
}
