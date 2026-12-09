/** Times in the log view are the log's own wall clock as text,
 * `YYYY-MM-DDTHH:MM:SS` (connect/core/log_reader.py). A string without a
 * zone reads as local time in a Date and is written back the same way, so
 * the two round-trip on any machine. */

const pad = (n: number) => String(n).padStart(2, '0')

export function toStamp(ms: number): string {
  const d = new Date(ms)
  return (
    `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}` +
    `T${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
  )
}

export function stampMs(stamp: string): number {
  return new Date(stamp).getTime()
}

/** `HH:MM`, with the day in front when `withDay`. */
export function formatStamp(stamp: string, locale: string, withDay: boolean): string {
  return new Intl.DateTimeFormat(locale, {
    ...(withDay ? { day: 'numeric', month: 'short' } : {}),
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(stamp))
}

/** Whether a span crosses midnight, so its times need their day. */
export function spansDays(start: string, end: string): boolean {
  return start.slice(0, 10) !== end.slice(0, 10)
}
