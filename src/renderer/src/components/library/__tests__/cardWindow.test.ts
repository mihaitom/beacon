import { expect, it } from 'vitest'
import { cardWindow } from '../cardWindow'

const GAP = 20

it.each([
  ['at the start', 0],
  ['in the middle', 90_000],
  ['at the end', 201_000],
  ['far past the end', 900_000],
  ['before the shelf comes into view', -5_000],
])('keeps the shelf as long as all its cards, %s', (_, from) => {
  const [count, perLine, pitch] = [2257, 2, 180]
  const lines = Math.ceil(count / perLine)
  const { first, end, before, after } = cardWindow(count, perLine, pitch, from, 900)
  expect(end).toBeGreaterThan(first)
  expect(first % perLine).toBe(0)
  expect(end - first).toBeLessThan(60)
  // Room, cards and the gaps between them add up to the whole.
  const drawn = Math.ceil((end - first) / perLine) * pitch - GAP
  const parts = [before, drawn, after].filter((size) => size > 0)
  expect(parts.reduce((sum, size) => sum + size, 0) + (parts.length - 1) * GAP).toBe(
    lines * pitch - GAP,
  )
})

it('draws everything in view', () => {
  const { first, end } = cardWindow(1000, 5, 200, 10_000, 800)
  expect(first).toBeLessThanOrEqual((10_000 / 200) * 5)
  expect(end).toBeGreaterThanOrEqual((10_800 / 200) * 5)
})
