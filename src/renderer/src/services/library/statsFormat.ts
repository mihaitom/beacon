/** How the Stats page writes its figures. Everything takes the locale, so the
 * page and its panels agree on separators and signs. */

/** A message from the locale files, with its parameters filled in and, given
 * a count, its plural form chosen. */
export type Translate = (key: string, params?: Record<string, unknown>, plural?: number) => string

const BYTE_UNITS = ['byte', 'kilobyte', 'megabyte', 'gigabyte', 'terabyte', 'petabyte']

export function formatNumber(value: number, locale: string): string {
  return value.toLocaleString(locale)
}

/** Decimal units, as a disk's label counts them. */
export function formatBytes(bytes: number, locale: string): string {
  let value = bytes
  let unit = 0
  while (value >= 1000 && unit < BYTE_UNITS.length - 1) {
    value /= 1000
    unit += 1
  }
  return new Intl.NumberFormat(locale, {
    style: 'unit',
    unit: BYTE_UNITS[unit],
    maximumFractionDigits: value < 10 ? 1 : 0,
  }).format(value)
}

export function formatRating(value: number, locale: string): string {
  return `${value.toLocaleString(locale, { maximumFractionDigits: 1 })} ★`
}

/** 16 %, 16%, 16 % - where the sign goes is the language's call. */
export function formatPercent(value: number, locale: string): string {
  return new Intl.NumberFormat(locale, { style: 'percent' }).format(value / 100)
}

/** A share as a whole percent, never rounded to a figure that says
 * something else: 50 songs heard out of 19,529 is "< 1 %", not "0 %",
 * which read as nothing at all. Same at the other end. */
export function formatShare(part: number, whole: number, locale: string): string {
  if (whole <= 0) return formatPercent(0, locale)
  const percent = Math.round((part / whole) * 100)
  if (part > 0 && percent === 0) return `< ${formatPercent(1, locale)}`
  if (part < whole && percent === 100) return `> ${formatPercent(99, locale)}`
  return formatPercent(percent, locale)
}

/** A long stretch of music in the largest unit that fits, down to whole
 * minutes. */
export function formatBigDuration(totalSeconds: number, t: Translate): string {
  const totalMinutes = Math.floor(totalSeconds / 60)
  const days = Math.floor(totalMinutes / 1440)
  const hours = Math.floor((totalMinutes % 1440) / 60)
  const minutes = totalMinutes % 60
  if (days > 0) return t('stats.days', { days, hours })
  if (hours > 0) return t('stats.hours', { hours, minutes })
  return t('stats.minutes', { minutes })
}
