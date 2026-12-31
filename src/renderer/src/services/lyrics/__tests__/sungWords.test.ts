import { describe, expect, it } from 'vitest'
import { sungWords, wordsOfLine } from '../sungWords'

const line = {
  time: 10,
  text: '(oh) wonder wall',
  words: [
    { from: 1, time: 10 },
    { from: 5, time: 11 },
    { from: 8, time: 11.4 },
    { from: 12, time: 12 },
  ],
}

describe('wordsOfLine', () => {
  it('cuts a line up without losing any of it', () => {
    const words = wordsOfLine(line)!
    expect(words.map(({ text }) => text)).toEqual(['(oh) ', 'won', 'der ', 'wall'])
    expect(words.map(({ text }) => text).join('')).toBe(line.text)
  })

  it('leaves a line alone that only has a time itself', () => {
    expect(wordsOfLine({ time: 1, text: 'oh' })).toBeNull()
  })
})

describe('sungWords', () => {
  const words = wordsOfLine(line)!

  it('counts the words whose time has come', () => {
    expect([9, 10, 11.2, 30].map((at) => sungWords(words, at, 0))).toEqual([0, 1, 2, 4])
  })

  it('keeps a word lit when the position is put right, but not after a seek back', () => {
    expect(sungWords(words, 11.9, 4)).toBe(4)
    expect(sungWords(words, 10.5, 4)).toBe(1)
  })
})
