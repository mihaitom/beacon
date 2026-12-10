import { beforeEach, describe, expect, it } from 'vitest'
import { markTooHeavy } from '../deviceLimits'
import { BUILTIN_PRESETS } from '../presets'
import {
  pickDrawablePreset,
  presetLeftPool,
  presetOnStart,
  presetUsable,
  switchTimerSeconds,
} from '../presetRotation'

const [a, b, c] = BUILTIN_PRESETS.map((entry) => entry.key) as [string, string, string]

describe('presetRotation', () => {
  beforeEach(() => localStorage.clear())

  it('lets go of a retired or too heavy preset', () => {
    expect(presetUsable(a)).toBe(true)
    expect(presetUsable(null)).toBe(false)
    expect(presetUsable('builtin:no-longer-shipped')).toBe(false)
    markTooHeavy(a)
    expect(presetUsable(a)).toBe(false)
  })

  it('never picks one this device cannot draw, nor the current one', () => {
    markTooHeavy(b)
    for (const seed of [0, 0.4, 0.99]) {
      const picked = pickDrawablePreset([a, b, c], a, seed)
      expect(picked).toBe(c)
    }
  })

  it('starts on the fixed choice, then the last one, then a new pick', () => {
    expect(presetOnStart(b, a, [a, b, c], 0)).toBe(b)
    expect(presetOnStart(null, a, [a, b, c], 0)).toBe(a)
    expect(presetOnStart(null, null, [a, b, c], 0)).toBe(a)
    markTooHeavy(b)
    expect(presetOnStart(b, null, [b, c], 0)).toBe(c)
  })

  it('moves on when a new pool leaves the current preset out', () => {
    expect(presetLeftPool(a, [a, b])).toBe(false)
    expect(presetLeftPool(a, [b, c])).toBe(true)
    expect(presetLeftPool(null, [a])).toBe(true)
    markTooHeavy(a)
    expect(presetLeftPool(a, [a, b])).toBe(true)
  })

  it('times changes only in time mode, while showing and playing', () => {
    const time = { switchMode: 'time', intervalSeconds: 90 } as const
    expect(switchTimerSeconds(time, true, true)).toBe(90)
    expect(switchTimerSeconds(time, true, false)).toBe(0)
    expect(switchTimerSeconds(time, false, true)).toBe(0)
    expect(switchTimerSeconds({ switchMode: 'song', intervalSeconds: 90 }, true, true)).toBe(0)
  })
})
