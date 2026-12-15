import { fetchConnect } from './http'

/** Music from a linked server taken into Beacon's own library as files
 * (docs/plans/own-library.md, "Taking music in from other servers"):
 * connect reads what was asked for there (connect/routes/take_in.py), the
 * library queues it and fetches each file back (library/internal/takein). */

/** What to take in, by the ids the app has (linked ones prefixed). */
export interface TakeInTarget {
  server: string
  artists?: string[]
  albums?: string[]
  songs?: string[]
}

/** What taking it in would do. */
export interface TakeInCheck {
  songs: number
  /** Already in the library: not fetched again. */
  there: number
  /** Waiting in the queue already: not asked for twice. */
  queued: number
  /** What the others announce, and the space left there. */
  bytes: number
  free: number
  fits: boolean
  writable: boolean
}

/** Where a song is in the queue. */
export type TakeInState = 'waiting' | 'writing' | 'done' | 'there' | 'failed' | 'stopped'

/** Why a song was not taken in (library/internal/takein, Why*). */
export type TakeInWhy =
  | 'read_only'
  | 'no_space'
  | 'unknown_format'
  | 'refused'
  | 'not_found'
  | 'server'
  | 'incomplete'
  | 'unreadable'
  | 'length'
  | 'too_large'
  | 'stalled'
  | 'write'

export interface TakeInItem {
  id: string
  server: string
  serverName: string
  library: string
  song: { ref: string; title: string; artist: string; album: string }
  state: TakeInState
  detail?: TakeInWhy
  /** Where it went in its library, or the song found there already. */
  path?: string
  doneAt?: number
}

export interface TakeInStatus {
  /** False where the library runs without connect beside it. */
  available: boolean
  counts: Partial<Record<TakeInState, number>>
  /** Songs were put in place, and the scan that reads them is still to come. */
  unscanned?: boolean
  current: TakeInItem | null
  failed: TakeInItem[]
  recent: TakeInItem[]
}

/** Which of the account's linked servers hand out their files, by key. */
export function getTakeInSources(): Promise<Record<string, boolean>> {
  return fetchConnect<{ servers: Record<string, boolean> }>('/own-library/take-in/sources').then(
    (a) => a.servers,
  )
}

export function checkTakeIn(target: TakeInTarget, library: number): Promise<TakeInCheck> {
  return fetchConnect<TakeInCheck>('/own-library/take-in/check', {
    method: 'POST',
    body: { ...target, library },
  })
}

export function startTakeIn(target: TakeInTarget, library: number): Promise<TakeInCheck> {
  return fetchConnect<TakeInCheck>('/own-library/take-in', {
    method: 'POST',
    body: { ...target, library },
  })
}

export function getTakeInStatus(): Promise<TakeInStatus> {
  return fetchConnect<TakeInStatus>('/own-library/take-in')
}

export function stopTakeIn(): Promise<TakeInStatus> {
  return fetchConnect<TakeInStatus>('/own-library/take-in/stop', { method: 'POST' })
}

/** Forgets what is through: done, found, failed, stopped. */
export function clearTakeIn(): Promise<TakeInStatus> {
  return fetchConnect<TakeInStatus>('/own-library/take-in/finished', { method: 'DELETE' })
}

/** Whether songs are still coming, or their scan: worth asking again soon. */
export function takeInRunning(status: TakeInStatus | null): boolean {
  return (
    !!status &&
    ((status.counts.waiting ?? 0) > 0 || (status.counts.writing ?? 0) > 0 || !!status.unscanned)
  )
}
