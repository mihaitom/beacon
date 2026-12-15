import { fetchConnect } from './http'

/** Music from a linked server downloaded into Beacon's own library as
 * files (docs/plans/own-library.md, "Downloading from other servers"):
 * connect reads what was asked for there (connect/routes/take_in.py), the
 * library fetches each file back (library/internal/takein). */

/** What to download, by the ids the app has (linked ones prefixed). */
export interface TakeInTarget {
  server: string
  artists?: string[]
  albums?: string[]
  songs?: string[]
}

/** What the library made of a download asked for. */
export interface TakeInAsked {
  /** Its id, '' when there is nothing to fetch. */
  download: string
  songs: number
  /** In the library already, or on their way in an earlier download. */
  there: number
  coming: number
  fetched: number
  bytes: number
}

/** Why a song was not downloaded (library/internal/takein, Why*). */
export type TakeInWhy =
  | 'read_only'
  | 'unreachable'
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

export interface TakeInDownload {
  id: string
  state: 'waiting' | 'running' | 'finished'
  serverName: string
  /** Songs fetched; done put in place, there found in the library after all. */
  songs: number
  done: number
  there: number
  failed: { title: string; artist: string; why: TakeInWhy | string }[]
}

/** Which of the account's linked servers hand out their files, by key. */
export function getTakeInSources(): Promise<Record<string, boolean>> {
  return fetchConnect<{ servers: Record<string, boolean> }>('/own-library/take-in/sources').then(
    (a) => a.servers,
  )
}

export function startTakeIn(target: TakeInTarget, library: number): Promise<TakeInAsked> {
  return fetchConnect<TakeInAsked>('/own-library/take-in', {
    method: 'POST',
    body: { ...target, library },
  })
}

export function getTakeInDownload(id: string): Promise<TakeInDownload> {
  return fetchConnect<TakeInDownload>(`/own-library/take-in/${encodeURIComponent(id)}`)
}
