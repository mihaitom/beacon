import { browserName, systemName } from '@/services/userAgent'
import { fetchConnect } from './http'
import { ownLibraryErrorKey } from './ownLibraryError'
import { postPatiently, type Turn } from './patiently'
import type { LoginAccess } from './types'

export { ownLibraryErrorKey } from './ownLibraryError'

/** Beacon's own library's accounts, through connect (connect/routes/
 * own_library.py, library/internal/api/accounts.go). The library takes the
 * account password only here and at sign-in; everything else signs in with
 * a password it generated. */

export interface OwnLibrarySignIn {
  /** The account's, random. Absent from a library older than this. */
  id?: string
  username: string
  /** Generated for this sign-in: what the Subsonic credential is built from. */
  password: string
  admin: boolean
  /** This device's key to the access for a login page in front of it. */
  access_key?: string
}

/** The account password for a generated one, or null when the server is
 * not Beacon's own library and the login goes on as for any other. */
export async function signInToOwnLibrary(req: {
  url: string
  username: string
  password: string
  name: string
  internalUrl?: string
  access?: LoginAccess
}): Promise<OwnLibrarySignIn | null> {
  try {
    return await fetchConnect<OwnLibrarySignIn>('/own-library/sign-in', {
      method: 'POST',
      withSession: false,
      body: {
        url: req.url,
        username: req.username,
        password: req.password,
        name: req.name,
        internal_url: req.internalUrl ?? '',
        ...(req.access ? { access: req.access } : {}),
      },
    })
  } catch (error) {
    if (ownLibraryErrorKey(error) === 'not_own_library') return null
    throw error
  }
}

/** What the login page offers instead of the login: setting up the first
 * account, or a new administrator password with a code from setup-code.
 * '' when neither, and for every server but a library this instance is
 * locked to. */
export type OwnLibrarySetupState = 'first' | 'reset' | ''

export async function getOwnLibrarySetup(): Promise<OwnLibrarySetupState> {
  const answer = await fetchConnect<{ state: OwnLibrarySetupState }>('/own-library/setup', {
    withSession: false,
  })
  return answer.state
}

/** The folders below the music the first library can be; '' is all of it.
 * Refused with wrong_code, which is how the form checks the code first. */
export interface SetupFolders {
  /** '' for the whole music folder, then the folders right below it. */
  folders: string[]
  /** The folders mounted on their own: likely a library each. */
  mounted: string[]
  /** The whole collection is mounted at the music folder itself, so the
   * folders below it are most likely artists. */
  rootMounted: boolean
}

export function getSetupFolders(code: string): Promise<SetupFolders> {
  return fetchConnect<SetupFolders>('/own-library/setup/folders', {
    method: 'POST',
    withSession: false,
    body: { code },
  })
}

/** The first administrator and library; answered with a sign-in. */
export function setUpOwnLibrary(req: {
  code: string
  username: string
  password: string
  libraryName: string
  folder: string
  /** A library per folder, named after it, in place of folder. */
  libraries?: string[]
  name: string
}): Promise<OwnLibrarySignIn> {
  return fetchConnect<OwnLibrarySignIn>('/own-library/setup', {
    method: 'POST',
    withSession: false,
    body: req,
  })
}

/** A new password for an administrator; answered with a sign-in. */
export function resetOwnLibraryAdmin(req: {
  code: string
  username: string
  password: string
  name: string
}): Promise<OwnLibrarySignIn> {
  return fetchConnect<OwnLibrarySignIn>('/own-library/setup/reset', {
    method: 'POST',
    withSession: false,
    body: req,
  })
}

/** What a sign-in is listed as in the account's passwords, so the listener
 * can tell which one to revoke: "Beacon, Firefox on Linux". */
export function signInName(userAgent: string, touch: boolean): string {
  const browser = browserName(userAgent)
  const system = systemName(userAgent, touch)
  if (browser === 'Beacon desktop app') return system ? `Beacon desktop app on ${system}` : browser
  const parts = [browser, system].filter(Boolean).join(' on ')
  return parts ? `Beacon, ${parts}` : 'Beacon'
}

/** What a sign-in made to link another Beacon's library is listed as there:
 * this Beacon by its address, or the desktop app. */
export function linkedSignInName(host: string, userAgent: string, desktop: boolean): string {
  if (desktop || !host) return signInName(userAgent, false)
  return `Beacon at ${host}, as a linked server`
}

/** Revokes this sign-in's password. */
export function signOutOfOwnLibrary(): Promise<unknown> {
  return fetchConnect('/own-library/sign-out', { method: 'POST' })
}

export type PasswordKind = 'sign_in' | 'app'

export interface AppPassword {
  id: string
  kind: PasswordKind
  name: string
  /** ISO time. */
  created: string
  lastUsed: string | null
  /** The one this sign-in uses. */
  current: boolean
  /** What stream sends this app unless it asks itself: '' is the file. */
  streamFormat: StreamFormat
  /** kbps, 0 for no limit. */
  streamMaxBitRate: number
  /** A paired Beacon's (a device key): it always gets the file. */
  forBeacon: boolean
}

export type StreamFormat = '' | 'mp3' | 'opus' | 'aac' | 'flac'

export function listAppPasswords(): Promise<AppPassword[]> {
  return fetchConnect<AppPassword[]>('/own-library/account/passwords')
}

/** The password is in the answer this once, never again. `password` is
 * one the account chose; left empty, the library makes one. */
export function createAppPassword(
  name: string,
  password = '',
): Promise<AppPassword & { password: string }> {
  return fetchConnect('/own-library/account/passwords', {
    method: 'POST',
    body: password ? { name, password } : { name },
  })
}

/** Only an app's password has one: Beacon transcodes in connect. */
export function setAppStream(
  id: string,
  streamFormat: StreamFormat,
  streamMaxBitRate: number,
): Promise<unknown> {
  return fetchConnect(`/own-library/account/passwords/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: { streamFormat, streamMaxBitRate },
  })
}

export function revokeAppPassword(id: string): Promise<unknown> {
  return fetchConnect(`/own-library/account/passwords/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

export type ScrobbleKind = 'listenbrainz' | 'custom'

/** Why a target's last delivery failed; '' when it worked. */
export type ScrobbleProblem = '' | 'token' | 'not_listenbrainz' | 'unreachable' | 'busy' | 'failed'

/** A service the account's plays are scrobbled to. */
export interface ScrobbleTarget {
  id: string
  kind: ScrobbleKind
  url: string
  /** The account there the token belongs to. */
  remoteUser: string
  /** ISO times. */
  created: string
  lastSent: string | null
  problem: ScrobbleProblem
  problemAt: string | null
  /** Plays it has not taken yet. */
  waiting: number
}

export function listScrobbleTargets(): Promise<ScrobbleTarget[]> {
  return fetchConnect<ScrobbleTarget[]>('/own-library/account/scrobbling')
}

/** Checked with the service first: refused with the key scrobble_token,
 * scrobble_unreachable, scrobble_not_listenbrainz or scrobble_address. The
 * same address again gives it a new token. */
export function addScrobbleTarget(target: {
  kind: ScrobbleKind
  url?: string
  token: string
}): Promise<ScrobbleTarget> {
  return fetchConnect('/own-library/account/scrobbling', { method: 'POST', body: target })
}

export function removeScrobbleTarget(id: string): Promise<unknown> {
  return fetchConnect(`/own-library/account/scrobbling/${encodeURIComponent(id)}`, {
    method: 'DELETE',
  })
}

/** Which editions a MusicBrainz match lists first. Types are MusicBrainz'
 * names, countries its codes. */
export interface TagPreferences {
  /** Preferred, the first one most. */
  types: string[]
  avoidTypes: string[]
  /** Preferred, the first one most. */
  countries: string[]
}

/** What an administrator sets for the whole own library. */
export interface OwnLibrarySettings {
  /** Asks Deezer and ListenBrainz for similar songs and artists, top songs
   * and artist pictures, sending them artist names. */
  externalInfo: boolean
  /** A song in two libraries is no duplicate, and nothing is sorted out for a
   * copy in another one. Absent from an older library. */
  librariesApart?: boolean
  /** Not there on a server older than they are. */
  tagPreferences?: TagPreferences
}

export function getOwnLibrarySettings(): Promise<OwnLibrarySettings> {
  return fetchConnect<OwnLibrarySettings>('/own-library/settings')
}

export function changeOwnLibrarySettings(
  change: Partial<OwnLibrarySettings>,
): Promise<OwnLibrarySettings> {
  return fetchConnect('/own-library/settings', { method: 'PATCH', body: change })
}

export function changeOwnPassword(currentPassword: string, password: string): Promise<unknown> {
  return fetchConnect('/own-library/account', {
    method: 'PATCH',
    body: { currentPassword, password },
  })
}

export interface LibraryUser {
  id: string
  username: string
  admin: boolean
  /** The ids of the libraries it sees, an administrator's too. */
  libraries: number[]
  /** Other apps may download (Subsonic's downloadRole). */
  download: boolean
}

export function listUsers(): Promise<LibraryUser[]> {
  return fetchConnect<LibraryUser[]>('/own-library/users')
}

export function createUser(user: {
  username: string
  password: string
  admin: boolean
  libraries: number[]
  download: boolean
}): Promise<LibraryUser> {
  return fetchConnect<LibraryUser>('/own-library/users', { method: 'POST', body: user })
}

export function updateUser(
  id: string,
  change: { password?: string; admin?: boolean; libraries?: number[]; download?: boolean },
): Promise<LibraryUser> {
  return fetchConnect<LibraryUser>(`/own-library/users/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    body: change,
  })
}

export function deleteUser(id: string): Promise<unknown> {
  return fetchConnect(`/own-library/users/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

/** A library as its administrator manages it. */
export interface OwnLibrary {
  id: number
  name: string
  /** Below the music folder, '' for all of it. */
  folder: string
  songs: number
  /** False until a scan has read it once; songs means nothing till then. */
  read: boolean
  /** Its folder was missing or unreadable at the last scan. */
  unavailable: boolean
  /** The ids of the accounts that see it. */
  users: string[]
  /** How its files are named (services/connect/filePaths.ts). */
  pattern?: string
}

export interface LibraryFolder {
  folder: string
  /** False where a library already holds it, or it holds one. */
  free: boolean
}

export function listLibraries(): Promise<OwnLibrary[]> {
  return fetchConnect<OwnLibrary[]>('/own-library/libraries')
}

export function listLibraryFolders(): Promise<LibraryFolder[]> {
  return fetchConnect<LibraryFolder[]>('/own-library/libraries/folders')
}

export function createLibrary(library: {
  name: string
  folder: string
  users: string[]
}): Promise<OwnLibrary> {
  return fetchConnect<OwnLibrary>('/own-library/libraries', { method: 'POST', body: library })
}

export function updateLibrary(
  id: number,
  change: { name?: string; users?: string[]; pattern?: string },
): Promise<OwnLibrary> {
  return fetchConnect<OwnLibrary>(`/own-library/libraries/${id}`, {
    method: 'PATCH',
    body: change,
  })
}

/** Those with a `turn` wait for whatever is at the files (stores/turns.ts). */
export function deleteLibrary(id: number, turn: Turn): Promise<object> {
  return postPatiently(`/own-library/libraries/${id}`, undefined, turn, 'DELETE')
}

/** One kind of measured value in a library, in present songs, each in one
 * count or none (store.CoverageCount): done have it, open lack it and a run
 * without overwriting takes them on, partial were measured and got a track
 * gain but no album gain (never for tempo), unsure were measured and got no
 * value. The rest are in a format that is not written. */
export interface MeasureCount {
  done: number
  open: number
  partial: number
  unsure: number
}

/** A library as the tools page shows it. */
export interface MeasureLibrary {
  id: number
  name: string
  /** False when its music is mounted read-only: nothing of it is measured. */
  writable: boolean
  songs: number
  /** In a format the measuring writes. */
  writableSongs: number
  loudness: MeasureCount
  tempo: MeasureCount
}

export function listMeasureLibraries(): Promise<MeasureLibrary[]> {
  return fetchConnect<{ libraries: MeasureLibrary[] }>('/own-library/').then((a) => a.libraries)
}

/** Why a run left a song as it was (library/internal/measure, Problem). */
export type MeasureProblemKind =
  'changed' | 'hardlinked' | 'unsupported' | 'broken' | 'mixed_album_gain' | 'unreadable' | 'failed'

export interface MeasureProblem {
  library: string
  path: string
  kind: MeasureProblemKind
  detail?: string
}

/** The last run, or the one going; nothing ran since the start while
 * started is null. */
export interface MeasureStatus {
  running: boolean
  paused: boolean
  albums: number
  albumsDone: number
  written: number
  unchanged: number
  /** Libraries mounted read-only, by name. */
  readOnly: string[]
  /** The first few hundred; problemCount counts on. */
  problems: MeasureProblem[]
  problemCount: number
  error?: string
  started: string | null
  finished: string | null
}

export interface MeasureRequest {
  loudness: boolean
  tempo: boolean
  overwrite: boolean
  hardlinks: boolean
}

export function getMeasureStatus(): Promise<MeasureStatus> {
  return fetchConnect<MeasureStatus>('/own-library/measure')
}

/** Refused with `running` while one runs. */
export function startMeasuring(req: MeasureRequest): Promise<MeasureStatus> {
  return fetchConnect<MeasureStatus>('/own-library/measure', { method: 'POST', body: req })
}

export function controlMeasuring(action: 'pause' | 'resume' | 'stop'): Promise<MeasureStatus> {
  return fetchConnect<MeasureStatus>(`/own-library/measure/${action}`, { method: 'POST' })
}

/** The duplicate search running, or the last one (library/internal/
 * duplicates). phase is `read` while files are hashed, `compare` while
 * songs are compared. */
export interface DuplicateSearch {
  running: boolean
  phase: string
  done: number
  total: number
  error?: string
  started: string | null
  finished: string | null
  /** Searched within each library: the one being searched, of how many. */
  part: number
  parts: number
}

/** What a search takes in: libraries by id, all of them when empty, and
 * whether copies were compared only within each one. */
export interface DuplicateScope {
  libraries: number[]
  within: boolean
  /** In a listing: the last search took in every library. Libraries empty
   * without it: the ones it took in were deleted since. */
  all?: boolean
}

export type DuplicateKind = 'exact' | 'audio' | 'tags' | 'sound'

/** A copy with what the accounts keep about it. */
export interface DuplicateCopy {
  id: string
  library: string
  path: string
  suffix: string
  bitrate: number
  sampleRate: number
  bitDepth: number
  size: number
  duration: number
  title: string
  artist: string
  album: string
  albumId: string
  libraryId: number
  favourites: number
  ratings: number
  plays: number
  playlists: number
  /** In a group listing: the accounts that see another copy of the group
   * but not this one, out of whose reach keeping it takes their history. */
  losingIfKept?: string[]
  /** In a group listing: another program damaged it. */
  damaged?: boolean
  /** The sound check heard another song than the tags name. */
  misnamed?: boolean
}

export interface DuplicateGroup {
  id: string
  kind: DuplicateKind
  /** The copy the library suggests keeping; songs come best first. */
  suggested: string
  songs: DuplicateCopy[]
}

export interface DuplicateList {
  /** When the last search ended; null before the first. */
  searchedAt: string | null
  /** What the last search took in; the next one starts from it. */
  scope: DuplicateScope
  total: number
  /** Whether groups were kept apart, which forgetDuplicatesApart() undoes. */
  apart: boolean
  /** Only a new search finds some duplicates: the last one has them together
   * with copies in libraries that are kept apart by now. Absent from an older
   * library. */
  hidden?: boolean
  groups: DuplicateGroup[]
  /** The copies moved into the duplicates folders, deleted 30 days after;
   * nextAt in Unix seconds, 0 with none. */
  trash: { files: number; nextAt: number }
}

export function getDuplicateSearch(): Promise<DuplicateSearch> {
  return fetchConnect<DuplicateSearch>('/own-library/duplicates/search')
}

/** Refused with `running` while a search or a decision runs. */
/** Of these libraries, of all with none. Whether copies are compared across them
 * is the administrator's setting. */
export function startDuplicateSearch(libraries: number[]): Promise<DuplicateSearch> {
  return fetchConnect<DuplicateSearch>('/own-library/duplicates/search', {
    method: 'POST',
    body: { libraries },
  })
}

export function stopDuplicateSearch(): Promise<DuplicateSearch> {
  return fetchConnect<DuplicateSearch>('/own-library/duplicates/search/stop', { method: 'POST' })
}

/** A page of the last search's groups, of one kind or all, with a copy in
 * one library or any (0), with every word in a title, artist, album or
 * path. */
export function listDuplicates(filter: {
  kind?: DuplicateKind | ''
  library?: number
  words?: string
  offset?: number
}): Promise<DuplicateList> {
  const query = new URLSearchParams()
  if (filter.kind) query.set('kind', filter.kind)
  if (filter.library) query.set('library', String(filter.library))
  if (filter.words?.trim()) query.set('q', filter.words.trim())
  if (filter.offset) query.set('offset', String(filter.offset))
  const qs = query.toString()
  return fetchConnect<DuplicateList>(`/own-library/duplicates${qs ? `?${qs}` : ''}`)
}

/** Keeps one copy and moves the others into their library's duplicates
 * folder, every account's history going to the kept one. Refused with
 * `gone`, `changed` or `move_failed`. */
export function resolveDuplicates(
  groupId: string,
  keep: string,
  turn: Turn,
): Promise<{ kept: DuplicateCopy; moved: string[] }> {
  const path = `/own-library/duplicates/${encodeURIComponent(groupId)}/resolve`
  return postPatiently(path, { keep }, turn)
}

/** Keeps one of two songs that no search has to have found; nothing is moved
 * where the other is gone already. Refused as resolveDuplicates(), and with
 * `busy` or `running` while something else is at the files. */
export function keepOneOf(
  keep: string,
  drop: string,
): Promise<{ kept: DuplicateCopy; moved: string[] }> {
  return fetchConnect('/own-library/duplicates/keep', { method: 'POST', body: { keep, drop } })
}

/** Says a group's copies are not duplicates: it leaves the list, and no
 * search finds them together again unless another copy joins. Refused
 * with `gone`. */
export function keepDuplicatesApart(groupId: string): Promise<{ done: boolean }> {
  return fetchConnect(`/own-library/duplicates/${encodeURIComponent(groupId)}/apart`, {
    method: 'POST',
  })
}

/** Lets the next search find the groups kept apart again. */
export function forgetDuplicatesApart(): Promise<{ done: boolean }> {
  return fetchConnect('/own-library/duplicates/apart', { method: 'DELETE' })
}

/** What the accounts keep about a song, or songs, over all of them. */
export interface MissingHeld {
  favourites: number
  ratings: number
  plays: number
  playlists: number
}

/** A song whose file a scan no longer found (GET /library/v1/missing). */
export interface MissingSong extends MissingHeld {
  id: string
  path: string
  title: string
  artist: string
  album: string
  libraryId: number
  library: string
  /** Bytes, of the file when it was last there. */
  size: number
  /** Unix seconds. */
  missingSince: number
  /** Plays of it still to be sent on: it cannot be removed till then. */
  waiting: boolean
}

export interface MissingList {
  total: number
  /** Of total, the songs that wait for their plays to be sent on. */
  waiting: number
  /** What removing all of them takes along, the waiting ones left out. */
  removable: MissingHeld
  /** Stands for all of them, for removeAllMissing. */
  state: string
  songs: MissingSong[]
}

/** A page of the missing songs, longest gone first, of one library or all. */
export function listMissing(offset = 0, library = 0): Promise<MissingList> {
  const query = new URLSearchParams()
  if (offset) query.set('offset', String(offset))
  if (library) query.set('library', String(library))
  const qs = query.toString()
  return fetchConnect<MissingList>(`/own-library/missing${qs ? `?${qs}` : ''}`)
}

/** A present song offered to take a missing one's place. */
export interface Successor extends DuplicateCopy {
  /** Why it is suggested; empty for one found by words. */
  reason: 'recording' | 'fingerprint' | 'tags' | ''
  /** Accounts that see the missing song but not this one. */
  losingReach: string[]
}

/** Without words the songs suggested as a missing one's new file, best
 * first; with words the present songs they find. */
export function listSuccessors(songId: string, words = ''): Promise<{ songs: Successor[] }> {
  const q = words.trim() ? `?q=${encodeURIComponent(words.trim())}` : ''
  return fetchConnect(`/own-library/missing/${encodeURIComponent(songId)}/successors${q}`)
}

/** Hands a missing song's history to a present song and removes it.
 * Refused with `not_found` or `successor_gone`. */
export function takeOverMissing(
  songId: string,
  successor: string,
  turn: Turn,
): Promise<{ kept: DuplicateCopy; moved: string[] }> {
  const path = `/own-library/missing/${encodeURIComponent(songId)}/successor`
  return postPatiently(path, { song: successor }, turn)
}

export interface MissingRemoved {
  removed: number
  /** Left alone: plays of them still to be sent on. */
  waiting: number
}

/** Forgets the given missing songs for good, with their marks, plays and
 * places. */
export function removeMissing(ids: string[], turn: Turn): Promise<MissingRemoved> {
  return postPatiently('/own-library/missing/remove', { ids }, turn)
}

/** The same for every missing song: asked for by name, never implied by
 * an empty list. Refused with `list_changed` when others are missing by now
 * than in the list `state` is of. */
export function removeAllMissing(
  library: number,
  state: string,
  turn: Turn,
): Promise<MissingRemoved> {
  const body = library ? { all: true, state, library } : { all: true, state }
  return postPatiently('/own-library/missing/remove', body, turn)
}

/** What deleting songs and albums would take, asked before it is done. */
export interface DeletePreview {
  songs: number
  held: MissingHeld
  /** Libraries mounted read-only: nothing of them can be deleted. */
  readOnly: string[]
  /** How long the files stay in the trash. */
  keptDays: number
  /** Stands for the songs, for deleteSongs. */
  state: string
}

export interface DeleteTarget {
  songs?: string[]
  albums?: string[]
}

export function previewDelete(target: DeleteTarget): Promise<DeletePreview> {
  return fetchConnect('/own-library/songs/delete/preview', { method: 'POST', body: target })
}

/** Moves songs, and albums with all their songs, into their library's
 * trash. Refused with `read_only`, `nothing` or `move_failed`, and with
 * `list_changed` when they are others by now than in the preview. */
export function deleteSongs(
  target: DeleteTarget & { state: string },
  turn: Turn,
): Promise<{ songs: number; files: number }> {
  return postPatiently('/own-library/songs/delete', target, turn)
}

/** A deleted song, its file in the trash until goesAt (Unix seconds). */
export interface DeletedSong extends MissingHeld {
  id: string
  path: string
  title: string
  artist: string
  album: string
  libraryId: number
  library: string
  size: number
  deletedAt: number
  goesAt: number
  /** Plays of it still to be sent on: once its file is gone, the song
   * waits for them. */
  waiting: boolean
  /** Its file went for good already; it cannot be put back. */
  fileGone: boolean
  /** One of several copies: its favourites and plays stay with the one kept. */
  duplicate: boolean
}

export interface DeletedList {
  total: number
  songs: DeletedSong[]
}

/** The deleted songs, the latest first. */
export function listDeleted(offset = 0): Promise<DeletedList> {
  return fetchConnect<DeletedList>(`/own-library/deleted${offset ? `?offset=${offset}` : ''}`)
}

/** Puts a deleted song's file back; the next scan finds it. Refused with
 * `occupied`, `trash_gone`, `read_only` or `not_found`. */
export function restoreDeleted(id: string, turn: Turn): Promise<{ restored: boolean }> {
  const path = `/own-library/deleted/${encodeURIComponent(id)}/restore`
  return postPatiently(path, undefined, turn)
}

/** Deletes every file in the trash now, duplicates included. outOfReach
 * are files kept, their library's folder being empty (its share not
 * mounted). */
export function emptyTrash(turn: Turn): Promise<{
  files: number
  songs: number
  waiting: number
  outOfReach: number
}> {
  return postPatiently('/own-library/deleted/empty', undefined, turn)
}

/** How many of a kind came from the other server, and how many were found. */
export interface MoveInCount {
  sent: number
  matched: number
}

export interface MoveInPlaylist {
  /** Its id on the other server. */
  ref: string
  name: string
  songs: number
  smart: boolean
  /** Smart, but with rules that cannot run here: it comes as its songs. */
  asSongs: boolean
}

/** What of it to bring along. */
export interface MoveInChoice {
  favourites: boolean
  ratings: boolean
  /** The counts, and the dated history behind the stats. */
  plays: boolean
  /** The playlists, by their id on the other server. */
  playlists: string[]
  bookmarks: boolean
  queue: boolean
  radioStations: boolean
  /** With lyrics timing and Milkdrop presets. */
  settings: boolean
  castRules: boolean
}

/** What moving in from a linked server would bring (a check), or brought
 * (doneAt set). Only what is new: what an earlier move brought, or the
 * library has, is not counted. */
export interface MoveInReport {
  songs: MoveInCount
  albums: MoveInCount
  artists: MoveInCount
  /** Something came from this server before. */
  again: boolean
  /** It did before the library kept what came: plays there count from now
   * on, those until now stay out. */
  playsFromNow: boolean
  favourites: number
  ratings: number
  plays: number
  /** How many songs the plays are of. */
  playedSongs: number
  playlists: MoveInPlaylist[]
  bookmarks: number
  /** Songs in the play queue. */
  queue: number
  /** The library has a queue of its own, which stays. */
  queueKept: boolean
  radioStations: number
  missing: { kind: 'song' | 'album' | 'artist'; title: string; artist?: string; album?: string }[]
  missingMore: number
  /** What Beacon itself keeps for the account on that server and copies to
   * the library's; null when that failed (the rest has moved by then). */
  beacon: {
    /** Whether Beacon has a history for the account there at all. */
    history: boolean
    /** Whether the server said whose login it is: without, nothing of
     * Beacon's own was looked for. */
    confirmed: boolean
    /** Dated plays, for the stats. */
    plays: number
    /** Lyrics timing corrections. */
    lyrics: number
    settings: number
    /** Milkdrop presets. */
    presets: number
    castRules: boolean
  } | null
  /** Unix milliseconds; 0 for a check. */
  doneAt: number
}

/** The kinds a report has anything of, the only ones to choose from. The
 * others stay chosen: the library then notes what both have already, so a
 * favourite on both, removed here later, does not come back. */
export function offeredKinds(r: MoveInReport): (keyof MoveInChoice)[] {
  const b = r.beacon
  const found: Record<keyof MoveInChoice, number | boolean> = {
    favourites: r.favourites,
    ratings: r.ratings,
    plays: r.plays || (b?.plays ?? 0),
    playlists: r.playlists.length,
    bookmarks: r.bookmarks,
    queue: r.queue,
    radioStations: r.radioStations,
    settings: b ? b.settings + b.lyrics + b.presets : 0,
    castRules: b?.castRules ?? false,
  }
  return (Object.keys(found) as (keyof MoveInChoice)[]).filter((kind) => found[kind])
}

/** A check or a move running in connect, which takes minutes on a large
 * server: started, then asked after until it is no longer running. */
export interface MoveInJob {
  state: 'idle' | 'reading' | 'matching' | 'moving' | 'checked' | 'done' | 'failed'
  server: string
  report: MoveInReport | null
  /** The refusal's key when failed. Not `error`: fetchConnect takes any
   * answer holding one as a refusal. */
  failure: string
}

/** Starts reading the account's marks on a linked server and asking the
 * library what moving them in would do. A Navidrome's password brings its
 * smart playlists' rules along. */
export function startMoveInCheck(server: string, password = ''): Promise<MoveInJob> {
  return fetchConnect<MoveInJob>('/own-library/move-in/check', {
    method: 'POST',
    body: { server, password },
  })
}

/** Starts adding what is chosen of what the session's last check of this
 * server read; refused (move_in_check_again) once that is a quarter of an
 * hour old, or for another server. */
export function startMoveIn(server: string, take: MoveInChoice): Promise<MoveInJob> {
  return fetchConnect<MoveInJob>('/own-library/move-in', {
    method: 'POST',
    body: { server, take },
  })
}

/** Plays the library took over, by linked server and that server's own song
 * ids. A server moved from before the library kept this is not in it. */
export type MovedInPlays = Record<string, Record<string, number>>

export async function movedInPlays(): Promise<MovedInPlays> {
  const { servers } = await fetchConnect<{ servers: MovedInPlays }>(
    '/own-library/account/move-in/plays',
  )
  return servers
}

export function moveInState(): Promise<MoveInJob> {
  return fetchConnect<MoveInJob>('/own-library/move-in/state')
}
