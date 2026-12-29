// Where a line of lyrics finds room in the Fractal Zoom.
import { describe, expect, it } from 'vitest'
import { busyMap, findPlace, type Area, type BusyMap, type Place } from '../lyricPlace'

const WIDTH = 96
const HEIGHT = 54
const ASPECT = 16 / 9

/** Busy wherever `where` says so, in shares of the picture. */
function mapOf(where: (x: number, y: number) => boolean): BusyMap {
  const busy = new Float32Array(WIDTH * HEIGHT)
  for (let i = 0; i < busy.length; i++) {
    busy[i] = where((i % WIDTH) / WIDTH, Math.floor(i / WIDTH) / HEIGHT) ? 1 : 0
  }
  return { width: WIDTH, height: HEIGHT, busy }
}

/** The turned words' corners, in shares of the picture. */
function corners({ x, y, turn }: Place, width: number, height: number, aspect: number) {
  return [-0.5, 0.5].flatMap((i) =>
    [-0.5, 0.5].map((j) => ({
      x: (x + i * width * Math.cos(turn) - j * height * Math.sin(turn)) / Math.max(1, aspect) + 0.5,
      y:
        (y + i * width * Math.sin(turn) + j * height * Math.cos(turn)) / Math.max(1, 1 / aspect) +
        0.5,
    })),
  )
}

const many = (find: () => Place) => Array.from({ length: 30 }, find)

describe('findPlace', () => {
  const room = { aspect: ASPECT, map: null, covered: [] as Area[], last: null }

  it('keeps the whole line in the picture, upright ones too', () => {
    for (const aspect of [ASPECT, 9 / 19]) {
      for (const [width, height] of [
        [0.9, 0.3],
        [0.3, 0.09],
      ] as const) {
        for (const place of many(() => findPlace(width, height, { ...room, aspect }))) {
          for (const corner of corners(place, width, height, aspect)) {
            expect(corner.x).toBeGreaterThan(0)
            expect(corner.x).toBeLessThan(1)
            expect(corner.y).toBeGreaterThan(0)
            expect(corner.y).toBeLessThan(1)
          }
        }
      }
    }
  })

  it('goes where the fractal is not', () => {
    const map = mapOf((x) => x > 0.5)
    for (const { x } of many(() => findPlace(0.6, 0.2, { ...room, map }))) {
      expect(x).toBeLessThan(0)
    }
  })

  it('stays clear of what lies over the picture, even over the fractal', () => {
    const title = { left: 0, top: 0.6, right: 0.5, bottom: 1 }
    const map = mapOf((x, y) => x > 0.5 || y < 0.6)
    for (const place of many(() => findPlace(0.5, 0.15, { ...room, map, covered: [title] }))) {
      for (const { x, y } of corners(place, 0.5, 0.15, ASPECT)) {
        expect(x < title.right && y > title.top).toBe(false)
      }
    }
  })

  const last = { x: 0.4, y: -0.2, turn: 0.05, width: 0.5, height: 0.15 }
  const moved = ({ x, y }: Place) => Math.hypot(x - last.x, y - last.y)

  it('stays about where the last line stands, whose letters are not in its way', () => {
    // As the picture shows it: calm but for those letters.
    const map = mapOf(
      (x, y) =>
        Math.abs((x - 0.5) * ASPECT - last.x) < last.width / 2 &&
        Math.abs(y - 0.5 - last.y) < last.height / 2,
    )
    for (const place of many(() => findPlace(0.4, 0.15, { ...room, map, last }))) {
      expect(moved(place)).toBeLessThan(0.15)
    }
  })

  it('moves on once the fractal grows into there', () => {
    // Between the middle and the line: the zoom takes it there next.
    const map = mapOf((x, y) => x > 0.5 && y < 0.5)
    for (const place of many(() => findPlace(0.4, 0.15, { ...room, map, last }))) {
      expect(moved(place)).toBeGreaterThan(0.2)
    }
  })
})

describe('busyMap', () => {
  it('tells fine detail from a wide band of colour', () => {
    const rgba = new Uint8ClampedArray(32 * 4 * 4)
    for (let i = 0; i < 32 * 4; i++) {
      const x = i % 32
      // A slope on the left, stripes on the right.
      rgba[i * 4] = x < 16 ? x * 8 : x % 2 ? 200 : 40
    }
    const { busy } = busyMap(rgba, 32, 4)
    expect(Math.max(...busy.slice(0, 15))).toBe(0)
    expect(Math.min(...busy.slice(17, 31))).toBe(1)
  })
})
