// The guess at when each word of a line is sung.
import { describe, expect, it } from 'vitest'
import { wordTimes, wordsOf, writtenBy } from '../lyricWords'

const LINE = 'Just know if you cross her, then you cross me'.split(' ')

describe('wordsOf', () => {
  it('splits at spaces, and Japanese, which has none, into words', () => {
    expect(wordsOf(' for  the summer ')).toEqual(['for', 'the', 'summer'])
    const words = wordsOf('君の名前を、呼ぶ')
    expect(words.length).toBeGreaterThan(2)
    expect(words.join('')).toBe('君の名前を、呼ぶ')
  })
})

describe('wordTimes', () => {
  it('has every word written, in order, before the next line comes', () => {
    for (const after of [0.4, 0.8, 1, 1.5, 2, 4]) {
      const beats = Array.from({ length: 10 }, (_, i) => i * 0.47)
      for (const grid of [[], beats]) {
        const times = wordTimes(LINE, after, grid)
        expect(times[0]!.start).toBe(0)
        for (let i = 1; i < times.length; i++) {
          expect(times[i]!.start).toBeGreaterThan(times[i - 1]!.start)
        }
        const { start, takes } = times.at(-1)!
        expect(start + takes).toBeLessThanOrEqual(writtenBy(after) + 1e-6)
      }
    }
  })

  it('does not drag a short line out to the next one', () => {
    expect(wordTimes(['Oh', 'no'], 9)[1]!.start).toBeLessThan(1)
  })

  it('gives a long word more time than a short one', () => {
    const [, second, third, fourth] = wordTimes(['a', 'understanding', 'a', 'a'], 10)
    expect(third!.start - second!.start).toBeGreaterThan((fourth!.start - third!.start) * 2)
  })

  it('starts a word on a beat close by, and leaves one far off alone', () => {
    const guess = wordTimes(['oh', 'no'], 9)[1]!.start
    expect(wordTimes(['oh', 'no'], 9, [0, guess + 0.06, 5])[1]!.start).toBeCloseTo(guess + 0.06)
    expect(wordTimes(['oh', 'no'], 9, [guess + 0.4])[1]!.start).toBeCloseTo(guess)
  })
})
