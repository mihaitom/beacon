import type { PlayHistoryImportStatus } from '@/services/connect/playHistory'

/** Where an imported history came from. Last.fm only for one imported
 * before Beacon dropped it. */
export type ImportSource = 'lastfm' | 'listenbrainz'

export interface ImportOption {
  source: 'listenbrainz'
  username: string
}

/** The profile this account could fill its listening year from. */
export function importOptions(listenbrainzName: string): ImportOption[] {
  return listenbrainzName ? [{ source: 'listenbrainz', username: listenbrainzName }] : []
}

export type ImportAction = 'nothing' | 'start' | 'retry' | 'again'

/** A profile starts by itself. A failed import waits for a button, or a
 * private profile would be asked again on every visit. */
export function importAction(
  status: PlayHistoryImportStatus['status'],
  options: ImportOption[],
): ImportAction {
  if (options.length === 0) return 'nothing'
  if (status === 'failed') return 'retry'
  if (status === 'done') return 'again'
  return status === 'none' ? 'start' : 'nothing'
}

export const IMPORT_SOURCE_NAMES: Record<ImportSource, string> = {
  lastfm: 'Last.fm',
  listenbrainz: 'ListenBrainz',
}

/** What to tell the listener about a failed import, as a translation key
 * and its parameters; null while nothing has failed. */
export function importFailure(
  status: PlayHistoryImportStatus | null,
): { key: string; params: { source: string } } | null {
  if (status?.status !== 'failed') return null
  const params = { source: status.source ? IMPORT_SOURCE_NAMES[status.source] : '' }
  if (status.error === 'not_an_export') return { key: 'stats.exportWrong', params }
  if (status.error === 'not_found') return { key: 'stats.importNotFound', params }
  return { key: 'stats.importFailed', params }
}
