// The timing a preset gets for the lyrics it draws itself, and which
// presets those are. What reaches the screen is covered by
// lyricPicture.browser.test.ts.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { MilkdropVisualizer } from 'butterchurn'
import coverGlow from '@/assets/milkdrop/presets/beacon-cover-glow.json'
import attractors from '@/assets/milkdrop/presets/beacon-strange-attractors.json'
import { LyricPicture, drawsLyrics, lyricShape } from '../lyricPicture'

const visualizer = {} as MilkdropVisualizer
const line = (key: string) => ({ key, text: key })

describe('LyricPicture', () => {
  let picture: LyricPicture
  const at = (ms: number, key: string | null) =>
    picture.step(visualizer, key ? line(key) : null, ms, lyricShape(undefined, 1600, 900))

  beforeEach(() => {
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
    picture = new LyricPicture()
  })

  it('counts from when a line came, and from when the one before it ended', () => {
    expect(at(0, null)).toMatchObject({ here: -1, gone: -1, singing: false })
    at(1000, 'a')
    expect(at(1500, 'a')).toMatchObject({ here: 0.5, gone: -1, singing: true })
    expect(at(3000, 'b')).toMatchObject({ here: 0, gone: 0 })
    expect(at(3500, 'b')).toMatchObject({ here: 0.5, gone: 0.5 })
  })

  it('takes a short break for singing still, a long one not', () => {
    at(0, 'a')
    at(2000, null)
    expect(at(5000, null)).toMatchObject({ here: -1, singing: true })
    expect(at(12_000, null).singing).toBe(false)
  })

  it('lets a line over water go before the next one comes, a short one later', () => {
    const over = (ms: number, ahead: number, after: number) =>
      picture.step(
        visualizer,
        { ...line('a'), next: { text: 'b', in: ahead, after } },
        ms,
        lyricShape('water', 1600, 900),
      )
    expect(over(0, 1.5, 6).here).toBe(0)
    expect(over(700, 0.8, 6)).toMatchObject({ here: -1, gone: 0, singing: true })
    expect(over(800, 0.7, 6).here).toBe(-1)
    picture.clear()
    expect(over(2000, 0.8, 2).here).toBe(0)
    expect(over(2400, 0.4, 2).here).toBe(-1)
  })

  it('lets a line go that nothing follows, and does not bring it back', () => {
    at(0, 'a')
    expect(at(10_000, 'a').here).toBe(-1)
    expect(at(11_000, 'a').here).toBe(-1)
    expect(at(12_000, 'b').here).toBe(0)
  })

  it('keeps lettering to the song, through a pause and a seek', () => {
    const sung = (ms: number, into: number) =>
      picture.step(visualizer, { ...line('a'), into }, ms, lyricShape('lettering', 1600, 900))
    expect(sung(0, 2).here).toBe(2)
    expect(sung(15_000, 2.1).here).toBeCloseTo(2.1)
    expect(sung(16_000, 6).here).toBeCloseTo(6)
    expect(sung(16_100, 0.5).here).toBeCloseTo(0.5)
    // Held long enough it goes, until sought back into.
    expect(sung(26_000, 10.4).here).toBe(-1)
    expect(sung(26_100, 10.5).here).toBe(-1)
    expect(sung(26_200, 1).here).toBeCloseTo(1)
  })

  it('keeps a lettered line for as long as it is sung', () => {
    const words = [
      { from: 0, time: 0 },
      { from: 2, time: 12 },
    ]
    const sung = (into: number) =>
      picture.step(
        visualizer,
        { ...line('a'), into, words },
        into * 1000,
        lyricShape('lettering', 1600, 900),
      )
    sung(0)
    expect(sung(12.5).here).toBeCloseTo(12.5)
    expect(sung(14).here).toBe(-1)
  })

  it('keeps the last picture of a song until the song is over', () => {
    const closing = (ms: number, ends: number) =>
      picture.step(visualizer, { ...line('a'), ends }, ms, lyricShape(undefined, 1600, 900))
    expect(closing(0, 13)).toMatchObject({ here: 0 })
    expect(closing(12_000, 1)).toMatchObject({ here: 12 })
    expect(at(13_000, null).here).toBe(-1)
  })
})

describe('lyricShape', () => {
  it('goes beside the middle only where the preset and the picture have room', () => {
    const { width, height } = lyricShape(undefined, 1600, 900)
    expect(lyricShape('water', 1600, 900)).not.toMatchObject({ width, height })
    expect(lyricShape('water', 900, 900)).toMatchObject({ width, height })
  })
})

describe('drawsLyrics', () => {
  it('goes by what the preset reads', () => {
    expect(drawsLyrics(coverGlow.preset)).toBe(true)
    expect(drawsLyrics(attractors.preset)).toBe(false)
  })
})
