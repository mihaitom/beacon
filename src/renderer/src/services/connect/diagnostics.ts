import { appLogFile, appLogSources, readAppLog, readAppLogSince } from '@/services/appLog'
import type { LogNames } from '@/services/logAnonymizer'
import { fetchConnect } from './http'

/** What connect adds to the setup summary (connect/core/diagnostics.py):
 * versions, speaker models and how it runs. Never an address or a name. */
export interface ConnectDiagnostics {
  servers: {
    main_version: string
    /** By linked server key; "" where the server did not say. */
    linked_versions: Record<string, string>
  }
  /** Speaker models per type from the last search, "" where unknown. */
  speakers: Record<'sonos' | 'airplay' | 'chromecast' | 'dlna', string[]>
  install: {
    docker: boolean
    os: string
    python: string
    ffmpeg: string
    log_level: string
    trusted_proxies_custom: boolean
    audiomuse: boolean
    lastfm: boolean
    fanart_key: boolean
  }
}

export async function getDiagnostics(): Promise<ConnectDiagnostics> {
  return fetchConnect<ConnectDiagnostics>('/diagnostics')
}

/** Which log: connect's own, or in the desktop app the window's log of
 * this start or of the one before (services/appLog.ts). */
export type LogSource = 'connect' | 'app' | 'app-previous'

export type LogLevel = 'TRACE' | 'DEBUG' | 'INFO' | 'WARNING' | 'ERROR' | 'CRITICAL' | ''

export interface LogEntry {
  /** Unique within one source. */
  key: string
  /** `YYYY-MM-DDTHH:MM:SS` in the log's own clock; empty before the first
   * dated line. */
  t: string
  level: LogLevel
  /** The logger's short name: `delivery`, `sonos`, `mix`... */
  source: string
  message: string
  /** Continuation lines, a traceback above all. */
  more: string[]
  /** connect started here. */
  restart: boolean
  /** In the file a live view follows, at byte `pos`. */
  live: boolean
  pos: number
}

export interface LogFilters {
  /** Inclusive, `YYYY-MM-DDTHH:MM:SS`; empty for open. */
  start: string
  end: string
  problems: boolean
  categories: string[]
  query: string
}

export interface LogView {
  entries: LogEntry[]
  /** How many passed the filters; `entries` holds the newest of them. */
  matched: number
  truncated: boolean
  /** Per logger, how many entries picking it would add. */
  categories: Record<string, number>
  /** How many warnings and errors the other filters let through. */
  problems: number
  /** The first and last time in the whole source. */
  first: string
  last: string
  /** `first` to `last` in equal slices: per slice normal entries,
   * warnings, errors - through every filter but the time span and the
   * level, since this is where a span is picked. Empty without dates. */
  histogram: [number, number, number][]
  /** When connect started, as `t`. */
  restarts: string[]
  /** Bytes in the whole source, for the download. */
  size: number
  /** Where to follow on from; null for a log that no longer grows. */
  cursor: string | null
}

export type LogUpdate =
  | { reset: true }
  | {
      reset?: undefined
      /** The view's own live entries from this position on are replaced. */
      from_pos: number
      entries: LogEntry[]
      /** Added to the counts: only what is new past the cursor. */
      categories: Record<string, number>
      problems: number
      cursor: string
      size: number
    }

function logQuery(filters: LogFilters, since?: string): string {
  const params = new URLSearchParams()
  if (filters.start) params.set('start', filters.start)
  if (filters.end) params.set('end', filters.end)
  if (filters.problems) params.set('problems', 'true')
  for (const category of filters.categories) params.append('category', category)
  if (filters.query.trim()) params.set('q', filters.query.trim())
  if (since) params.set('since', since)
  return params.toString()
}

/** connect's log only for an administrator of the media server, or on the
 * machine Beacon runs on (the desktop app): it names addresses, speakers
 * and accounts. connect checks this itself. The app's own log is this
 * machine's file and read here. */
export async function getLog(source: LogSource, filters: LogFilters): Promise<LogView> {
  if (source !== 'connect') return readAppLog(source, filters)
  return fetchConnect<LogView>(`/diagnostics/log?${logQuery(filters)}`)
}

export async function getLogSince(
  source: LogSource,
  filters: LogFilters,
  cursor: string,
): Promise<LogUpdate> {
  if (source !== 'connect') return readAppLogSince(filters, cursor)
  return fetchConnect<LogUpdate>(`/diagnostics/log?${logQuery(filters, cursor)}`)
}

/** What the filters let through, for the download; unfiltered, the whole
 * log. */
export async function getLogFile(source: LogSource, filters: LogFilters): Promise<Blob> {
  if (source !== 'connect') return appLogFile(source, filters)
  return fetchConnect<Blob>(`/diagnostics/log/download?${logQuery(filters)}`, { blob: true })
}

/** The speakers, accounts and hosts connect knows, for the log view to
 * replace before the log is shared (services/logAnonymizer.ts). */
export async function getLogNames(): Promise<LogNames> {
  return fetchConnect<LogNames>('/diagnostics/log/names')
}

/** The logs to choose from: connect's, and in the desktop app its own. */
export async function getLogSources(): Promise<LogSource[]> {
  return ['connect', ...(await appLogSources())]
}
