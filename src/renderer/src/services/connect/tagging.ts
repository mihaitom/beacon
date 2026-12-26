import { randomId } from '../randomId'
import { ConnectApiError, ConnectUnreachableError, fetchConnect } from './http'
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
export type TagLock = '' | 'read_only' | 'hardlinked' | 'unsupported' | 'unreadable' | 'broken'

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
  /** What AcoustID heard in it before, kept by the library. */
  sound?: HeardSound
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
  /** Those of them nobody typed: written as far as the format goes, where
   * a typed value it cannot hold is refused. */
  loose: string[]
  /** It is another song than its tags say: what no field is about goes too,
   * such as lyrics and composer. */
  whole?: boolean
}

export type TagWarningKind = 'split' | 'merge'

export interface TagWarning {
  kind: TagWarningKind
  album: string
}

/** A field nobody typed that a song's format does not hold as it is. */
export interface TagFitted {
  song: string
  field: string
  /** What is written instead, null where the field stays as it was. */
  values: string[] | null
}

export interface TagSaveRequest {
  /** What the history calls it. */
  name: string
  changes: TagChangeRequest[]
  /** A cover's id from fetchReleaseCover(), '' to leave the covers. */
  cover: string
  /** `remove` takes out the pictures there are, without a new one. */
  coverMode: 'missing' | 'replace' | 'remove'
  /** Write files that exist under a second name too. */
  hardlinks: boolean
  /** The warnings the administrator accepted. */
  confirm: TagWarningKind[]
}

export function previewTags(
  request: TagSaveRequest,
): Promise<{ warnings: TagWarning[]; fitted: TagFitted[]; files: number }> {
  return fetchConnect('/own-library/tagging/preview', { method: 'POST', body: request })
}

export interface TagChangeStarted {
  id: string
  state: string
}

/** Refused with `confirm` while a warning is not confirmed, `changed`,
 * `read_only` or `hardlinked`, and as `busy` while something else is at the
 * files, unless `turn` is given: then it waits. */
export function saveTags(request: TagSaveRequest, turn?: Turn): Promise<TagChangeStarted> {
  if (turn) return postPatiently('/own-library/tagging/save', request, turn.signal, turn.onWaiting)
  return fetchConnect('/own-library/tagging/save', { method: 'POST', body: request })
}

export interface TagValueChange {
  name: string
  before: string[]
  after: string[]
}

export interface TagChangedFile {
  path: string
  /** Where a renaming put it, '' otherwise. */
  toPath?: string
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
  /** Files renamed rather than tags written. */
  what?: 'tags' | 'paths'
  /** Unix seconds. */
  createdAt: number
  state: 'running' | 'done' | 'partial' | 'failed'
  done: number
  total: number
  undoable: boolean
  undone: boolean
  /** The album's cover, '' for renamed files. */
  coverArt?: string
  /** Why it failed, '' when it did not. */
  error?: string
  detail?: string
  /** It stands for all saves, or all undos, of one run of many albums. */
  batch?: TagBatch
}

export interface TagBatch {
  run: string
  /** When the first of them was made; createdAt is the last's. */
  since: number
  /** How many albums were written, and how often one was not, or in part. */
  albums: number
  failed: number
}

export interface TagChange extends TagChangeSummary {
  /** How many files it left alone, all or in part. */
  skipped: number
  /** How many files getTagChangeFiles has. */
  listed: number
}

function isTagChange(value: unknown): value is TagChange {
  return typeof value === 'object' && value !== null && 'state' in value && 'kind' in value
}

export async function getTagChange(id: string): Promise<TagChange> {
  const path = `/own-library/tagging/changes/${encodeURIComponent(id)}`
  // fetchConnect takes any answer with an `error` in it for a refusal;
  // here it is a field of the change, empty when nothing went wrong.
  return fetchConnect<TagChange>(path).catch((error: unknown) => {
    if (error instanceof ConnectApiError && isTagChange(error.body)) return error.body
    throw error
  })
}

/** What a change does to its files, a page of them. */
export async function getTagChangeFiles(
  id: string,
  offset: number,
  limit: number,
): Promise<TagChangedFile[]> {
  const { files } = await fetchConnect<{ files: TagChangedFile[] }>(
    `/own-library/tagging/changes/${encodeURIComponent(id)}/files?offset=${offset}&limit=${limit}`,
  )
  return files
}

export interface TagChangeList {
  total: number
  keptDays: number
  changes: TagChangeSummary[]
}

/** What an album's tags can lack, in the order it is said in. */
export const ALBUM_LACKS = ['album', 'title', 'artist', 'year', 'number', 'genre', 'cover'] as const
export type AlbumLack = (typeof ALBUM_LACKS)[number]
/** 'all' is every album, also those that lack nothing. */
export type AlbumFilter = AlbumLack | 'all' | ''

export interface AlbumGap {
  id: string
  name: string
  artist: string
  coverArt: string
  /** Nothing for a tidy one. */
  lacks: AlbumLack[]
}

export interface AlbumGapPage {
  /** All there are, and how many of them lack nothing. */
  albums: number
  tidy: number
  /** How many albums lack what. */
  lacks: Partial<Record<AlbumLack, number>>
  /** How many have a song that sounds like another one, and how many have that
   * or lack something. Not from an older library. */
  other?: number
  open?: number
  /** Left as they are: only a search or 'all' lists them. */
  left?: number
  /** Of `found`, which is a page. */
  total: number
  found: AlbumGap[]
}

/** The albums that lack something, or with words all that have them. */
export function listAlbumGaps(
  filter: { lacks?: AlbumFilter; q?: string; offset?: number; limit?: number } = {},
): Promise<AlbumGapPage> {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(filter)) if (value) query.set(key, String(value))
  return fetchConnect<AlbumGapPage>(`/own-library/tagging/albums?${query}`)
}

/** The changes, newest first; those of a run are one, unless asked for. */
export function listTagChanges(
  filter: {
    offset?: number
    limit?: number
    album?: string
    song?: string
    /** The changes of one run, with the kind of them. */
    batch?: string
    kind?: TagChangeSummary['kind']
    /** Only those not written, or not in full. */
    failed?: boolean
  } = {},
): Promise<TagChangeList> {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(filter)) if (value) query.set(key, String(value))
  const qs = query.toString()
  return fetchConnect<TagChangeList>(`/own-library/tagging/changes${qs ? `?${qs}` : ''}`)
}

/** The connection broke or a proxy gave up; what was asked for may have
 * happened all the same. */
export function isLostAnswer(error: unknown): boolean {
  if (error instanceof ConnectUnreachableError) return true
  return (
    error instanceof ConnectApiError &&
    [502, 503, 504].includes(error.status) &&
    !ownLibraryErrorKey(error)
  )
}

/** What a call waits for before it can begin (the library's Waiting). */
export interface Waiting {
  for: 'scan' | 'measure' | 'duplicates' | 'change'
  /** How far that is; total 0 where it is not known. */
  done: number
  total: number
  /** Others that go first. */
  ahead: number
}

/** For a call that may have to wait for its turn. */
export interface Turn {
  signal: AbortSignal
  /** Null once it does not wait any more. */
  onWaiting: (waiting: Waiting | null) => void
}

/** Whether a change that was sent off is made all the same is not known: no
 * answer came, or connect did not get one from the library. */
export function isOutcomeUnknown(error: unknown): boolean {
  return isLostAnswer(error) || ownLibraryErrorKey(error) === 'own_library_unreachable'
}

const LOST_PAUSE_MS = 3000
const LOST_ALLOWED = 10

/** A call the library may need longer for than a proxy waits: it says that
 * it is still at it, and is asked again until it answers. Named here, so
 * asking again after a broken connection is safe as well.
 *
 * `signal` asks the library to stop. The call still ends with its answer:
 * refused as `cancelled`, or what it did when it was too late for that.
 *
 * Giving up asks it to stop as well: a change that waits would otherwise be
 * made after somebody was told that nothing came of it. */
export async function postPatiently<T extends object>(
  path: string,
  body: unknown,
  signal?: AbortSignal,
  onWaiting?: Turn['onWaiting'],
): Promise<T> {
  signal?.throwIfAborted()
  const call = randomId()
  const cancel = async (): Promise<void> => {
    // One that does not get there is sent again with the next ask.
    await fetchConnect(`/own-library/tagging/calls/${call}`, { method: 'DELETE' }).catch(() => {})
  }
  signal?.addEventListener('abort', cancel, { once: true })
  let lost = 0
  try {
    for (;;) {
      try {
        const answer = await fetchConnect<T | { pending: string; waiting?: Waiting }>(
          `${path}?call=${call}`,
          {
            method: 'POST',
            body,
          },
        )
        if (!('pending' in answer)) return answer
        onWaiting?.(answer.waiting ?? null)
        lost = 0
      } catch (error) {
        if (!isLostAnswer(error)) throw error
        if (isBackingOff() || ++lost > LOST_ALLOWED) {
          void cancel()
          throw error
        }
        await pause(LOST_PAUSE_MS)
      }
      if (signal?.aborted) await cancel()
    }
  } finally {
    signal?.removeEventListener('abort', cancel)
  }
}

/** Puts the old values back, or for an undo the new ones again. Refused
 * with `confirm`, `undone` or `nothing_left`. */
export function undoTagChange(
  id: string,
  confirm: TagWarningKind[] = [],
  turn?: Turn,
): Promise<TagChangeStarted> {
  return postPatiently(
    `/own-library/tagging/changes/${encodeURIComponent(id)}/undo`,
    { confirm },
    turn?.signal,
    turn?.onWaiting,
  )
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

/** What AcoustID knows a song's sound as. */
export interface HeardSound {
  /** AcoustID's own id, '' when it does not know the sound. */
  id: string
  /** Without a doubt, so it may speak against the tags. */
  sure: boolean
  /** The recordings filed under it, some without a name. */
  songs: { id: string; title: string; artists: { id: string; name: string }[] }[]
}

/** By song id. */
export type HeardSounds = Record<string, HeardSound>

export interface ReleaseCandidate {
  id: string
  title: string
  artist: string
  date: string
  country: string
  /** Everywhere it came out, the preferred ones first. */
  countries: string[]
  /** The primary type, then the secondary ones, in MusicBrainz' words. */
  types: string[]
  formats: string
  label: string
  catalogNumber: string
  trackCount: number
  disambiguation: string
  /** 0 to 100. */
  score: number
  /** The release the files name already. */
  own: boolean
  /** An album of it in the library, beside the files: how many songs it has,
   * and whether they would complete it. */
  there: { songs: number; completes: boolean } | null
}

export interface MatchRequest {
  files: MatchFile[]
  artist?: string
  album?: string
  /** A release's MBID or its page on musicbrainz.org. */
  release?: string
  sounds?: HeardSounds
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

/** What the file itself says about its track, whatever its tags do (_fit()
 * in connect/core/tag_match.py): `other` is another song by its sound,
 * `double` a second file of a track that is taken. */
export type TrackFit = 'fits' | 'length' | 'other' | 'unsure' | 'double' | 'none'

export interface FiledSong {
  /** "Artist - Title". */
  song: string
  /** How many of the sound's recordings are that song. */
  entries: number
}

export interface TrackPair {
  track: string | null
  confidence: 'high' | 'check' | 'none'
  /** What speaks against the pair. */
  notes: PairNote[]
  /** Without a track: the one it would be, had another file not got it. */
  given?: string | null
  fit: TrackFit
  /** Its sound against its own tags; nothing where that cannot be said. */
  tagged?: SoundVerdict
  /** The track as AcoustID names it, where it hears that; the likelier song
   * where the track is `stray`: hardly ever filed under the sound. */
  heard?: string
  stray?: boolean
  /** The songs filed under the sound, where they are several, likeliest first. */
  sounds?: FiledSong[]
}

export interface ReleaseMatch {
  release: ReleaseCandidate & { releaseGroup: string; hasCover: boolean }
  tracks: ReleaseTrack[]
  pairs: Record<string, TrackPair>
  /** Only what MusicBrainz has; nothing for a file without a track. */
  fields: Record<string, TagFields>
  /** The songs the library has of it beside the files, by track. */
  there: Record<string, SongThere>
}

export interface SongThere {
  id: string
  title: string
  path: string
  duration: number
}

export function loadRelease(request: {
  release: string
  files: MatchFile[]
  /** The administrator's own choices: a track's id, or null for none. */
  chosen?: Record<string, string | null>
  sounds?: HeardSounds
  /** Other songs with wrong tags, which do not count as being there. */
  beside?: string[]
}): Promise<ReleaseMatch> {
  return fetchConnect<ReleaseMatch>('/own-library/tagging/release', {
    method: 'POST',
    body: request,
  })
}

/** How many of the files an edition fits. `off` are on one of its tracks
 * and are not that song. */
export interface EditionFit {
  files: number
  fits: number
  off: number
}

export function fitRelease(
  request: { release: string; files: MatchFile[]; sounds?: HeardSounds },
  signal?: AbortSignal,
): Promise<EditionFit> {
  return fetchConnect<EditionFit>('/own-library/tagging/fit', {
    method: 'POST',
    body: request,
    signal,
  })
}

/** An album or a single a song came out on. */
export interface SongOption {
  title: string
  artist: string
  /** Seconds, 0 when MusicBrainz does not know it. */
  length: number
  track: string
  release: string
  album: string
  albumArtist: string
  date: string
  types: string[]
  /** The library has songs of the album, beside the file. */
  there?: {
    songs: number
    /** How many the album has, 0 when that is not known. */
    of: number
    /** The path of the very song, where it is one of them. */
    double: string
  }
}

/** A song with the albums it came out on, the first being the likeliest. */
export interface SongAlbums {
  /** "Artist - Title". */
  song: string
  /** Its first artist, or '' where that is not kept. */
  by: string
  /** How many of the sound's recordings are that song; 0 for one searched
   * for by its name. */
  entries: number
  /** The first album has the song in the file's length, and the library lacks
   * it there. */
  fits: boolean
  options: SongOption[]
}

export interface FoundSong {
  /** There is no doubt which song it is, and nothing against the first album. */
  clear: boolean
  /** Only the first of these. */
  one?: boolean
  songs: SongAlbums[]
  /** The other files of it, if there are any. */
  elsewhere?: SongElsewhere
}

export interface FileQuality {
  /** "MP3" */
  format: string
  /** kbit/s, 0 when not known. */
  bitrate: number
}

/** One of several files of a song. */
export interface SongFile extends FileQuality {
  id: string
  title: string
  artist: string
  album: string
  path: string
  /** `right`: it was heard to be what they say. `unsure`: nobody can say. */
  tags: 'right' | 'unsure' | 'wrong'
  /** In seconds. */
  duration: number
  /** Than the best of them. */
  worse: boolean
  /** The accounts that see another one of the files but not this one. */
  losing: string[]
}

export interface SongElsewhere {
  /** The one asked about first. */
  files: SongFile[]
  /** The one to keep, going by quality. */
  best: string
}

/** Whether AcoustID surely hears the song a file should be. */
export type SoundVerdict = 'same' | 'other'

export interface FoundSongs {
  /** Each with where it came out; nothing for a file nobody knows. */
  songs: Record<string, FoundSong>
}

/** `beside` are other songs with wrong tags: they say nothing about what the
 * library has. */
export function findSongs(
  files: MatchFile[],
  sounds: HeardSounds,
  beside: string[] = [],
): Promise<FoundSongs> {
  return fetchConnect<FoundSongs>('/own-library/tagging/songs', {
    method: 'POST',
    body: { files, sounds, beside },
  })
}

/** The same for a song by its name. */
export async function searchSong(song: {
  title: string
  artist: string
  duration: number
  /** The song of the library it is for. */
  file: string
  beside?: string[]
}): Promise<SongAlbums[]> {
  const { songs } = await fetchConnect<{ songs: SongAlbums[] }>(
    '/own-library/tagging/songs/search',
    { method: 'POST', body: song },
  )
  return songs
}

/** So many at once: a long album on a slow share would take longer than a
 * proxy waits for an answer. */
const LISTENED_AT_ONCE = 40

/** What AcoustID hears in each song. `wanted` is asked before each part. */
export async function listenToSongs(
  songs: string[],
  wanted: () => boolean = () => true,
): Promise<HeardSounds> {
  const heard: HeardSounds = {}
  for (let start = 0; start < songs.length && wanted(); start += LISTENED_AT_ONCE) {
    const some = songs.slice(start, start + LISTENED_AT_ONCE)
    const { sounds } = await fetchConnect<{ sounds: HeardSounds }>('/own-library/tagging/listen', {
      method: 'POST',
      body: { songs: some },
    })
    Object.assign(heard, sounds)
  }
  return heard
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

/** The small cover of just this edition, '' when the archive has none. */
export async function fetchEditionCover(release: string, signal?: AbortSignal): Promise<string> {
  const { thumbnail } = await fetchConnect<{ thumbnail: string }>(
    '/own-library/tagging/edition-cover',
    { method: 'POST', body: { release }, signal },
  )
  return thumbnail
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
  'broken',
  'taken',
  'denied',
  'unreachable',
  'interrupted',
  'undone',
  'nothing_left',
  'not_admin',
  'not_found',
  'release_not_found',
  'musicbrainz_unreachable',
  'acoustid_unreachable',
  'cover_unreachable',
  'cover_left',
  'unreadable',
  'too_many',
  'acoustid_key_needed',
  'acoustid_key_rejected',
] as const

type Translate = (key: string, named: Record<string, unknown>) => string

/** A field's name; one this app does not know yet stands for itself. */
export function tagFieldLabel(field: string, t: Translate): string {
  const key = field === 'cover' ? 'tagging.cover.title' : `tagging.fields.${field}`
  const label = t(key, {})
  return label === key ? field : label
}

/** A refusal's key, or a failed change's, in words. About one file, the
 * detail is its path, the field and the reason, a line each (Detail() in
 * library/internal/tagging). The reason is the library's, in English. */
export function describeTagRefusal(key: string, detail: string, t: Translate): string {
  if (!(REFUSALS as readonly string[]).includes(key)) {
    return t('tagging.failed', { error: detail || key })
  }
  const words = t(`tagging.refused.${key}`, {})
  const [path = '', field = '', reason = ''] = detail.split('\n')
  if (!detail.includes('\n')) return words
  const about = [path.slice(path.lastIndexOf('/') + 1), field && tagFieldLabel(field, t), reason]
  return `${words} (${about.filter(Boolean).join(': ')})`
}

/** What went wrong with a call, in words. */
export function describeTagError(error: unknown, t: Translate): string {
  const key = ownLibraryErrorKey(error) ?? ''
  const body = error instanceof ConnectApiError ? (error.body as { reason?: unknown } | null) : null
  const reason = key && typeof body?.reason === 'string' ? body.reason : ''
  const message = error instanceof Error ? error.message : String(error)
  return describeTagRefusal(key, reason || message, t)
}
