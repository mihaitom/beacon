import { afterEach, describe, expect, it, vi } from 'vitest'
import { barsMode, canShowMilkdrop, visualizerFeed } from '../visualizerControl'

describe('canShowMilkdrop', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('needs what the bars need, a wide screen, and no wish for less motion', () => {
    expect(canShowMilkdrop(true, false)).toBe(true)
    expect(canShowMilkdrop(false, false)).toBe(false)
    expect(canShowMilkdrop(true, true)).toBe(false)
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    expect(canShowMilkdrop(true, false)).toBe(false)
  })
})

describe('barsMode', () => {
  it('reads locally or from the cast, and nothing while hidden or paused', () => {
    expect(barsMode(true, true, false)).toBe('local')
    expect(barsMode(true, true, true)).toBe('cast')
    expect(barsMode(true, false, true)).toBe('idle')
    expect(barsMode(false, true, true)).toBe('idle')
  })
})

describe('visualizerFeed', () => {
  it('asks for the waveform for Milkdrop, even with the bars switched off', () => {
    expect(visualizerFeed(true, true, false)).toBe('waveform')
    expect(visualizerFeed(true, true, true)).toBe('waveform')
  })

  it('asks for bands only while the bars show', () => {
    expect(visualizerFeed(true, false, true)).toBe('bands')
    expect(visualizerFeed(true, false, false)).toBe('none')
  })

  it('asks for nothing while no frames are needed', () => {
    expect(visualizerFeed(false, true, true)).toBe('none')
  })
})
