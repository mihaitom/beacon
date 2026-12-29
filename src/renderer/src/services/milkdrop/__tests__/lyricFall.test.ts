// How a sung line comes apart over water. That it is seen doing so is
// covered by lyricPicture.browser.test.ts.
import { describe, expect, it } from 'vitest'
import { FALL_SECONDS, letterAt, lettersOf, meetsWater } from '../lyricFall'

const WATER = 640
/** Every character 10 wide. */
const context = {
  font: '700 100px sans-serif',
  measureText: (text: string) => ({ width: text.length * 10 }),
} as unknown as CanvasRenderingContext2D
const fall = (row: string, y = 100) => lettersOf(context, row, 500, y, 100, WATER)

describe('lettersOf', () => {
  it('starts each letter where it stood in the row, leaving out the spaces', () => {
    expect(fall('ab c').map(({ text, x }) => [text, x])).toEqual([
      ['a', 485],
      ['b', 495],
      ['c', 515],
    ])
  })

  it('sets out from the right for a script read that way', () => {
    const [first, second] = fall('\u05d0\u05d1')
    expect(first!.x).toBeGreaterThan(second!.x)
  })

  it('keeps joined letters together', () => {
    expect(fall('\u0645\u0631\u062d\u0628\u0627 \u0628\u0643')).toHaveLength(2)
  })
})

describe('letterAt', () => {
  it('holds a letter until it lets go', () => {
    const letter = { ...fall('a')[0]!, delay: 0.2 }
    const { x, y, angle } = letterAt(letter, 0.2)
    expect([x, y]).toEqual([letter.x, letter.y])
    expect(angle).toBeCloseTo(0)
  })

  it('has it at the water when it is said to meet it, and going under from there', () => {
    for (const letter of fall('falling')) {
      const meets = meetsWater(letter)
      expect(letterAt(letter, meets).y).toBeCloseTo(WATER)
      expect(letterAt(letter, meets + 0.1).y).toBeGreaterThan(WATER)
    }
  })

  it('never lets one rise', () => {
    for (const letter of fall('falling')) {
      let before = letter.y
      for (let since = 0; since < 1; since += 0.02) {
        const { y } = letterAt(letter, since)
        expect(y).toBeGreaterThanOrEqual(before)
        before = y
      }
    }
  })

  it('leaves time for the rings of the last one', () => {
    for (const letter of fall('a line of some length', 0)) {
      expect(meetsWater(letter)).toBeLessThan(FALL_SECONDS / 2)
    }
  })
})
