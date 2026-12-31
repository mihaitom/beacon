// Which words stand out, which get a drawing and where that finds room. The
// lettering itself is covered by lyricPicture.browser.test.ts.
import { describe, expect, it } from 'vitest'
import { drawingFor, songDrawings } from '../lyricDrawings'
import { Kind, roomBeside, weighed, place, burstRound, marksOf, logoSheet } from '../lyricLettering'
import { writtenBy } from '../lyricWords'

describe('drawingFor', () => {
  it('knows a word in any of the languages, however it is written', () => {
    const heart = drawingFor('love')
    expect(heart).not.toBeNull()
    for (const word of ['LOVE,', 'Liebe', 'l’amour', "love's", 'corazón', 'cœur', '"cuore"']) {
      expect(drawingFor(word), word).toBe(heart)
    }
  })

  it('draws nothing for a word that only contains one', () => {
    for (const word of [
      'glove',
      'start',
      'carpet',
      'the',
      '...',
      'main',
      'die',
      'war',
      'hell',
      'hat',
      'fast',
      'rap',
      // "been" and "your name is" far more often than summer and flames.
      'été',
      'llamas',
    ]) {
      expect(drawingFor(word), word).toBeNull()
    }
  })
})

describe('songDrawings', () => {
  const drawnIn = (...texts: string[]) =>
    songDrawings(texts.map((text, time) => ({ time, text }))).map((drawings) => drawings.size)

  it('leaves the line after a drawing without one, across a break too', () => {
    expect(drawnIn('my love', 'the moon', 'the moon')).toEqual([1, 0, 1])
    expect(drawnIn('my love', '', 'the moon')).toEqual([1, 0, 0])
  })

  it('does not draw a word again each time it is sung', () => {
    const drawn = drawnIn(...Array.from({ length: 12 }, () => 'all my love'))
    expect(drawn.reduce((sum, size) => sum + size, 0)).toBe(2)
  })

  it('does not crowd a line', () => {
    expect(drawnIn('love and fire and rain and stars')).toEqual([2])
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
  const word = { x: 800, y: 600, width: 300, size: 120, up: 90, down: 20 }

  it('keeps a drawing off the words, the other drawings and the edge', () => {
    const words = [word, { x: 300, y: 600, width: 450, size: 120, up: 90, down: 20 }]
    const taken: { x: number; y: number; size: number }[] = []
    for (let i = 0; i < 3; i++) {
      const spot = roomBeside(word, words, taken, sheet)!
      expect(spot).not.toBeNull()
      expect(Math.min(spot.x, spot.y)).toBeGreaterThan(0)
      expect(spot.x + spot.size).toBeLessThan(sheet.width)
      expect(spot.y + spot.size).toBeLessThan(sheet.height)
      for (const { x, y, width, up } of words) {
        const clear =
          spot.x >= x + width ||
          spot.x + spot.size <= x ||
          spot.y >= y ||
          spot.y + spot.size <= y - up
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
    expect(
      roomBeside(word, [{ x: 0, y: 1150, width: 1920, size: 1400, up: 1100, down: 50 }], [], sheet),
    ).toBeNull()
  })
})

// Stands in for a canvas: every pen writes 0.6 wide and 0.8 high.
const context = {
  font: '',
  measureText(text: string) {
    const size = parseFloat(this.font)
    return {
      width: text.length * size * 0.6,
      actualBoundingBoxAscent: size * 0.8,
      actualBoundingBoxDescent: 0,
    } as TextMetrics
  },
}

describe('marksOf', () => {
  it('writes each word when the lyrics say it is sung, whatever the beat', () => {
    const sung = [
      { from: 0, time: 0.4 },
      { from: 3, time: 2.2 },
    ]
    const line = { text: 'oh no', after: 6, beats: [0, 0.5, 1], sung }
    const marks = marksOf(context, line, { width: 1920, height: 1200 }, () => 0.9)
    expect(marks.slice(0, 2).map(({ start }) => start)).toEqual([0.4, 2.2])
  })

  const sheet = { width: 1920, height: 1200 }

  it('does not hurry a long line that nothing follows', () => {
    const sung = [
      { from: 0, time: 0 },
      { from: 3, time: 7 },
      { from: 6, time: 8.5 },
    ]
    const marks = marksOf(context, { text: 'oh no yes', sung }, sheet, () => 0.9)
    expect(marks.slice(0, 3).map(({ start }) => start)).toEqual([0, 7, 8.5])
  })

  it('colours the chosen word and leaves out an underline or a burst', () => {
    // Low rolls would underline a word, or let it burst, in any other line.
    const kinds = (coloured: number | null) =>
      marksOf(
        context,
        { text: 'walking down to nowhere', look: { drawings: new Set(), coloured, take: 0 } },
        sheet,
        () => 0.1,
      ).map((mark) => mark.kind)
    expect(kinds(null).length).toBeGreaterThan(4)
    const marks = kinds(1)
    expect(marks).toHaveLength(4)
    expect(marks.indexOf(Kind.Coloured)).toBe(1)
    expect(marks.lastIndexOf(Kind.Coloured)).toBe(1)
  })

  // The rolls for an underline, and for a burst.
  it.each([0.1, 0.4])('is done with everything before the next line comes (%s)', (roll) => {
    for (const after of [0.8, 1.2, 2]) {
      const line = { text: 'nobody ever told me about EVERYWHERE', after }
      const marks = marksOf(context, line, sheet, () => roll)
      expect(marks.length).toBeGreaterThan(6)
      for (const { start, takes } of marks) {
        expect(start).toBeGreaterThanOrEqual(0)
        expect(start + takes).toBeLessThanOrEqual(writtenBy(after) + 1e-6)
      }
    }
  })
})

describe('logoSheet', () => {
  it('draws faster where the singing starts soon', () => {
    const sheet = { width: 1920, height: 1200 }
    const done = (after?: number) => {
      const line = { text: 'Nothing', after }
      const { drawn, marks } = logoSheet(
        context,
        line,
        { width: 637, height: 298 },
        sheet,
        () => 0.5,
      )
      return Math.max(...[...drawn, ...marks].map(({ start, takes }) => start + takes))
    }
    expect(done(4)).toBeLessThanOrEqual(2.4)
    expect(done(4)).toBeLessThan(done())
    expect(done(20)).toBe(done())
  })
})

describe('place', () => {
  it.each([0.05, 0.3, 0.5, 0.7, 0.95])('keeps the row below clear of an underline (%s)', (seed) => {
    // Rolls that swing round the seed: slants and lifts of either sign.
    let roll = seed
    const random = () => (roll = (roll * 7.3 + 0.17) % 1)
    const words = ['all', 'my', 'BROTHERS', 'carried', 'some', 'with', 'them', 'going', 'home'].map(
      (text) => ({
        text,
        weight: text === 'BROTHERS' ? ('big' as const) : ('plain' as const),
        underlined: text === 'BROTHERS',
      }),
    )
    const placed = place(context, words, { width: 1920, height: 1200 }, random)
    const star = placed[2]!
    const lowest = star.y + star.size * 0.24 + Math.max(0, Math.sin(star.turn) * star.width)
    const below = placed.slice(3).filter((word) => word.y > star.y + star.size * 0.6)
    expect(below.length).toBeGreaterThan(0)
    for (const word of below) {
      const highest = word.y - word.up - Math.max(0, -Math.sin(word.turn) * word.width)
      expect(highest).toBeGreaterThan(lowest)
    }
  })
})

describe('burstRound', () => {
  const word = { x: 400, y: 300, width: 200, up: 80, down: 0, size: 100 }
  const middle = [500, 260] as const

  it('points away from the word on all sides', () => {
    const dashes = burstRound(word, [], () => 0.5)
    const off = ([x, y]: [number, number]) => Math.hypot(x - middle[0], y - middle[1])
    for (const { from, to } of dashes) expect(off(to)).toBeGreaterThan(off(from))
    for (const side of [-1, 1]) {
      expect(dashes.some(({ from }) => (from[0] - middle[0]) * side > 100)).toBe(true)
      expect(dashes.some(({ from }) => (from[1] - middle[1]) * side > 40)).toBe(true)
    }
  })

  it('leaves out what would land on another word', () => {
    const next = { ...word, x: 620 }
    const dashes = burstRound(word, [next], () => 0.5)
    expect(dashes.length).toBeGreaterThan(10)
    for (const { from, to } of dashes) {
      for (const [x, y] of [from, to]) {
        expect(x > 620 && x < 820 && y > 220 && y < 300).toBe(false)
      }
    }
  })
})
