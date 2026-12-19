import { describe, expect, it } from 'vitest'
import {
  formatBigDuration,
  formatBytes,
  formatNumber,
  formatPercent,
  formatRating,
  formatShare,
  type Translate,
} from '../statsFormat'

/** Echoes the key and its parameters, so a test sees which message was
 * picked without depending on its wording. */
const t: Translate = (key, params) => `${key} ${JSON.stringify(params ?? {})}`

describe('formatNumber', () => {
  it("groups digits the locale's way", () => {
    expect(formatNumber(19529, 'en')).toBe('19,529')
    expect(formatNumber(19529, 'de')).toBe('19.529')
  })
})

describe('formatBytes', () => {
  it('steps up in decimal thousands, as a disk is labelled', () => {
    expect(formatBytes(999, 'en')).toBe('999 byte')
    expect(formatBytes(1000, 'en')).toBe('1 kB')
    expect(formatBytes(1_500_000_000, 'en')).toBe('1.5 GB')
  })

  it('keeps a decimal only below ten', () => {
    expect(formatBytes(9_400_000, 'en')).toBe('9.4 MB')
    expect(formatBytes(25_400_000, 'en')).toBe('25 MB')
  })

  it('stops at the largest unit instead of running out of them', () => {
    expect(formatBytes(5e18, 'en')).toBe('5,000 PB')
  })
})

describe('formatRating', () => {
  it('rounds to one decimal in the locale', () => {
    expect(formatRating(4.25, 'de')).toBe('4,3 ★')
    expect(formatRating(4, 'en')).toBe('4 ★')
  })
})

describe('formatPercent', () => {
  it('takes a whole percent, not a fraction', () => {
    expect(formatPercent(16, 'en')).toBe('16%')
  })
})

describe('formatShare', () => {
  it('never rounds a share to a figure that says something else', () => {
    // 50 of 19,529 heard is not "0%" - that reads as nothing at all.
    expect(formatShare(50, 19529, 'en')).toBe('< 1%')
    expect(formatShare(19500, 19529, 'en')).toBe('> 99%')
    expect(formatShare(0, 19529, 'en')).toBe('0%')
    expect(formatShare(19529, 19529, 'en')).toBe('100%')
    expect(formatShare(1, 2, 'en')).toBe('50%')
  })

  it('survives an empty whole without dividing by zero', () => {
    expect(formatShare(0, 0, 'en')).toBe('0%')
  })
})

describe('formatBigDuration', () => {
  it('switches unit as the total grows', () => {
    expect(formatBigDuration(90 * 60, t)).toBe(t('stats.hours', { hours: 1, minutes: 30 }))
    expect(formatBigDuration(50 * 3600, t)).toBe(t('stats.days', { days: 2, hours: 2 }))
    expect(formatBigDuration(45 * 60, t)).toBe(t('stats.minutes', { minutes: 45 }))
  })

  it('switches to days at the first full day, not the second', () => {
    expect(formatBigDuration(25 * 3600, t)).toBe(t('stats.days', { days: 1, hours: 1 }))
    expect(formatBigDuration(23 * 3600, t)).toBe(t('stats.hours', { hours: 23, minutes: 0 }))
  })

  it('rounds down to whole minutes rather than showing seconds', () => {
    expect(formatBigDuration(59, t)).toBe(t('stats.minutes', { minutes: 0 }))
    expect(formatBigDuration(119, t)).toBe(t('stats.minutes', { minutes: 1 }))
  })
})
