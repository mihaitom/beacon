// The timing a preset gets for the lyrics it draws itself, and which
// presets those are. What reaches the screen is covered by
// lyricPicture.browser.test.ts.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { MilkdropVisualizer } from 'butterchurn'
import coverGlow from '@/assets/milkdrop/presets/beacon-cover-glow.json'
import attractors from '@/assets/milkdrop/presets/beacon-strange-attractors.json'
import { LyricPicture, drawsLyrics } from '../lyricPicture'

const visualizer = {} as MilkdropVisualizer
const line = (key: string) => ({ key, text: key })

describe('LyricPicture', () => {
  let picture: LyricPicture
  const at = (ms: number, key: string | null) =>
    picture.step(visualizer, key ? line(key) : null, ms, false)

  beforeEach(() => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
    picture = new LyricPicture()
  })

  it('counts from when a line came, and from when the one before it ended', () => {
    expect(at(0, null)).toEqual({ here: -1, gone: -1, singing: false })
    at(1000, 'a')
    expect(at(1500, 'a')).toEqual({ here: 0.5, gone: -1, singing: true })
    expect(at(3000, 'b')).toMatchObject({ here: 0, gone: 0 })
    expect(at(3500, 'b')).toMatchObject({ here: 0.5, gone: 0.5 })
  })

  it('takes a short break for singing still, a long one not', () => {
    at(0, 'a')
    at(2000, null)
    expect(at(5000, null)).toMatchObject({ here: -1, singing: true })
    expect(at(12_000, null).singing).toBe(false)
  })

  it('lets a line go that nothing follows, and does not bring it back', () => {
    at(0, 'a')
    expect(at(10_000, 'a').here).toBe(-1)
    expect(at(11_000, 'a').here).toBe(-1)
    expect(at(12_000, 'b').here).toBe(0)
  })
})

describe('drawsLyrics', () => {
  it('goes by what the preset reads', () => {
    expect(drawsLyrics(coverGlow.preset)).toBe(true)
    expect(drawsLyrics(attractors.preset)).toBe(false)
  })
})
