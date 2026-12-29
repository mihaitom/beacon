// Shapes followed along their middle, and a row put together for the pen.
import { describe, expect, it } from 'vitest'
import { centreLines, writtenRow } from '../lyricStrokes'

const EM = 60
const SIZE = 100
const shape = (inside: (x: number, y: number) => boolean) => {
  const mask = new Uint8Array(SIZE * SIZE)
  for (let y = 1; y < SIZE - 1; y++) {
    for (let x = 1; x < SIZE - 1; x++) if (inside(x, y)) mask[y * SIZE + x] = 1
  }
  return centreLines(mask, SIZE, SIZE, EM)
}
const bar = (at: number) => Math.abs(at - 50) <= 3
const length = (line: [number, number][]) =>
  line.reduce(
    (sum, [x, y], i) => (i ? sum + Math.hypot(x - line[i - 1]![0], y - line[i - 1]![1]) : 0),
    0,
  )

describe('centreLines', () => {
  it('finds the middle of a bar', () => {
    const lines = shape((x, y) => bar(y) && x > 20 && x < 80)
    expect(lines).toHaveLength(1)
    for (const [, y] of lines[0]!) expect(Math.abs(y - 50)).toBeLessThanOrEqual(1)
    expect(length(lines[0]!)).toBeGreaterThan(45)
  })

  it('goes round a ring and closes it', () => {
    const lines = shape((x, y) => Math.abs(Math.hypot(x - 50, y - 50) - 25) <= 3)
    expect(lines).toHaveLength(1)
    const [first, last] = [lines[0]![0]!, lines[0]!.at(-1)!]
    expect(Math.hypot(first[0] - last[0], first[1] - last[1])).toBeLessThan(4)
    expect(length(lines[0]!)).toBeGreaterThan(130)
  })

  it('goes straight on where two bars cross', () => {
    const lines = shape((x, y) => (bar(x) && y > 15 && y < 85) || (bar(y) && x > 15 && x < 85))
    // Both bars whole, however the second is split at the crossing.
    expect(Math.max(...lines.map(length))).toBeGreaterThan(55)
    expect(lines.reduce((sum, line) => sum + length(line), 0)).toBeGreaterThan(110)
  })

  it('keeps a dot', () => {
    const [dot] = shape((x, y) => Math.hypot(x - 30, y - 40) <= 4)
    for (const [x, y] of dot!) expect(Math.hypot(x - 30, y - 40)).toBeLessThan(4)
  })

  it('does not take a comma for one', () => {
    const [comma] = shape((x, y) => Math.abs(x - 30) <= 1 && Math.abs(y - 40) <= 4)
    const heights = comma!.map(([, y]) => y)
    expect(Math.max(...heights) - Math.min(...heights)).toBeGreaterThan(4)
  })
})

describe('writtenRow', () => {
  it('has the pen move on all the time and lift after each stroke', () => {
    const points = writtenRow([
      [0, 0, 1, 0, 2, 0],
      [3, 0, 3, 1],
    ])
    const along = points.filter((_, i) => i % 4 === 2)
    expect(along).toEqual([...along].sort((a, b) => a - b))
    expect(along[0]).toBe(0)
    expect(along.at(-1)).toBe(1)
    expect(points.filter((_, i) => i % 4 === 3)).toEqual([0, 0.25, -1, 0, -1])
  })

  it('makes nothing of a row without strokes', () => {
    expect(writtenRow([])).toEqual([])
  })
})
