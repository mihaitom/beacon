// Which words stand out, which get a drawing and where that finds room. The
// lettering itself is covered by lyricPicture.browser.test.ts.
import { describe, expect, it } from 'vitest'
import { drawingFor } from '../lyricDrawings'
import { roomBeside, weighed } from '../lyricLettering'

describe('drawingFor', () => {
  it('knows a word in any of the languages, however it is written', () => {
    const heart = drawingFor('love')
    expect(heart).not.toBeNull()
    for (const word of ['LOVE,', 'Liebe', 'l’amour', "love's", 'corazón', 'cœur', '"cuore"']) {
      expect(drawingFor(word), word).toBe(heart)
    }
    expect(drawingFor("l'été")).toBe(drawingFor('sunshine'))
  })

  it('draws nothing for a word that only contains one', () => {
    for (const word of ['glove', 'start', 'carpet', 'the', '...']) {
      expect(drawingFor(word), word).toBeNull()
    }
  })
})

describe('weighed', () => {
  it('makes the words of the title large, and little ones small', () => {
    const words = weighed('if you cross her then you cross me'.split(' '), 'Cross Me')
    const big = words.filter((word) => word.weight === 'big').map((word) => word.text)
    expect(big).toEqual(['cross', 'cross'])
    expect(words[0]!.weight).toBe('small')
  })
})

describe('roomBeside', () => {
  const sheet = { width: 1920, height: 1200 }
  const word = { x: 800, y: 600, width: 300, size: 120 }

  it('keeps a drawing off the words, the other drawings and the edge', () => {
    const words = [word, { x: 300, y: 600, width: 450, size: 120 }]
    const taken: { x: number; y: number; size: number }[] = []
    for (let i = 0; i < 3; i++) {
      const spot = roomBeside(word, words, taken, sheet)!
      expect(spot).not.toBeNull()
      expect(Math.min(spot.x, spot.y)).toBeGreaterThan(0)
      expect(spot.x + spot.size).toBeLessThan(sheet.width)
      expect(spot.y + spot.size).toBeLessThan(sheet.height)
      for (const { x, y, width, size } of words) {
        const clear =
          spot.x >= x + width ||
          spot.x + spot.size <= x ||
          spot.y >= y ||
          spot.y + spot.size <= y - size * 0.8
        expect(clear).toBe(true)
      }
      for (const other of taken) {
        const apart = Math.max(Math.abs(spot.x - other.x), Math.abs(spot.y - other.y))
        expect(apart).toBeGreaterThanOrEqual(Math.min(spot.size, other.size))
      }
      taken.push(spot)
    }
  })

  it('gives up where the words fill the sheet', () => {
    expect(roomBeside(word, [{ x: 0, y: 1150, width: 1920, size: 1400 }], [], sheet)).toBeNull()
  })
})
