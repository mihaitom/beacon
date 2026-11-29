/** What the Stats page's listening year reads out of the log's timestamps.
 * All of it is in the listener's own time zone, which is why it happens here
 * and not in connect. */

export interface YearDay {
  date: Date
  count: number
  /** 0 for nothing played, 1-4 for how much compared with this listener's
   * own busy days. */
  level: number
}

export interface YearWeek {
  /** Monday first. Null for a day outside what is shown: one still to
   * come, or one of the year before in a calendar year's first week. */
  days: (YearDay | null)[]
  /** The month this week opens, 0-11, or null when it continues one. */
  month: number | null
}

const DAY_MS = 86_400_000

/** A calendar day as a plain integer, which keeps a daylight saving change
 * (a 23- or 25-hour day) out of the arithmetic. */
function dayNumber(date: Date): number {
  return Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()) / DAY_MS
}

function dateFor(day: number): Date {
  const utc = new Date(day * DAY_MS)
  return new Date(utc.getUTCFullYear(), utc.getUTCMonth(), utc.getUTCDate())
}

function countsByDay(timestamps: number[]): Map<number, number> {
  const counts = new Map<number, number>()
  for (const ts of timestamps) {
    const day = dayNumber(new Date(ts * 1000))
    counts.set(day, (counts.get(day) ?? 0) + 1)
  }
  return counts
}

/** The 95th percentile rather than the maximum: one party night would
 * otherwise leave every ordinary day in the lowest step. */
function busyDay(counts: number[]): number {
  const sorted = [...counts].sort((a, b) => a - b)
  return sorted[Math.floor((sorted.length - 1) * 0.95)] ?? 1
}

function levelOf(count: number, busy: number): number {
  if (count === 0) return 0
  return Math.min(4, Math.max(1, Math.ceil((count / busy) * 4)))
}

/** `weeks` columns ending with the week `today` is in. */
export function buildYear(timestamps: number[], today: Date, weeks = 53): YearWeek[] {
  const lastDay = dayNumber(today)
  const mondayOffset = (today.getDay() + 6) % 7
  const firstMonday = lastDay - mondayOffset - (weeks - 1) * 7
  return buildWeeks(countsByDay(timestamps), firstMonday, lastDay)
}

/** One calendar year, January to December. Its days still to come stay
 * empty, so the year keeps its full width. */
export function buildCalendarYear(timestamps: number[], year: number, today: Date): YearWeek[] {
  const first = dayNumber(new Date(year, 0, 1))
  const end = dayNumber(new Date(year, 11, 31))
  return buildWeeks(countsByDay(timestamps), first, Math.min(end, dayNumber(today)), end)
}

function mondayOf(day: number): number {
  return day - ((dateFor(day).getDay() + 6) % 7)
}

/** Week columns from the week `first` is in to the one `end` is in, with the
 * days from `first` to `last` filled and the others null. */
function buildWeeks(
  counts: Map<number, number>,
  first: number,
  last: number,
  end = last,
): YearWeek[] {
  const shown: number[] = []
  for (let day = first; day <= last; day++) {
    const count = counts.get(day)
    if (count) shown.push(count)
  }
  const busy = busyDay(shown)

  const result: YearWeek[] = []
  let lastMonth = -1
  for (let monday = mondayOf(first); monday <= end; monday += 7) {
    const days: (YearDay | null)[] = []
    for (let offset = 0; offset < 7; offset++) {
      const day = monday + offset
      if (day < first || day > last) {
        days.push(null)
        continue
      }
      const count = counts.get(day) ?? 0
      days.push({ date: dateFor(day), count, level: levelOf(count, busy) })
    }
    // The month the week's first shown day is in: a year's first week
    // starts in it, not in the December before.
    const month = dateFor(Math.max(monday, first)).getMonth()
    result.push({ days, month: month === lastMonth ? null : month })
    lastMonth = month
  }
  // A month the calendar shows only the last week or two of has no room
  // for its name, which would run into the next one's.
  const [opening, second, third] = result
  if (opening && (second?.month != null || third?.month != null)) opening.month = null
  return result
}

/** The calendar years with at least one play, newest first. */
export function listenedYears(timestamps: number[]): number[] {
  const years = new Set<number>()
  for (const ts of timestamps) years.add(new Date(ts * 1000).getFullYear())
  return [...years].sort((a, b) => b - a)
}

/** The plays inside the days a calendar shows. */
export function playsShown(timestamps: number[], weeks: YearWeek[]): number[] {
  const days = weeks.flatMap((week) => week.days).filter((day) => day !== null)
  const first = days[0]
  const last = days[days.length - 1]
  if (!first || !last) return []
  const since = dayBounds(first.date).since
  const until = dayBounds(last.date).until
  return timestamps.filter((ts) => ts >= since && ts < until)
}

/** A streak survives today not having been played yet: it only ends once a
 * whole day has gone by without music. */
export function streaks(
  timestamps: number[],
  today: Date,
): {
  current: number
  longest: number
} {
  const played = new Set(countsByDay(timestamps).keys())

  let longest = 0
  for (const day of played) {
    if (played.has(day - 1)) continue
    let length = 1
    while (played.has(day + length)) length += 1
    longest = Math.max(longest, length)
  }

  const todayNumber = dayNumber(today)
  let cursor = played.has(todayNumber) ? todayNumber : todayNumber - 1
  let current = 0
  while (played.has(cursor)) {
    current += 1
    cursor -= 1
  }
  return { current, longest }
}

/** Plays per hour of the day, midnight first. */
export function playsByHour(timestamps: number[]): number[] {
  const hours = Array.from({ length: 24 }, () => 0)
  for (const ts of timestamps) {
    const hour = new Date(ts * 1000).getHours()
    hours[hour] = (hours[hour] ?? 0) + 1
  }
  return hours
}

/** Where a calendar day begins and ends in UTC seconds, for asking connect
 * about it. Midnight to midnight here, so a clock change makes it 23 or 25
 * hours long. */
export function dayBounds(date: Date): { since: number; until: number } {
  const start = new Date(date.getFullYear(), date.getMonth(), date.getDate())
  const end = new Date(date.getFullYear(), date.getMonth(), date.getDate() + 1)
  return { since: start.getTime() / 1000, until: end.getTime() / 1000 }
}
