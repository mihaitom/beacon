// What of a logo is ink, and in which order it is drawn.
import { describe, expect, it, vi } from 'vitest'
import { LogoShelf, logoInk, logoStrokes, type LogoDrawing } from '../lyricLogo'

const WIDTH = 60
const HEIGHT = 20

function pixels(at: (x: number, y: number) => [tone: number, alpha: number]) {
  const data = new Uint8ClampedArray(WIDTH * HEIGHT * 4)
  for (let i = 0; i < WIDTH * HEIGHT; i++) {
    const [tone, alpha] = at(i % WIDTH, Math.floor(i / WIDTH))
    data.set([tone, tone, tone, alpha], i * 4)
  }
  return { data, width: WIDTH, height: HEIGHT }
}
const spot = (x: number, y: number) => y * WIDTH + x

describe('logoInk', () => {
  it('takes all of a logo in one colour, dark or light', () => {
    for (const tone of [0, 255]) {
      const ink = logoInk(pixels((x) => [tone, x < 30 ? 255 : 0]))
      expect([ink[spot(5, 5)], ink[spot(40, 5)]]).toEqual([255, 0])
    }
  })

  it('leaves the letters on a plate open', () => {
    const letter = (x: number) => x >= 10 && x < 20
    const ink = logoInk(pixels((x) => [letter(x) ? 0 : 255, 255]))
    expect(ink[spot(5, 5)]).toBe(255)
    expect(ink[spot(15, 5)]).toBe(0)
  })

  it('does not tear shaded letters apart', () => {
    const ink = logoInk(pixels((_, y) => [30 + y * 11, 255]))
    expect(Math.min(...ink)).toBe(255)
  })
})

describe('logoStrokes', () => {
  // Two boxes beside each other.
  const ink = new Uint8ClampedArray(WIDTH * HEIGHT)
  for (let y = 3; y < 17; y++) {
    for (let x = 0; x < 20; x++) ink[spot(5 + x, y)] = ink[spot(35 + x, y)] = 255
  }
  const { whose, along } = logoStrokes(ink, WIDTH, HEIGHT)

  it('fills the inside of what the pen goes round', () => {
    expect(whose[spot(5, 10)]).toBe(0)
    expect(whose[spot(15, 10)]).toBe(1)
    expect(whose[spot(30, 10)]).toBe(-1)
    // A little past the ink, for the smoothing.
    expect(whose[spot(3, 10)]).toBe(0)
  })

  it('draws from left to right, within the time there is', () => {
    expect(along[spot(5, 3)]).toBeLessThan(along[spot(24, 10)]!)
    expect(along[spot(5, 3)]).toBeLessThan(along[spot(35, 3)]!)
    expect(along[spot(12, 10)]).toBeLessThan(along[spot(45, 10)]!)
    expect(Math.max(...along)).toBeLessThanOrEqual(1)
  })
})

describe('LogoShelf', () => {
  const drawing = (width: number) => ({ width }) as LogoDrawing

  it('has the next logo ready by the time its song comes', async () => {
    const load = vi.fn(async (url: string) => drawing(url.length))
    const shelf = new LogoShelf(load)
    shelf.keep(['a', 'bb'])
    expect(shelf.get('bb')).toBeUndefined()
    await vi.waitFor(() => expect(shelf.get('bb')).toEqual(drawing(2)))
    shelf.keep(['bb', null])
    expect(shelf.get('bb')).toEqual(drawing(2))
    expect(shelf.get('a')).toBeUndefined()
    expect(load).toHaveBeenCalledTimes(2)
  })

  it('calls off one no longer needed, and tries a failed one again', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const signals: AbortSignal[] = []
    const load = vi.fn(async (_url: string, signal: AbortSignal): Promise<LogoDrawing | null> => {
      signals.push(signal)
      throw new Error('gone')
    })
    const shelf = new LogoShelf(load)
    shelf.keep(['a'])
    await vi.waitFor(() => expect(shelf.get('a')).toBeNull())
    load.mockResolvedValueOnce(drawing(1))
    shelf.keep(['a'])
    await vi.waitFor(() => expect(shelf.get('a')).toEqual(drawing(1)))
    shelf.keep(['b'])
    shelf.keep([])
    expect(signals.at(-1)!.aborted).toBe(true)
    vi.restoreAllMocks()
  })
})
