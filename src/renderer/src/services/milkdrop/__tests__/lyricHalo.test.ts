// The hills round the words that the Fractal Zoom's bands bend around.
import { describe, expect, it } from 'vitest'
import { blur } from '../lyricHalo'

const WIDTH = 40
const HEIGHT = 30
const at = (values: Float32Array, x: number, y: number) => values[y * WIDTH + x]!

describe('blur', () => {
  it('spreads a spot evenly and loses nothing of it', () => {
    const spot = new Float32Array(WIDTH * HEIGHT)
    spot[15 * WIDTH + 20] = 100
    const soft = blur(spot, WIDTH, HEIGHT, 2)
    expect(soft.reduce((sum, value) => sum + value, 0)).toBeCloseTo(100, 2)
    expect(at(soft, 20, 15)).toBe(Math.max(...soft))
    expect(at(soft, 17, 15)).toBeCloseTo(at(soft, 23, 15), 4)
    expect(at(soft, 20, 12)).toBeCloseTo(at(soft, 17, 15), 4)
    // Downhill all the way, or a band would close in on itself there.
    for (let x = 21; x < 30; x++) {
      expect(at(soft, x, 15)).toBeLessThanOrEqual(at(soft, x - 1, 15) + 1e-4)
    }
  })

  it('falls off to nothing past the edge', () => {
    const soft = blur(new Float32Array(WIDTH * HEIGHT).fill(1), WIDTH, HEIGHT, 2)
    expect(at(soft, 20, 15)).toBeCloseTo(1, 4)
    expect(at(soft, 0, 15)).toBeLessThan(0.6)
  })
})
