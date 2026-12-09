/**
 * The desktop app's own log - `main.log` of this start, `main.log.old` of
 * the one before (src/main/index.ts) - read into the same entries connect
 * gives for its log (connect/core/log_reader.py), so the log view treats
 * both alike. connect filters its log itself, since it can be 20 MB on a
 * server far away; this one is one start's worth on this machine, so it is
 * read whole and filtered here.
 *
 * A line: an ISO time in UTC, the console method, then the text - which
 * for the bundled connect's output is a whole connect line behind a
 * "[connect]" tag.
 */
import type {
  LogEntry,
  LogFilters,
  LogLevel,
  LogUpdate,
  LogView,
} from '@/services/connect/diagnostics'

export type AppLogSource = 'app' | 'app-previous'

/** connect's first line on every start (connect/core/log_reader.py). */
const START_MARKER = '[start] connect is starting'
/** The newest this many matching entries are shown, as with connect's. */
const LIMIT = 3000
/** Bars in the timeline, as many as connect's (core/log_reader.py). */
const HISTOGRAM_BUCKETS = 72

const LEVELS = 'TRACE|DEBUG|INFO|WARNING|ERROR|CRITICAL'
const PROBLEMS = new Set<LogLevel>(['WARNING', 'ERROR', 'CRITICAL'])
const LINE = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z) \[(log|warn|error)\] (.*)$/
const CONNECT = new RegExp(
  `^\\[connect\\] \\d{2}:\\d{2}:\\d{2} (${LEVELS})\\s+(\\S+)(?:\\s+(.*))?$`,
)
const TAG = /^\[([\w-]+)\]\s*(.*)$/
// Colour codes, when connect's output reached the app with them. Built from
// the escape's code: a literal one trips the control-character lint.
const ANSI = new RegExp(`${String.fromCharCode(0x1b)}\\[[0-9;]*m`, 'g')
const METHOD_LEVEL: Record<string, LogLevel> = { log: 'INFO', warn: 'WARNING', error: 'ERROR' }

const pad = (n: number) => String(n).padStart(2, '0')

/** The UTC stamp as this machine's wall clock, the way connect's own log
 * writes its times. */
function localTime(iso: string): string {
  const d = new Date(iso)
  return (
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}` +
    `T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
  )
}

/** Reads lines into entries, and keeps reading where the last batch ended. */
export class AppLogParser {
  readonly entries: LogEntry[] = []
  // A traceback from connect comes as more "[connect] ..." lines of the
  // same write, which share their timestamp to the millisecond.
  private lastStamp = ''
  private lastFromConnect = false

  feed(line: string, pos: number): void {
    const text = line.replace(ANSI, '')
    const match = LINE.exec(text)
    const last = this.entries.at(-1)
    if (!match) {
      if (last) last.more.push(text)
      else this.entries.push(entry(pos, '', '', '', text))
      return
    }
    const [, stamp = '', method = 'log', rest = ''] = match
    const sameWrite = stamp === this.lastStamp
    this.lastStamp = stamp
    const inner = CONNECT.exec(rest)
    if (inner) {
      this.lastFromConnect = true
      const [, level = '', source = '', message = ''] = inner
      this.entries.push(entry(pos, localTime(stamp), level as LogLevel, source, message))
      return
    }
    if (sameWrite && this.lastFromConnect && last && rest.startsWith('[connect] ')) {
      last.more.push(rest.slice('[connect] '.length))
      return
    }
    this.lastFromConnect = false
    const tag = TAG.exec(rest)
    const [source, message] = tag ? [tag[1] ?? '', tag[2] ?? ''] : ['app', rest]
    this.entries.push(entry(pos, localTime(stamp), METHOD_LEVEL[method] ?? 'INFO', source, message))
  }
}

function entry(pos: number, t: string, level: LogLevel, source: string, message: string): LogEntry {
  return {
    key: `0:${pos}`,
    t,
    level,
    source,
    message,
    more: [],
    restart: message === START_MARKER,
    live: true,
    pos,
  }
}

/** Feeds the whole lines of `bytes` (read from byte `start` of the file);
 * returns where the last whole line ended, so a line still being written
 * is read next time. */
export function feedBytes(parser: AppLogParser, bytes: Uint8Array, start: number): number {
  const end = bytes.lastIndexOf(0x0a) + 1
  const decoder = new TextDecoder()
  let pos = start
  let from = 0
  // Read from the middle of a file (a very long log): the first piece is
  // part of a line.
  if (start > 0 && parser.entries.length === 0) {
    from = bytes.indexOf(0x0a) + 1
    pos += from
  }
  while (from < end) {
    const next = bytes.indexOf(0x0a, from)
    const line = decoder.decode(bytes.subarray(from, next)).replace(/\r$/, '')
    parser.feed(line, pos)
    pos += next + 1 - from
    from = next + 1
  }
  return start + end
}

function inRange(e: LogEntry, f: LogFilters): boolean {
  if (!e.t) return !(f.start || f.end)
  return (!f.start || e.t >= f.start) && (!f.end || e.t <= f.end)
}

function found(e: LogEntry, f: LogFilters): boolean {
  const wanted = f.query.trim().toLowerCase()
  return !wanted || [e.source, e.message, ...e.more].some((p) => p.toLowerCase().includes(wanted))
}

const levelOk = (e: LogEntry, f: LogFilters) => !f.problems || PROBLEMS.has(e.level)
const categoryOk = (e: LogEntry, f: LogFilters) =>
  !f.categories.length || f.categories.includes(e.source)

/** The same answer connect gives: the newest matching entries, and beside
 * each filter what it would show with the others applied. `since` counts
 * only entries from that byte on, for a view adding to what it has. */
export function filterEntries(
  entries: readonly LogEntry[],
  f: LogFilters,
  since = 0,
): { matched: LogEntry[]; categories: Record<string, number>; problems: number } {
  const matched: LogEntry[] = []
  const categories: Record<string, number> = {}
  let problems = 0
  for (const e of entries) {
    if (!inRange(e, f) || !found(e, f)) continue
    const fresh = e.pos >= since
    if (fresh && levelOk(e, f) && e.source) categories[e.source] = (categories[e.source] ?? 0) + 1
    if (!categoryOk(e, f)) continue
    if (fresh && PROBLEMS.has(e.level)) problems++
    if (levelOk(e, f)) matched.push(e)
  }
  return { matched, categories, problems }
}

/** The same timeline connect draws for its log: the whole span in equal
 * slices, counted through the area and search filters only. */
export function histogram(
  entries: readonly LogEntry[],
  f: LogFilters,
  buckets = HISTOGRAM_BUCKETS,
): [number, number, number][] {
  const dated = entries.filter((e) => e.t)
  if (!dated.length) return []
  const first = new Date(dated[0]!.t).getTime()
  const span = Math.max(1000, new Date(dated.at(-1)!.t).getTime() - first)
  const bars = Array.from({ length: buckets }, () => [0, 0, 0] as [number, number, number])
  for (const e of dated) {
    if (!categoryOk(e, f) || !found(e, f)) continue
    const at = (new Date(e.t).getTime() - first) / span
    const bar = bars[Math.min(buckets - 1, Math.max(0, Math.floor(at * buckets)))]!
    bar[e.level === 'ERROR' || e.level === 'CRITICAL' ? 2 : e.level === 'WARNING' ? 1 : 0]++
  }
  return bars
}

const FILES: Record<AppLogSource, 'current' | 'previous'> = {
  app: 'current',
  'app-previous': 'previous',
}

/** This start's log, kept between reads so following it only reads on. */
let followed: { parser: AppLogParser; end: number } | null = null

export async function readAppLog(source: AppLogSource, f: LogFilters): Promise<LogView> {
  const api = window.api!.appLog
  const { start, size, bytes } = await api.read(FILES[source], 0)
  const parser = new AppLogParser()
  const end = feedBytes(parser, bytes, start)
  if (source === 'app') followed = { parser, end }
  const { matched, categories, problems } = filterEntries(parser.entries, f)
  const dated = parser.entries.filter((e) => e.t)
  return {
    entries: matched.slice(-LIMIT),
    matched: matched.length,
    truncated: matched.length > LIMIT,
    categories: Object.fromEntries(
      Object.entries(categories).sort(([a], [b]) => a.localeCompare(b)),
    ),
    problems,
    first: dated[0]?.t ?? '',
    last: dated.at(-1)?.t ?? '',
    histogram: histogram(parser.entries, f),
    restarts: parser.entries.filter((e) => e.restart).map((e) => e.t),
    size,
    // The previous start's log is done growing.
    cursor: source === 'app' ? String(end) : null,
  }
}

/** What this start's log gained since `cursor`, shaped like connect's
 * answer: the view replaces its entries from `from_pos` on, which is how
 * the last entry gets a traceback written onto it afterwards. */
export async function readAppLogSince(f: LogFilters, cursor: string): Promise<LogUpdate> {
  if (!followed || String(followed.end) !== cursor) return { reset: true }
  const { start, size, bytes } = await window.api!.appLog.read('current', followed.end)
  if (size < followed.end || start !== followed.end) return { reset: true }
  const before = followed.parser.entries.length
  const lastPos = followed.parser.entries.at(-1)?.pos ?? 0
  followed.end = feedBytes(followed.parser, bytes, start)
  const touched = followed.parser.entries.slice(Math.max(0, before - 1))
  const { matched, categories, problems } = filterEntries(touched, f, start)
  return {
    from_pos: before ? lastPos : 0,
    entries: matched,
    categories,
    problems,
    cursor: String(followed.end),
    size,
  }
}

const passes = (e: LogEntry, f: LogFilters) =>
  inRange(e, f) && found(e, f) && categoryOk(e, f) && levelOk(e, f)

const unfiltered = (f: LogFilters) =>
  !f.start && !f.end && !f.problems && !f.categories.length && !f.query.trim()

/** For the download: the entries that pass the filters, all of them, as
 * they stand in the file - each from its first byte to where the next one
 * starts. Unfiltered, the file as it is. */
export async function appLogFile(source: AppLogSource, f: LogFilters): Promise<Blob> {
  const { start, bytes } = await window.api!.appLog.read(FILES[source], 0)
  if (unfiltered(f)) return new Blob([new Uint8Array(bytes)], { type: 'text/plain' })
  const parser = new AppLogParser()
  const end = feedBytes(parser, bytes, start)
  const parts = parser.entries.flatMap((e, i) => {
    const stop = parser.entries[i + 1]?.pos ?? end
    return passes(e, f) ? [bytes.slice(e.pos - start, stop - start)] : []
  })
  return new Blob(parts, { type: 'text/plain' })
}

/** Which of the app's logs there are; none outside the desktop app. */
export async function appLogSources(): Promise<AppLogSource[]> {
  if (!window.api?.appLog) return []
  const sizes = await window.api.appLog.sizes()
  return (Object.keys(FILES) as AppLogSource[]).filter((s) => sizes[FILES[s]] !== undefined)
}
