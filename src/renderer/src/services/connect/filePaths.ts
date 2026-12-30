import { ConnectApiError, fetchConnect } from './http'
import { ownLibraryErrorKey } from './ownLibrary'
import { postPatiently, type Turn } from './patiently'
import type { TagChangeStarted } from './tagging'

/** Where Beacon's own library puts its files: a pattern per library, and
 * renaming what does not follow it (docs/plans/tagging.md, B). */

/** What a pattern may name (library/internal/naming), as the settings list
 * it. */
export const PATTERN_NAMES = [
  'mainartist',
  'albumartist',
  'artist',
  'album',
  'year',
  'disc',
  'track',
  'title',
  'originalyear',
  'version',
  'genre',
  'type',
  'format',
] as const

/** Patterns to choose from, named below `settings.paths.template`. The
 * first is the library's default. */
export const PATTERN_TEMPLATES = [
  { key: 'year', pattern: '{mainartist|artist}/{album}[ ({year})]/[[{disc}-]{track} ]{title}' },
  { key: 'plain', pattern: '{mainartist|artist}/{album}/[[{disc}-]{track} - ]{title}' },
  {
    key: 'discs',
    pattern: '{mainartist|artist}/[{year} - ]{album}/[Disc {disc}/][{track} - ]{title}',
  },
] as const

/** All of a library, or albums. */
export interface RenameTarget {
  library?: number
  albums?: string[]
}

export type StaysReason = 'missing' | 'taken' | 'gone' | 'link' | 'disk' | 'album'

export interface PathMove {
  from: string
  to: string
  song: boolean
}

export interface PathStays {
  path: string
  reason: StaysReason
  detail: string
}

export interface RenamePlan {
  /** Names this plan: another one by the time it is confirmed is refused. */
  token: string
  /** Names its full lists (plannedMoves, plannedStays). */
  list: string
  /** Songs that are where they belong already. */
  right: number
  /** Songs that move, */
  songs: number
  /** of those, the ones that stay in their folder under a new name, */
  renamed: number
  /** and how many folders the others go to. */
  folders: number
  /** Every one of a short plan, a few songs' as examples of a long one. */
  moves: PathMove[]
  /** How many more there are than `moves` shows, by the folder they are in
   * and the one they go to; only folders of `moves`. */
  moreFrom: Record<string, number>
  moreTo: Record<string, number>
  /** Folders `moves` go to that are there already. */
  existing: string[]
  /** Of all files, those beside the songs included. */
  moveCount: number
  /** Those that stay though they belong elsewhere: all, or none when there
   * are many. */
  stays: PathStays[]
  stayCount: number
  /** Why they stay, the most frequent reason first. */
  reasons: { reason: StaysReason; count: number }[]
  /** Some stay as another edition of their album has the folder. */
  editions?: boolean
  /** Songs that get a number behind their name, as another file has it.
   * Absent from an older library. */
  numbered?: number
}

/** A page of the moves of a plan shown before. Rejects with `changed` when
 * the library does not keep it any more. */
export async function plannedMoves(
  list: string,
  offset: number,
  limit: number,
): Promise<PathMove[]> {
  const { moves } = await fetchConnect<{ moves: PathMove[] }>(
    `/own-library/tagging/paths/plans/${list}?offset=${offset}&limit=${limit}`,
  )
  return moves
}

/** The same of the files that stay for a reason. */
export async function plannedStays(
  list: string,
  reason: StaysReason,
  offset: number,
  limit: number,
): Promise<PathStays[]> {
  const { stays } = await fetchConnect<{ stays: PathStays[] }>(
    `/own-library/tagging/paths/plans/${list}?reason=${reason}&offset=${offset}&limit=${limit}`,
  )
  return stays
}

/** What a pattern makes of a few songs chosen to tell its values apart, and
 * what each value is for them. Asking rejects with `pattern` for one that
 * cannot be used (patternProblem). */
export interface PathExamples {
  examples: string[]
  values: Partial<Record<(typeof PATTERN_NAMES)[number], string>>
}

export function pathExamples(pattern: string): Promise<PathExamples> {
  return fetchConnect('/own-library/tagging/paths/example', { method: 'POST', body: { pattern } })
}

/** Both can be stopped with `signal` (postPatiently). */
export function previewRename(target: RenameTarget, signal?: AbortSignal): Promise<RenamePlan> {
  return postPatiently('/own-library/tagging/paths/preview', target, { signal })
}

export function startRename(
  target: RenameTarget & { name: string; token: string },
  turn?: Turn,
): Promise<TagChangeStarted> {
  return postPatiently('/own-library/tagging/paths/rename', target, turn)
}

const PROBLEMS = ['empty', 'too_long', 'unknown', 'brackets', 'optional', 'no_title']

/** What is wrong with a pattern, as a key below `settings.paths.problem`
 * and what it is about; null when the error is something else. */
export function patternProblem(error: unknown): { key: string; about: string } | null {
  if (ownLibraryErrorKey(error) !== 'pattern' || !(error instanceof ConnectApiError)) return null
  const reason = (error.body as { reason?: unknown } | null)?.reason
  const [key = '', ...about] = typeof reason === 'string' ? reason.split(' ') : []
  return PROBLEMS.includes(key) ? { key, about: about.join(' ') } : null
}
