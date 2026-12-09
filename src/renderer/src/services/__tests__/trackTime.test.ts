import { describe, expect, it } from 'vitest'
import { formatTrackTime } from '../trackTime'

describe('formatTrackTime', () => {
  it('writes minutes and zero-padded seconds', () => {
    expect(formatTrackTime(65)).toBe('1:05')
    expect(formatTrackTime(0)).toBe('0:00')
  })

  it('keeps counting minutes past the hour', () => {
    expect(formatTrackTime(3725)).toBe('62:05')
  })

  it('rounds to the nearest second, carrying into the minute', () => {
    expect(formatTrackTime(59.6)).toBe('1:00')
  })

  it('never shows a negative time', () => {
    expect(formatTrackTime(-3)).toBe('0:00')
  })
})
