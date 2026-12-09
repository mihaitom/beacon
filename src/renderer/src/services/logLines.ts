/** connect's log file (connect/main.py's _LOG_FORMAT with the file's dated
 * timestamp) read back as entries for the log view: one per logged message,
 * with the lines that follow it and do not start a message of their own - a
 * traceback - kept on it. */

export type LogLevel = 'TRACE' | 'DEBUG' | 'INFO' | 'WARNING' | 'ERROR' | 'CRITICAL'

export interface LogEntry {
  /** `YYYY-MM-DD`, empty for text that came before any dated line. */
  date: string
  time: string
  level: LogLevel | ''
  /** The logger's short name: `connect`, `delivery`, `sonos`... */
  source: string
  message: string
  /** Continuation lines, a traceback above all. */
  more: string[]
}

const LINE =
  /^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}) (TRACE|DEBUG|INFO|WARNING|ERROR|CRITICAL)\s+(\S+)(?:\s+(.*))?$/

export function parseLog(lines: readonly string[]): LogEntry[] {
  const entries: LogEntry[] = []
  for (const line of lines) {
    const match = LINE.exec(line)
    const last = entries.at(-1)
    if (match) {
      const [, date = '', time = '', level, source = '', message = ''] = match
      entries.push({ date, time, level: level as LogLevel, source, message, more: [] })
    } else if (last) {
      last.more.push(line)
    } else {
      entries.push({ date: '', time: '', level: '', source: '', message: line, more: [] })
    }
  }
  return entries
}

/** Worth a look first: what connect itself flagged as going wrong. */
export function isProblem(entry: LogEntry): boolean {
  return entry.level === 'WARNING' || entry.level === 'ERROR' || entry.level === 'CRITICAL'
}

export function matches(entry: LogEntry, query: string): boolean {
  const wanted = query.trim().toLowerCase()
  if (!wanted) return true
  return [entry.source, entry.message, ...entry.more].some((part) =>
    part.toLowerCase().includes(wanted),
  )
}
