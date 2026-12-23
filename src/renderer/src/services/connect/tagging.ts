import { ConnectApiError, fetchConnect } from './http'
import { storeCountry } from './previews'
import { ownLibraryErrorKey } from './ownLibrary'
import { isBackingOff } from './pollGate'

/** Tags of Beacon's own library read, matched and written
 * (docs/plans/tagging.md). Reading, writing and the history are the
 * library's, below /library/v1/tagging; what asks MusicBrainz, AcoustID and
 * the Cover Art Archive is connect's own, on the same path. */

/** Tag values by field name; an empty list means none. */
export type TagFields = Record<string, string[]>

/** Why a file cannot be written; '' when it can. */
export type TagLock = '' | 'read_only' | 'hardlinked' | 'unsupported' | 'unreadable'

export interface TagFile {
  id: string
  albumId: string
  path: string
  library: string
  libraryId: number
  /** What the file was when read: a save is refused once it is another. */
  revision: string
  /** Seconds. */
  duration: number
  fields: TagFields
  hasCover: boolean
  locked: TagLock
}

export interface TagTarget {
  songs?: string[]
  albums?: string[]
}

/** In disc and track order. */
export async function readTags(target: TagTarget): Promise<TagFile[]> {
  const { files } = await fetchConnect<{ files: TagFile[] }>('/own-library/tagging/read', {
    method: 'POST',
    body: target,
  })
  return files.map((file) => ({ ...file, fields: file.fields ?? {} }))
}

export interface TagChangeRequest {
  id: string
  revision: string
  /** Only what changes; an empty list removes the field. */
  fields: TagFields
}

export type TagWarningKind = 'split' | 'merge'

export interface TagWarning {
  kind: TagWarningKind
  album: string
}

export interface TagSaveRequest {
  /** What the history calls it. */
  name: string
  changes: TagChangeRequest[]
  /** A cover's id from fetchReleaseCover(), '' to leave the covers. */
  cover: string
  coverMode: 'missing' | 'replace'
  /** Write files that exist under a second name too. */
  hardlinks: boolean
  /** The warnings the administrator accepted. */
  confirm: TagWarningKind[]
}

export function previewTags(
  request: TagSaveRequest,
): Promise<{ warnings: TagWarning[]; files: number }> {
  return fetchConnect('/own-library/tagging/preview', { method: 'POST', body: request })
}

export interface TagChangeStarted {
  id: string
  state: string
}

/** Refused with `confirm` while a warning is not confirmed, `changed`,
 * `busy`, `read_only` or `hardlinked`. */
export function saveTags(request: TagSaveRequest): Promise<TagChangeStarted> {
  return fetchConnect('/own-library/tagging/save', { method: 'POST', body: request })
}

export interface TagValueChange {
  name: string
  before: string[]
  after: string[]
}

export interface TagChangedFile {
  path: string
  title: string
  fields: TagValueChange[]
  /** The cover changed as well. */
  cover: boolean
  /** Fields an undo left alone, since they were changed after the save;
   * `song` when the whole file is gone. */
  skipped: string[]
}

export interface TagChangeSummary {
  id: string
  name: string
  kind: 'save' | 'undo'
  /** Unix seconds. */
  createdAt: number
  state: 'running' | 'done' | 'partial' | 'failed'
  done: number
  total: number
  undoable: boolean
  undone: boolean
  /** Why it failed, '' when it did not. */
  error?: string
  detail?: string
}

export interface TagChange extends TagChangeSummary {
  files: TagChangedFile[]
}

/** As it is sent: without files while none are recorded yet. */
type SentTagChange = TagChangeSummary & { files?: TagChangedFile[] | null }

function isTagChange(value: unknown): value is SentTagChange {
  return typeof value === 'object' && value !== null && 'state' in value && 'kind' in value
}

export async function getTagChange(id: string): Promise<TagChange> {
  const path = `/own-library/tagging/changes/${encodeURIComponent(id)}`
  // fetchConnect takes any answer with an `error` in it for a refusal;
  // here it is a field of the change, empty when nothing went wrong.
  const sent = await fetchConnect<SentTagChange>(path).catch((error: unknown) => {
    if (error instanceof ConnectApiError && isTagChange(error.body)) return error.body
    throw error
  })
  return { ...sent, files: sent.files ?? [] }
}

export interface TagChangeList {
  total: number
  keptDays: number
  changes: TagChangeSummary[]
}

/** The changes, newest first. */
export function listTagChanges(
  filter: { offset?: number; limit?: number; album?: string; song?: string } = {},
): Promise<TagChangeList> {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(filter)) if (value) query.set(key, String(value))
  const qs = query.toString()
  return fetchConnect<TagChangeList>(`/own-library/tagging/changes${qs ? `?${qs}` : ''}`)
}

/** Puts the old values back, or for an undo the new ones again. Refused
 * with `confirm`, `undone` or `nothing_left`. */
export function undoTagChange(
  id: string,
  confirm: TagWarningKind[] = [],
): Promise<TagChangeStarted> {
  return fetchConnect(`/own-library/tagging/changes/${encodeURIComponent(id)}/undo`, {
    method: 'POST',
    body: { confirm },
  })
}

/** How often a running change is asked how far it got. */
export const CHANGE_POLL_MS = 1000
// Asks failing in a row before a change is no longer followed.
const POLL_FAILURES_ALLOWED = 3

function pause(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) return resolve()
    const timer = setTimeout(done, ms)
    function done(): void {
      clearTimeout(timer)
      signal?.removeEventListener('abort', done)
      resolve()
    }
    signal?.addEventListener('abort', done)
  })
}

/** Follows a change to its end. Null once aborted; rejects when it cannot
 * be asked after any more, which says nothing about how it went. */
export async function followTagChange(
  id: string,
  options: { signal?: AbortSignal; onProgress?: (change: TagChange) => void } = {},
): Promise<TagChange | null> {
  const { signal, onProgress } = options
  let failures = 0
  while (!signal?.aborted) {
    if (!isBackingOff()) {
      try {
        const change = await getTagChange(id)
        if (signal?.aborted) return null
        failures = 0
        onProgress?.(change)
        if (change.state !== 'running') return change
      } catch (error) {
        if (signal?.aborted) return null
        failures += 1
        if (failures >= POLL_FAILURES_ALLOWED || ownLibraryErrorKey(error) === 'not_found') {
          throw error
        }
      }
    }
    await pause(CHANGE_POLL_MS, signal)
  }
  return null
}

/** What MusicBrainz is asked with about a file. */
export interface MatchFile {
  id: string
  title: string
  artist: string
  album: string
  albumartist: string
  track: string
  disc: string
  duration: number
  mb_release: string
  mb_recording: string
  mb_releasetrack: string
}

/** The recordings AcoustID heard, by song id. */
export type HeardRecordings = Record<string, string[]>

export interface ReleaseCandidate {
  id: string
  title: string
  artist: string
  date: string
  country: string
  formats: string
  label: string
  catalogNumber: string
  trackCount: number
  disambiguation: string
  /** 0 to 100. */
  score: number
  /** The release the files name already. */
  own: boolean
}

export interface MatchRequest {
  files: MatchFile[]
  artist?: string
  album?: string
  /** A release's MBID or its page on musicbrainz.org. */
  release?: string
  recordings?: HeardRecordings
}

export async function matchReleases(request: MatchRequest): Promise<ReleaseCandidate[]> {
  const { candidates } = await fetchConnect<{ candidates: ReleaseCandidate[] }>(
    '/own-library/tagging/match',
    { method: 'POST', body: request },
  )
  return candidates
}

export interface ReleaseTrack {
  id: string
  disc: number
  position: number
  /** As printed, "A1" on a record. */
  number: string
  title: string
  artist: string
  /** Seconds, 0 when MusicBrainz does not know it. */
  length: number
}

export type PairNote = 'title' | 'length' | 'number'

export interface TrackPair {
  track: string | null
  confidence: 'high' | 'check' | 'none'
  /** What speaks against the pair. */
  notes: PairNote[]
}

export interface ReleaseMatch {
  release: ReleaseCandidate & { releaseGroup: string; hasCover: boolean }
  tracks: ReleaseTrack[]
  pairs: Record<string, TrackPair>
  /** Only what MusicBrainz has; nothing for a file without a track. */
  fields: Record<string, TagFields>
}

export function loadRelease(request: {
  release: string
  files: MatchFile[]
  /** The administrator's own choices: a track's id, or null for none. */
  chosen?: Record<string, string | null>
  recordings?: HeardRecordings
}): Promise<ReleaseMatch> {
  return fetchConnect<ReleaseMatch>('/own-library/tagging/release', {
    method: 'POST',
    body: request,
  })
}

/** Has AcoustID recognise the songs by their sound. */
export function listenToSongs(
  songs: string[],
): Promise<{ recordings: HeardRecordings; releases: string[] }> {
  return fetchConnect('/own-library/tagging/listen', { method: 'POST', body: { songs } })
}

export interface ReleaseCover {
  id: string
  /** A data URL. */
  thumbnail: string
  /** Only the archive knows the release itself. The shops were searched by
   * artist and title, so theirs may be another edition's. */
  source: 'archive' | 'deezer' | 'itunes'
}

/** The release's front cover, or null when nobody has one. */
export async function fetchReleaseCover(
  release: Pick<ReleaseMatch['release'], 'id' | 'releaseGroup' | 'artist' | 'title'>,
): Promise<ReleaseCover | null> {
  try {
    return await fetchConnect<ReleaseCover>('/own-library/tagging/cover', {
      method: 'POST',
      body: {
        release: release.id,
        releaseGroup: release.releaseGroup,
        artist: release.artist,
        album: release.title,
        country: storeCountry(),
      },
    })
  } catch (error) {
    if (ownLibraryErrorKey(error) === 'no_cover') return null
    throw error
  }
}

export interface AcoustIdLink {
  state: 'unavailable' | 'unlinked' | 'linking' | 'linked'
  /** Where Beacon is approved, while linking. */
  url?: string
  code?: string
}

export function getAcoustId(): Promise<AcoustIdLink> {
  return fetchConnect<AcoustIdLink>('/own-library/tagging/acoustid')
}

/** With a key of the user's own, or without one asks AcoustID for a link. */
export function linkAcoustId(key = ''): Promise<AcoustIdLink> {
  return fetchConnect<AcoustIdLink>('/own-library/tagging/acoustid', {
    method: 'POST',
    body: key ? { key } : {},
  })
}

export function unlinkAcoustId(): Promise<AcoustIdLink> {
  return fetchConnect<AcoustIdLink>('/own-library/tagging/acoustid', { method: 'DELETE' })
}

/** Refusals the app words itself (`tagging.refused.*`). */
const REFUSALS = [
  'busy',
  'changed',
  'nothing',
  'field',
  'check',
  'cover_gone',
  'read_only',
  'hardlinked',
  'unsupported',
  'undone',
  'nothing_left',
  'not_admin',
  'not_found',
  'release_not_found',
  'musicbrainz_unreachable',
  'acoustid_unreachable',
  'cover_unreachable',
  'acoustid_key_needed',
  'acoustid_key_rejected',
] as const

type Translate = (key: string, named: Record<string, unknown>) => string

/** A refusal's key, or a failed change's, in words. */
export function describeTagRefusal(key: string, detail: string, t: Translate): string {
  return (REFUSALS as readonly string[]).includes(key)
    ? t(`tagging.refused.${key}`, {})
    : t('tagging.failed', { error: detail || key })
}

/** What went wrong with a call, in words. */
export function describeTagError(error: unknown, t: Translate): string {
  const key = ownLibraryErrorKey(error) ?? ''
  const body = error instanceof ConnectApiError ? (error.body as { reason?: unknown } | null) : null
  const reason = key && typeof body?.reason === 'string' ? body.reason : ''
  const message = error instanceof Error ? error.message : String(error)
  return describeTagRefusal(key, reason || message, t)
}
