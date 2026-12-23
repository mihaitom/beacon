import { ConnectApiError, fetchConnect } from './http'
import { ownLibraryErrorKey } from './ownLibrary'
import type { TagChangeStarted } from './tagging'

/** Where Beacon's own library puts its files: a pattern per library, and
 * renaming what does not follow it (docs/plans/tagging.md, B). */

/** What a pattern may name (library/internal/naming), as the settings list
 * it. */
export const PATTERN_NAMES = [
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
  { key: 'year', pattern: '{albumartist|artist}/{album}[ ({year})]/[[{disc}-]{track} ]{title}' },
  { key: 'plain', pattern: '{albumartist|artist}/{album}/[[{disc}-]{track} - ]{title}' },
  {
    key: 'discs',
    pattern: '{albumartist|artist}/[{year} - ]{album}/[Disc {disc}/][{track} - ]{title}',
  },
] as const

/** All of a library, or albums. */
export interface RenameTarget {
  library?: number
  albums?: string[]
}

export type StaysReason = 'missing' | 'taken' | 'gone' | 'link' | 'disk' | 'album'

export interface RenamePlan {
  /** Names this plan: another one by the time it is confirmed is refused. */
  token: string
  /** Songs that are where they belong already. */
  right: number
  /** Songs that move. */
  songs: number
  /** The first of them, files beside the songs included. */
  moves: { from: string; to: string; song: boolean }[]
  moveCount: number
  /** The first of those that stay though they belong elsewhere. */
  stays: { path: string; reason: StaysReason; detail: string }[]
  stayCount: number
}

/** What a pattern makes of a few of the library's songs. Rejects with
 * `pattern` for one that cannot be used (patternProblem). */
export async function pathExamples(library: number, pattern: string): Promise<string[]> {
  const { examples } = await fetchConnect<{ examples: string[] }>(
    '/own-library/tagging/paths/example',
    { method: 'POST', body: { library, pattern } },
  )
  return examples
}

export function previewRename(target: RenameTarget): Promise<RenamePlan> {
  return fetchConnect('/own-library/tagging/paths/preview', { method: 'POST', body: target })
}

export function startRename(
  target: RenameTarget & { name: string; token: string },
): Promise<TagChangeStarted> {
  return fetchConnect('/own-library/tagging/paths/rename', { method: 'POST', body: target })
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
