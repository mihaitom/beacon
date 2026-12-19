import { describe, expect, it } from 'vitest'
import { calculateReplayGain, needsMeasuring, rememberMeasured } from '../replayGain'

const dB = (db: number): number => 10 ** (db / 20)
const SONG = { mode: 'song', preamp: 0 } as const

describe('calculateReplayGain', () => {
  it('leaves everything alone with ReplayGain off', () => {
    const song = { id: 'a', replayGain: { trackGain: -6 } }
    expect(calculateReplayGain(song, { mode: 'off', preamp: 6 })).toBe(1)
  })

  it('raises the gain by the preamp, but never past the peak', () => {
    const song = { id: 'a', replayGain: { trackGain: -6, trackPeak: 0.8 } }
    expect(calculateReplayGain(song, { mode: 'song', preamp: 3 })).toBeCloseTo(dB(-3))
    expect(calculateReplayGain(song, { mode: 'song', preamp: 12 })).toBe(1 / 0.8)
  })

  it('gives a song without ReplayGain from the library no gain at all', () => {
    const song = { id: 'al-1', replayGain: null }
    expect(needsMeasuring(song, SONG)).toBe(false)
    expect(calculateReplayGain(song, { mode: 'song', preamp: 6 })).toBe(1)
  })

  it('plays a song still to be measured at the preamp, and measured at its own level', () => {
    const song = { id: 'ext:replaygain-test', replayGain: null }
    const settings = { mode: 'song', preamp: 4 } as const
    expect(needsMeasuring(song, settings)).toBe(true)
    expect(calculateReplayGain(song, settings)).toBeCloseTo(dB(4))

    rememberMeasured(song.id, { trackGain: -10, trackPeak: 0.5 })

    expect(needsMeasuring(song, settings)).toBe(false)
    expect(calculateReplayGain(song, settings)).toBeCloseTo(dB(-6))
  })

  it('measures Deezer previews too, but not with ReplayGain off', () => {
    const preview = { id: 'deezer:42', replayGain: null }
    expect(needsMeasuring(preview, SONG)).toBe(true)
    expect(needsMeasuring(preview, { mode: 'off', preamp: 0 })).toBe(false)
  })
})
