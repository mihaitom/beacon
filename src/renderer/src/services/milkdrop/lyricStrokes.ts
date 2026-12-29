import '@fontsource/dancing-script/latin-400.css'
import '@fontsource/dancing-script/latin-ext-400.css'
import '@fontsource/dancing-script/vietnamese-400.css'
import { appFace, type Face } from './lyricLayer'

/** Letters as the lines a pen would write them with, for a preset that draws
 * the lyrics with its light (see lyricPicture.ts). No font comes as lines:
 * each letter is drawn once, thinned to its middle and followed. */

/** A line of points, x and y in turn, in ems from the letter's middle. */
export type Stroke = number[]

/** A line of lyrics to write. */
export interface WrittenLine {
  /** Tells this line from the others. */
  id: number
  /** Four numbers a point: x and y from the middle, in widths of the
   * picture; how far along its row the pen gets there, 0 to 1; and how
   * free it is to stray there, from 0 at a stroke's ends to 1, or -1 where
   * the pen lifts. */
  points: Float32Array
  /** For each row the number of the first point past it. */
  rows: number[]
  /** One em, in widths of the picture. */
  size: number
  /** Seconds to write it in; all rows at once. */
  takes: number
}

// The size letters are drawn at to be followed, in pixels: the eye of a
// small e has to stay open.
const EM = 96
const STEP = 0.07
/** A part no bigger than this is a dot, not a line. */
const DOT = 0.2
// Branches thinning leaves at corners are shorter than this.
const SPUR = 0.1

const AROUND = [
  [0, -1],
  [1, -1],
  [1, 0],
  [1, 1],
  [0, 1],
  [-1, 1],
  [-1, 0],
  [-1, -1],
] as const

/** Takes the round parts no bigger than `most` out of the mask, and
 * tells their middles. */
function takeDots(
  mask: Uint8Array,
  width: number,
  height: number,
  most: number,
): [number, number][] {
  const seen = new Uint8Array(mask.length)
  const dots: [number, number][] = []
  for (let start = 0; start < mask.length; start++) {
    if (!mask[start] || seen[start]) continue
    const part = [start]
    seen[start] = 1
    let [left, right, top, bottom] = [width, 0, height, 0]
    for (let i = 0; i < part.length; i++) {
      const x = part[i]! % width
      const y = Math.floor(part[i]! / width)
      left = Math.min(left, x)
      right = Math.max(right, x)
      top = Math.min(top, y)
      bottom = Math.max(bottom, y)
      for (const [dx, dy] of AROUND) {
        const at = (y + dy) * width + x + dx
        if (mask[at] && !seen[at]) {
          seen[at] = 1
          part.push(at)
        }
      }
    }
    const wide = right - left + 1
    const high = bottom - top + 1
    // A comma is as small, but not round.
    if (Math.max(wide, high) > Math.min(most, Math.min(wide, high) * 1.4)) continue
    for (const at of part) mask[at] = 0
    dots.push([(left + right) / 2, (top + bottom) / 2])
  }
  return dots
}

/** Zhang and Suen's thinning: takes pixels off the edges for as long as that
 * tears nothing apart. The mask's outermost pixels have to be empty. */
function thin(mask: Uint8Array, width: number): void {
  const [n0, n1, n2, n3, n4, n5, n6, n7] = AROUND.map(([dx, dy]) => dy * width + dx)
  let left: number[] = []
  for (let at = 0; at < mask.length; at++) if (mask[at]) left.push(at)
  for (let changed = true; changed;) {
    changed = false
    for (const second of [false, true]) {
      const off: number[] = []
      for (const at of left) {
        const up = mask[at + n0!]!
        const b = mask[at + n1!]!
        const right = mask[at + n2!]!
        const d = mask[at + n3!]!
        const down = mask[at + n4!]!
        const f = mask[at + n5!]!
        const side = mask[at + n6!]!
        const h = mask[at + n7!]!
        const count = up + b + right + d + down + f + side + h
        if (count < 2 || count > 6) continue
        // How often it goes from outside to inside on the way round.
        const edges =
          (1 - up) * b +
          (1 - b) * right +
          (1 - right) * d +
          (1 - d) * down +
          (1 - down) * f +
          (1 - f) * side +
          (1 - side) * h +
          (1 - h) * up
        if (edges !== 1) continue
        if (second ? up && side && (right || down) : right && down && (up || side)) continue
        off.push(at)
      }
      for (const at of off) mask[at] = 0
      if (off.length) {
        changed = true
        left = left.filter((at) => mask[at])
      }
    }
  }
}

/** Follows the thinned lines, straight on where they cross. */
function follow(mask: Uint8Array, width: number, spur: number): [number, number][][] {
  const seen = new Uint8Array(mask.length)
  const ring = AROUND.map(([dx, dy]) => dy * width + dx)
  const pixels: number[] = []
  mask.forEach((value, at) => value && pixels.push(at))
  const degree = (at: number) => ring.filter((step) => mask[at + step]).length
  const place = (at: number): [number, number] => [at % width, Math.floor(at / width)]
  const lines: [number, number][][] = []
  const walk = (start: number, from: number | undefined) => {
    const path = from === undefined ? [start] : [from, start]
    seen[start] = 1
    for (;;) {
      const at = path[path.length - 1]!
      const [x, y] = place(at)
      const [bx, by] = place(path[Math.max(0, path.length - 5)]!)
      let best: number | undefined
      let straightest = -Infinity
      AROUND.forEach(([dx, dy], i) => {
        const next = at + ring[i]!
        if (!mask[next] || seen[next]) return
        const straight = (dx * (x - bx) + dy * (y - by)) / Math.hypot(dx, dy)
        if (straight > straightest) {
          straightest = straight
          best = next
        }
      })
      if (best === undefined) break
      seen[best] = 1
      path.push(best)
    }
    // Up to the line it ran into, or round to its own start.
    const last = path[path.length - 1]!
    const near = path.slice(-3)
    const joins = ring.map((step) => last + step).filter((at) => seen[at] && !near.includes(at))
    if (joins.length) path.push(joins.includes(path[0]!) ? path[0]! : joins[0]!)
    if ((joins.length || from !== undefined) && path.length < spur) return
    if (path.length > 1) lines.push(path.map(place))
  }
  for (const at of pixels) if (!seen[at] && degree(at) === 1) walk(at, undefined)
  // What branches off lines already followed, then closed rings.
  for (let found = true; found;) {
    found = false
    for (const at of pixels) {
      if (seen[at]) continue
      const from = ring.map((step) => at + step).find((next) => seen[next])
      if (from === undefined) continue
      walk(at, from)
      found = true
    }
    const rest = found ? undefined : pixels.find((at) => !seen[at])
    if (rest !== undefined) {
      walk(rest, undefined)
      found = true
    }
  }
  return lines
}

/** Without the pixels' steps, and with points evenly `step` apart. */
function smooth(line: [number, number][], step: number): [number, number][] {
  let points = line
  for (let round = 0; round < 3; round++) {
    points = points.map((point, i) => {
      const a = points[i - 1]
      const b = points[i + 1]
      if (!a || !b) return point
      return [(a[0] + 2 * point[0] + b[0]) / 4, (a[1] + 2 * point[1] + b[1]) / 4]
    })
  }
  const even = [points[0]!]
  let since = 0
  for (let i = 1; i < points.length; i++) {
    since += Math.hypot(points[i]![0] - points[i - 1]![0], points[i]![1] - points[i - 1]![1])
    if (since >= step || i === points.length - 1) {
      even.push(points[i]!)
      since = 0
    }
  }
  return even
}

/** The lines through the middle of a shape, in pixels, from left to right.
 * `mask` is 1 inside it and used up; its outermost pixels have to be 0. */
export function centreLines(
  mask: Uint8Array,
  width: number,
  height: number,
  em: number,
): [number, number][][] {
  const dots = takeDots(mask, width, height, DOT * em).map(([x, y]) =>
    Array.from({ length: 7 }, (_, i): [number, number] => {
      const angle = (i / 6) * 2 * Math.PI
      return [x + 0.03 * em * Math.cos(angle), y + 0.03 * em * Math.sin(angle)]
    }),
  )
  thin(mask, width)
  const lines = follow(mask, width, SPUR * em).map((line) => smooth(line, STEP * em))
  const left = (line: [number, number][]) => Math.min(...line.map(([x]) => x))
  return [...lines, ...dots].sort((a, b) => left(a) - left(b))
}

// A joined hand, so a word is one thread.
const HAND: Face = { weight: 400, family: "'Dancing Script'" }
const HAND_KNOWS = /^[\p{Script=Latin}\p{Script=Common}\p{Script=Inherited}]*$/u

/** What a line is written in: the joined hand, or the app's font for a
 * script that has no such letters and until it has loaded. */
export function writingFace(text: string): Face & { joined: boolean } {
  const font = `${HAND.weight} ${EM}px ${HAND.family}`
  if (HAND_KNOWS.test(text) && document.fonts) {
    if (document.fonts.check(font, text)) return { ...HAND, joined: true }
    document.fonts.load(font, text).catch(() => {})
  }
  return { ...appFace(), weight: 400, joined: false }
}

// The same few words come again and again.
const known = new Map<string, Stroke[]>()
const MOST_KNOWN = 2000

const keyOf = (text: string, { weight, family }: Face) => `${weight} ${family}\n${text}`

/** A letter's or joined word's strokes. */
export function strokesOf(text: string, face: Face): Stroke[] {
  const key = keyOf(text, face)
  const before = known.get(key)
  if (before) return before
  const canvas = document.createElement('canvas')
  let context = canvas.getContext('2d', { willReadFrequently: true })
  if (!context) return []
  const font = `${face.weight} ${EM}px ${face.family}`
  context.font = font
  const width = Math.ceil(context.measureText(text).width + EM)
  const height = Math.ceil(EM * 2.4)
  canvas.width = width
  canvas.height = height
  context = canvas.getContext('2d')!
  context.font = font
  context.textAlign = 'center'
  context.textBaseline = 'middle'
  context.fillText(text, width / 2, height / 2)
  const { data } = context.getImageData(0, 0, width, height)
  const mask = new Uint8Array(width * height)
  for (let y = 1; y < height - 1; y++) {
    for (let x = 1; x < width - 1; x++) {
      mask[y * width + x] = data[(y * width + x) * 4 + 3]! > 150 ? 1 : 0
    }
  }
  const strokes = centreLines(mask, width, height, EM).map((line) =>
    line.flatMap(([x, y]) => [(x + 0.5 - width / 2) / EM, (y + 0.5 - height / 2) / EM]),
  )
  if (known.size >= MOST_KNOWN) known.clear()
  known.set(key, strokes)
  return strokes
}

/** Works out one word of a line still to come, so that not all of them are
 * left for the frame it comes in. */
export function prepareStrokes(text: string): void {
  const face = writingFace(text)
  if (!face.joined) return
  const next = text.split(/\s+/).find((word) => word && !known.has(keyOf(word, face)))
  if (next) strokesOf(next, face)
}

/** Points from a stroke's end to where the pen may stray in full. */
const FREE_AFTER = 4

/** One row's strokes as `points` of a WrittenLine. */
export function writtenRow(strokes: Stroke[]): number[] {
  const points: number[] = []
  let along = 0
  let [px, py] = [strokes[0]?.[0] ?? 0, strokes[0]?.[1] ?? 0]
  for (const stroke of strokes) {
    for (let i = 0; i < stroke.length; i += 2) {
      const x = stroke[i]!
      const y = stroke[i + 1]!
      // Between strokes the pen is quicker.
      along += Math.hypot(x - px, y - py) * (i === 0 ? 0.4 : 1)
      const last = i + 2 >= stroke.length
      const toEnd = Math.min(i, stroke.length - 2 - i) / 2
      points.push(x, y, along, last ? -1 : Math.min(1, toEnd / FREE_AFTER))
      px = x
      py = y
    }
  }
  for (let i = 2; i < points.length; i += 4) points[i]! /= along || 1
  return points
}
