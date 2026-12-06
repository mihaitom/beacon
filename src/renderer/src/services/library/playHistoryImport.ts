import type { PlayHistoryImportStatus } from '@/services/connect/playHistory'

export type ImportSource = 'lastfm' | 'listenbrainz'

export interface ImportOption {
  source: ImportSource
  username: string
}

/** The profiles this account could fill its listening year from. Last.fm
 * also needs the installation's application key. */
export function importOptions(accounts: {
  lastfmName: string
  lastfmConfigured: boolean
  listenbrainzName: string
}): ImportOption[] {
  const options: ImportOption[] = []
  if (accounts.lastfmName && accounts.lastfmConfigured) {
    options.push({ source: 'lastfm', username: accounts.lastfmName })
  }
  if (accounts.listenbrainzName) {
    options.push({ source: 'listenbrainz', username: accounts.listenbrainzName })
  }
  return options
}

export type ImportAction = 'nothing' | 'start' | 'choose' | 'retry' | 'again'

/** One profile starts by itself. With two, which history is the right one is
 * the listener's call, and they are never mixed: the same plays would count
 * twice. A failed import waits for a button, or a private profile would be
 * asked again on every visit. */
export function importAction(
  status: PlayHistoryImportStatus['status'],
  options: ImportOption[],
): ImportAction {
  if (options.length === 0) return 'nothing'
  if (status === 'failed') return 'retry'
  if (status === 'done') return 'again'
  if (status !== 'none') return 'nothing'
  return options.length === 1 ? 'start' : 'choose'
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
  if (status.error === 'pro_required') return { key: 'lastfm.proRequired', params }
  if (status.error === 'not_found') return { key: 'stats.importNotFound', params }
  return { key: 'stats.importFailed', params }
}
