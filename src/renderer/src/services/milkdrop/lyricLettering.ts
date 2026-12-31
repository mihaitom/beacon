import type { LogoDrawing } from './lyricLogo'
import '@fontsource/permanent-marker/latin-400.css'
import '@fontsource/rock-salt/latin-400.css'
import '@fontsource/covered-by-your-grace/latin-400.css'
import '@fontsource/covered-by-your-grace/latin-ext-400.css'
import '@fontsource/nothing-you-could-do/latin-400.css'
import { drawingFor, type Strokes } from './lyricDrawings'
import { appFace } from './lyricLayer'
import type { LineLook } from './lyricLooks'
import type { SungFrom } from '@/services/lyrics/parseLrc'
import { lettersOnly, sungBy, sungTimes, wordTimes, wordsOf, writtenBy } from './lyricWords'

/** A line of lyrics lettered by hand, for a preset that writes it word by
 * word (Ink & Paper, see lyricPicture.ts): every word in a pen, a size and
 * at an angle of its own, the ones that matter large, one now and then
 * underlined, in colour or landing with a burst, and drawings of what is sung
 * beside them (lyricDrawings.ts).
 *
 * The whole line is one picture from the start. Red is the ink; green says
 * which mark (a word or a scribble) a spot belongs to, blue how far along
 * that mark the pen gets there. With the marks' times the shader then knows
 * for each spot whether it has been written yet. */

export const MOST_MARKS = 96
export const enum Kind {
  Pen,
  Brush,
  Scribble,
  /** Shoots outwards and is gone. */
  Burst,
  /** A brushed word in the accent colour. */
  Coloured,
}

interface Pen {
  family: string
  /** What brings the pens to about the same height. */
  size: number
}

const MARKER: Pen = { family: "'Permanent Marker'", size: 1 }
const SALT: Pen = { family: "'Rock Salt'", size: 0.8 }
const GRACE: Pen = { family: "'Covered By Your Grace'", size: 1.3 }
const THIN: Pen = { family: "'Nothing You Could Do'", size: 1 }
const PENS = [MARKER, SALT, GRACE, THIN]

type Weight = 'small' | 'plain' | 'big'
const SIZES: Record<Weight, number> = { small: 0.72, plain: 1, big: 1.6 }

export interface Word {
  text: string
  weight: Weight
  /** Begins a row of its own. */
  fresh?: boolean
  underlined?: boolean
  coloured?: boolean
}

let loading: Promise<unknown> | null = null
let loaded = false

/** Whether the pens are there yet; asks for them if not. */
export function pensReady(): boolean {
  loading ??= Promise.all([
    ...PENS.map(({ family }) => document.fonts?.load(`100px ${family}`)),
    // Its further letters are a file of their own.
    document.fonts?.load(`100px ${GRACE.family}`, 'ł'),
  ])
    .catch((error) => console.error('[milkdrop] Could not load the lettering fonts:', error))
    .finally(() => (loaded = true))
  return loaded
}

/** The same numbers each time for the same text: a chorus looks the same
 * when it comes back. A line sung again right away gets others, by its take. */
function dice(text: string): () => number {
  let state = 2166136261
  for (let i = 0; i < text.length; i++) state = Math.imul(state ^ text.charCodeAt(i), 16777619)
  return () => {
    state = (state + 0x6d2b79f5) | 0
    let t = Math.imul(state ^ (state >>> 15), 1 | state)
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** Which words stand out: those of the song's title first, then long ones
 * and the last, where the rhyme is. Short ones step back. */
export function weighed(words: string[], title = '', random: () => number = () => 0): Word[] {
  const named = new Set(
    title
      .split(/\s+/)
      .map(lettersOnly)
      .filter((word) => word.length > 2),
  )
  const plain = words.map(lettersOnly)
  const longest = Math.max(1, ...plain.map((word) => word.length))
  const ranked = plain
    .map((word, i) => ({
      i,
      score:
        (named.has(word) ? 2 : 0) +
        word.length / longest +
        (i === words.length - 1 ? 0.3 : 0) +
        random() * 0.3,
    }))
    .sort((a, b) => b.score - a.score)
  const big = new Set(ranked.slice(0, Math.max(1, Math.round(words.length / 5))).map(({ i }) => i))
  return words.map((text, i) => ({
    text,
    weight: big.has(i) ? 'big' : plain[i]!.length <= 3 ? 'small' : 'plain',
  }))
}

interface Placed extends Word {
  font: string
  size: number
  width: number
  /** How far its ink reaches over and under the line it stands on. */
  up: number
  down: number
  x: number
  y: number
  turn: number
}

const pick = <T>(from: T[], random: () => number): T => from[Math.floor(random() * from.length)]!

const MOST_ROWS = 4
const MOST_SCALE = 1.7

// Of an underline, in sizes of its word: how far under the line the word
// stands on, how thick, and how far it strays. Pens that write below that line
// cross it, which looks right for one drawn by hand.
const UNDERLINE = 0.2
const UNDERLINE_WIDTH = 0.045
const UNDERLINE_WOBBLE = 0.05

/** The words in rows round the middle of the sheet, as large as they fit. */
export function place(
  context: Pick<CanvasRenderingContext2D, 'font' | 'measureText'>,
  words: Word[],
  { width, height }: { width: number; height: number },
  random: () => number,
): Placed[] {
  const app = appFace()
  const chosen = words.map(({ text, weight, fresh, underlined, coloured }) => {
    const pen = pick(
      weight === 'big'
        ? [MARKER, MARKER, SALT]
        : weight === 'small'
          ? [GRACE, THIN]
          : [GRACE, GRACE, SALT, THIN],
      random,
    )
    const loud = weight === 'big' || random() < 0.35
    return {
      weight,
      fresh,
      underlined,
      coloured,
      text: loud ? text.toLocaleUpperCase() : text,
      size: pen.size * SIZES[weight],
      // The only pen that has letters like ł or ő.
      family: `${pen.family}, ${GRACE.family}, ${app.family}`,
      turn: (random() - 0.5) * 0.13,
      lift: (random() - 0.5) * 0.22,
    }
  })
  const shifts = Array.from({ length: words.length }, () => random() - 0.5)
  const em = width * 0.058
  for (let scale = MOST_SCALE; ; scale *= 0.92) {
    const gap = em * scale * 0.32
    interface Row {
      words: Placed[]
      width: number
      up: number
      down: number
      /** How far up the corners of its slanted words come. */
      corner: number
      /** How far down an underline comes; 0 without one. */
      under: number
    }
    const rows: Row[] = []
    for (const { family, lift, ...word } of chosen) {
      const size = word.size * em * scale
      const font = `${size}px ${family}`
      context.font = font
      // Measured: the pens differ a lot in how tall they write.
      const ink = context.measureText(word.text)
      const wide = ink.width
      const y = lift * size * 0.5
      const up = ink.actualBoundingBoxAscent
      const down = Math.max(0, ink.actualBoundingBoxDescent)
      const placed = { ...word, font, size, width: wide, up, down, x: 0, y }
      const slant = Math.sin(word.turn) * wide
      const corner = up - y + Math.max(0, -slant)
      const under = word.underlined
        ? y +
          size * UNDERLINE +
          (size * (UNDERLINE_WIDTH + UNDERLINE_WOBBLE)) / 2 +
          Math.max(0, slant)
        : 0
      const row = rows[rows.length - 1]
      if (row && !word.fresh && row.width + gap + wide <= width * 0.78) {
        placed.x = row.width + gap
        row.width = placed.x + wide
        row.up = Math.max(row.up, up - y)
        row.down = Math.max(row.down, down + y)
        row.corner = Math.max(row.corner, corner)
        row.under = Math.max(row.under, under)
        row.words.push(placed)
      } else {
        rows.push({ words: [placed], width: wide, up: up - y, down: down + y, corner, under })
      }
    }
    // A tail may reach into the next row, between its letters; an underline
    // would cross them.
    const heightOf = (row: Row, i: number) => {
      const next = rows[i + 1]
      const under = row.under && row.under + (next ? next.corner - next.up : 0)
      return row.up + Math.max(row.down * 0.6, under) + gap * 0.4
    }
    const tall = rows.reduce((sum, row, i) => sum + heightOf(row, i), 0)
    const fits =
      rows.length <= MOST_ROWS &&
      tall <= height * 0.56 &&
      rows.every((row) => row.width <= width * 0.84)
    // Nothing gets smaller than can be read; a line that long runs over.
    if (!fits && scale > 0.35) continue
    let top = height * 0.47 - tall / 2
    return rows.flatMap((row, i) => {
      const room = Math.min(width * 0.12, width * 0.9 - row.width)
      const left = (width - row.width) / 2 + shifts[i]! * Math.max(0, room)
      const base = top + row.up
      top += heightOf(row, i)
      return row.words.map((word) => ({ ...word, x: left + word.x, y: base + word.y }))
    })
  }
}

interface Mark {
  start: number
  takes: number
  kind: Kind
  /** Draws it with `style` as its paint, `wider` than the ink itself. */
  draw(context: CanvasRenderingContext2D, colour: (along: number) => string, wider: number): void
}

function wordMark(word: Placed, start: number, takes: number): Mark {
  return {
    start,
    takes,
    kind: word.coloured ? Kind.Coloured : word.weight === 'big' ? Kind.Brush : Kind.Pen,
    draw(context, colour, wider) {
      context.save()
      context.translate(word.x, word.y)
      context.rotate(word.turn)
      const paint = context.createLinearGradient(0, 0, word.width, 0)
      paint.addColorStop(0, colour(0))
      paint.addColorStop(1, colour(1))
      context.font = word.font
      context.fillStyle = paint
      context.strokeStyle = paint
      context.lineWidth = wider
      if (wider) context.strokeText(word.text, 0, 0)
      context.fillText(word.text, 0, 0)
      context.restore()
    },
  }
}

function underlineMark(word: Placed, start: number, random: () => number): Mark {
  const { width, size } = word
  const wobble = Array.from({ length: 11 }, () => (random() - 0.5) * size * UNDERLINE_WOBBLE)
  return {
    start,
    takes: 0.3,
    kind: Kind.Scribble,
    draw(context, colour, wider) {
      context.save()
      context.translate(word.x, word.y)
      context.rotate(word.turn)
      const paint = context.createLinearGradient(0, 0, width, 0)
      paint.addColorStop(0, colour(0))
      paint.addColorStop(1, colour(1))
      context.strokeStyle = paint
      context.lineCap = 'round'
      context.lineWidth = size * UNDERLINE_WIDTH + wider
      context.beginPath()
      wobble.forEach((off, i) =>
        context.lineTo((width * i) / 10, size * (UNDERLINE - 0.004 * i) + off),
      )
      context.stroke()
      context.restore()
    },
  }
}

const BURST_SECONDS = 0.5
const LAND_SECONDS = 0.12
const BURST_DASHES = 26
// Its two rings of dashes: how far off the word each begins and ends, in
// sizes of the word.
const BURST_RINGS = [
  [0.12, 0.26],
  [0.38, 0.5],
] as const

export interface Dash {
  from: [number, number]
  to: [number, number]
  /** How far out it begins and ends, 0 to 1. */
  along: [number, number]
}

/** Dashes all round a word, pointing away from it, but none on another. */
export function burstRound(word: Spread, others: Spread[], random: () => number): Dash[] {
  const { width, up, down, size } = word
  const x = word.x + width / 2
  const y = word.y + (down - up) / 2
  const across = width / 2
  const high = (up + down) / 2
  const most = BURST_RINGS[1][1]
  // Evenly spaced along the ellipse: by angle they would crowd at its ends.
  const fine = 360
  const lengths = [0]
  const spot = (angle: number, off: number): [number, number] => [
    x + Math.cos(angle) * (across + off),
    y + Math.sin(angle) * (high + off),
  ]
  for (let i = 1; i <= fine; i++) {
    const [ax, ay] = spot(((i - 1) / fine) * 2 * Math.PI, size * 0.2)
    const [bx, by] = spot((i / fine) * 2 * Math.PI, size * 0.2)
    lengths.push(lengths[i - 1]! + Math.hypot(bx - ax, by - ay))
  }
  return BURST_RINGS.flatMap(([begin, end], ring) =>
    Array.from({ length: BURST_DASHES }, (_, i): Dash => {
      const share = (i + ring / 2 + (random() - 0.5) * 0.35) / BURST_DASHES
      const wanted = (((share % 1) + 1) % 1) * lengths[fine]!
      const angle = (lengths.findIndex((length) => length >= wanted) / fine) * 2 * Math.PI
      const stray = (random() - 0.5) * 0.06
      const [ax, ay] = spot(angle, size * (begin + stray))
      // Straight away from the outline, not from the middle.
      const [nx, ny] = [Math.cos(angle) / (across || 1), Math.sin(angle) / (high || 1)]
      const reach = (size * (end - begin) * (0.7 + 0.5 * random())) / Math.hypot(nx, ny)
      return {
        from: [ax, ay],
        to: [ax + nx * reach, ay + ny * reach],
        along: [begin / most, Math.min(1, end / most)],
      }
    }),
  ).filter(({ from, to }) =>
    others.every((other) =>
      [from, to].every(
        ([px, py]) =>
          px < other.x ||
          px > other.x + other.width ||
          py < other.y - other.up ||
          py > other.y + other.down,
      ),
    ),
  )
}

function burstMark(dashes: Dash[], size: number, start: number): Mark {
  return {
    start,
    takes: BURST_SECONDS,
    kind: Kind.Burst,
    draw(context, colour, wider) {
      context.save()
      context.lineCap = 'round'
      context.lineWidth = size * 0.045 + wider
      for (const { from, to, along } of dashes) {
        const paint = context.createLinearGradient(...from, ...to)
        paint.addColorStop(0, colour(along[0]))
        paint.addColorStop(1, colour(along[1]))
        context.strokeStyle = paint
        context.beginPath()
        context.moveTo(...from)
        context.lineTo(...to)
        context.stroke()
      }
      context.restore()
    },
  }
}

// How many pieces a drawing's line is cut into, each its own shade of blue.
const PIECES = 70

/** An SVG path's strokes as points, evenly apart. */
function pointsOf(strokes: Strokes): { x: number; y: number; along: number }[][] {
  const path = document.createElementNS('http://www.w3.org/2000/svg', 'path')
  // One line for each time the pen comes down.
  const lines = strokes.flatMap((stroke) =>
    stroke.split(/(?=M)/).map((line) => {
      path.setAttribute('d', line)
      const length = path.getTotalLength()
      const steps = Math.max(2, Math.ceil(length / 6))
      return Array.from({ length: steps + 1 }, (_, i) => {
        const { x, y } = path.getPointAtLength((length * i) / steps)
        return { x, y }
      })
    }),
  )
  const count = lines.reduce((sum, line) => sum + line.length, 0)
  let drawn = 0
  return lines.map((line) => line.map((point) => ({ ...point, along: drawn++ / count })))
}

function drawingMark(
  strokes: Strokes,
  spot: { x: number; y: number; size: number },
  start: number,
  random: () => number,
): Mark {
  const turn = (random() - 0.5) * 0.3
  const lines = pointsOf(strokes)
  return {
    start,
    takes: 0.5,
    kind: Kind.Scribble,
    draw(context, colour, wider) {
      context.save()
      context.translate(spot.x + spot.size / 2, spot.y + spot.size / 2)
      context.rotate(turn)
      context.scale(spot.size / 100, spot.size / 100)
      context.lineCap = 'round'
      context.lineJoin = 'round'
      context.lineWidth = 4.5 + (wider * 100) / spot.size
      const piece = Math.max(1, Math.ceil(lines.flat().length / PIECES))
      for (const line of lines) {
        for (let i = 0; i + 1 < line.length; i += piece) {
          context.strokeStyle = colour(line[i]!.along)
          context.beginPath()
          for (const { x, y } of line.slice(i, i + piece + 1)) context.lineTo(x - 50, y - 50)
          context.stroke()
        }
      }
      context.restore()
    },
  }
}

type Spread = Pick<Placed, 'x' | 'y' | 'width' | 'up' | 'down' | 'size'>

/** Room for a drawing beside the words, near the one it belongs to; null
 * where they take up everything. */
export function roomBeside(
  word: Spread,
  words: Spread[],
  taken: { x: number; y: number; size: number }[],
  sheet: { width: number; height: number },
): { x: number; y: number; size: number } | null {
  const margin = sheet.width * 0.05
  const boxes = words.map(({ x, y, width, up, down, size }) => ({
    left: x - size * 0.1,
    right: x + width + size * 0.1,
    top: y - up - size * 0.1,
    bottom: y + down + size * 0.1,
  }))
  const row = boxes.filter((_, i) => Math.abs(words[i]!.y - word.y) < word.size * 0.4)
  const middle = word.x + word.width / 2
  for (const share of [0.2, 0.16, 0.12]) {
    const size = Math.min(sheet.width, sheet.height) * share
    const level = word.y - word.size * 0.35 - size / 2
    const spots = [
      { x: Math.max(...row.map((box) => box.right)) + size * 0.2, y: level },
      { x: Math.min(...row.map((box) => box.left)) - size * 1.2, y: level },
      { x: middle - size / 2, y: Math.min(...boxes.map((box) => box.top)) - size * 1.05 },
      { x: middle - size / 2, y: Math.max(...boxes.map((box) => box.bottom)) + size * 0.05 },
    ]
    const free = spots.find(
      ({ x, y }) =>
        x >= margin &&
        y >= margin &&
        x + size <= sheet.width - margin &&
        y + size <= sheet.height - margin &&
        taken.every(
          (other) =>
            Math.max(Math.abs(x - other.x), Math.abs(y - other.y)) > (size + other.size) / 2,
        ) &&
        boxes.every(
          (box) => x > box.right || x + size < box.left || y > box.bottom || y + size < box.top,
        ),
    )
    if (free) return { ...free, size }
  }
  return null
}

/** A mark's green in the picture: apart enough to be told from its
 * neighbours after rounding. The shader reads it back. */
export const greenOf = (mark: number) => mark * 2 + 1

const MOST_DRAWINGS = 3

export interface Line {
  text: string
  /** Seconds until the next one. */
  after?: number
  /** The beats in it, in seconds from its start. */
  beats?: number[]
  /** When its words are sung, in seconds from its start, if that is known. */
  sung?: SungFrom[]
  /** The song's title. */
  title?: string
  /** For the title itself: the artist, small beneath it. */
  by?: string
  /** Absent: draws whatever there is a drawing for. */
  look?: LineLook
  /** Drawn under the words. */
  logo?: LogoDrawing | null
}

// With room for the drawings, or an underline.
const MOST_WORDS = MOST_MARKS - MOST_DRAWINGS

export function titleWords(title: string, artist: string, random?: () => number): Word[] {
  const words = wordsOf(title)
  // All of a short one is large; a long one needs its little words little.
  const named =
    words.length <= 4
      ? words.map((text): Word => ({ text, weight: 'big' }))
      : weighed(words, '', random)
  const by = wordsOf(artist).map((text, i): Word => ({ text, weight: 'small', fresh: i === 0 }))
  return [...named, ...by]
}

/** The drawings `wanted` for these words, each where there is room for it
 * beside them and whatever else is on the sheet. */
function drawingsBeside(
  wanted: (Strokes | null)[],
  words: Spread[],
  onSheet: Spread[],
  startOf: (word: number) => number,
  size: { width: number; height: number },
  random: () => number,
): Mark[] {
  const marks: Mark[] = []
  const drawn = new Set<Strokes>()
  const taken: { x: number; y: number; size: number }[] = []
  wanted.forEach((drawing, i) => {
    if (!drawing || drawn.has(drawing) || drawn.size >= MOST_DRAWINGS) return
    const spot = roomBeside(words[i]!, onSheet, taken, size)
    if (!spot) return
    drawn.add(drawing)
    taken.push(spot)
    marks.push(drawingMark(drawing, spot, startOf(i), random))
  })
  return marks
}

// Quicker than this, what is added to a word only flickers up.
const LEAST_SECONDS = 0.15

/** `mark` hurried up, and begun sooner if need be, to be done by `end`. */
function inTime(mark: Mark, end: number): Mark {
  if (mark.start + mark.takes <= end) return mark
  const takes = Math.min(mark.takes, Math.max(end - mark.start, LEAST_SECONDS))
  return { ...mark, start: Math.max(0, end - takes), takes }
}

export function marksOf(
  context: Pick<CanvasRenderingContext2D, 'font' | 'measureText'>,
  { text, sung, after = Math.max(6, sungBy(sung)), beats, title, by, look }: Line,
  size: { width: number; height: number },
  random: () => number,
): Mark[] {
  const words = (
    by === undefined ? weighed(wordsOf(text), title, random) : titleWords(text, by, random)
  ).slice(0, MOST_WORDS)
  const written = words.map((word) => word.text)
  const times =
    (sung?.length && by === undefined && sungTimes(text, written, sung)) ||
    wordTimes(written, after, beats)
  const wanted = words.map(({ text }) => {
    const drawing = drawingFor(text)
    return drawing && look?.drawings.has(drawing) !== false ? drawing : null
  })
  const coloured = words[look?.coloured ?? -1]
  if (coloured) Object.assign(coloured, { weight: 'big', coloured: true })
  // Before they are placed, as an underline needs room under its word.
  // One thing at a time: none of it in a line with a coloured word.
  const star = coloured ? -1 : words.findIndex((word) => word.weight === 'big')
  if (star >= 0 && !wanted.some(Boolean) && random() < 0.35) words[star]!.underlined = true
  const placed = place(context, words, size, random)
  const marks = placed.map((word, i) => wordMark(word, times[i]!.start, times[i]!.takes))

  const drawings = drawingsBeside(wanted, placed, placed, (i) => times[i]!.start, size, random)
  marks.push(...drawings)
  if (words[star]?.underlined) {
    const { start, takes } = times[star]!
    marks.push(underlineMark(placed[star]!, start + takes, random))
  }
  // Or it lands with a bang, at once instead of stroke by stroke.
  if (star >= 0 && !words[star]!.underlined && !drawings.length && random() < 0.5) {
    const word = placed[star]!
    const { start } = times[star]!
    marks[star] = wordMark(word, start, LAND_SECONDS)
    const others = placed.filter((other) => other !== word)
    marks.push(burstMark(burstRound(word, others, random), word.size, start + LAND_SECONDS / 2))
  }
  return marks.map((mark) => inTime(mark, writtenBy(after))).sort((a, b) => a.start - b.start)
}

const TITLE_WORD = { every: 0.25, takes: 0.4 }
// The pen, begun as the title's last word is finished, and the brush after
// it, already under way when the pen is done.
const LOGO_MARKS = [
  { start: 0, takes: 1.3, kind: Kind.Pen },
  { start: 0.8, takes: 1, kind: Kind.Brush },
]
// Of a short intro, for drawing it all: the rest is for looking at it.
const SHARE_DRAWN = 0.5

/** The song's title with the artist's logo under it, a little askew like a
 * signature: where the logo goes, its two marks, and those of the title. */
export function logoSheet(
  context: Pick<CanvasRenderingContext2D, 'font' | 'measureText'>,
  { text, after = Infinity }: Line,
  logo: { width: number; height: number },
  { width, height }: { width: number; height: number },
  random: () => number,
) {
  const words = titleWords(text, '', random).slice(0, MOST_WORDS - LOGO_MARKS.length)
  const placed = place(context, words, { width, height: height * 0.8 }, random)
  const highest = Math.min(...placed.map(({ y, up }) => y - up))
  const lowest = Math.max(...placed.map(({ y, down }) => y + down))

  const upright = height > width
  const scale = Math.min(
    (width * (upright ? 0.62 : 0.42)) / logo.width,
    (height * 0.27) / logo.height,
  )
  const turn = (random() < 0.5 ? -1 : 1) * (0.05 + random() * 0.05)
  const wide = logo.width * scale
  const high = logo.height * scale
  // What it takes up, turned as it is.
  const across = wide * Math.cos(turn) + high * Math.abs(Math.sin(turn))
  const tall = high * Math.cos(turn) + wide * Math.abs(Math.sin(turn))
  const gap = height * 0.045
  const top = (height - (lowest - highest) - gap - tall) / 2
  const spread = placed.map((word) => ({ ...word, y: word.y - highest + top }))
  const middle = {
    x: width / 2 + (random() - 0.5) * width * 0.16,
    y: top + lowest - highest + gap + tall / 2,
  }
  const logoArea = {
    x: middle.x - across / 2,
    y: middle.y + tall / 2,
    width: across,
    up: tall,
    down: 0,
    size: 0,
  }

  const startOf = (word: number) => word * TITLE_WORD.every
  const marks = [
    ...spread.map((word, i) => wordMark(word, startOf(i), TITLE_WORD.takes)),
    ...drawingsBeside(
      words.map((word) => drawingFor(word.text)),
      spread,
      [...spread, logoArea],
      startOf,
      { width, height },
      random,
    ),
  ].sort((a, b) => a.start - b.start)
  const written = startOf(words.length - 1) + TITLE_WORD.takes
  const drawn = LOGO_MARKS.map((mark) => ({ ...mark, start: mark.start + written }))
  const natural = Math.max(...[...marks, ...drawn].map(({ start, takes }) => start + takes))
  const pace = Math.min(1, (after * SHARE_DRAWN) / natural)
  const paced = <T extends { start: number; takes: number }>(mark: T): T => ({
    ...mark,
    start: mark.start * pace,
    takes: mark.takes * pace,
  })
  return {
    spot: { ...middle, width: wide, height: high, turn },
    drawn: drawn.map(paced),
    marks: marks.map(paced),
  }
}

/** A line being lettered. A whole one takes several frames' time, so it is
 * drawn mark by mark while the one before it is still being sung. */
export class Lettering {
  readonly picture = document.createElement('canvas')
  /** Four numbers for each mark: when it starts and how long it takes, in
   * seconds from the start of the line, its kind, and a number of its own. */
  readonly marks = new Float32Array(MOST_MARKS * 4)
  private work: Generator<void, void>

  constructor(
    readonly line: Line,
    readonly size: { width: number; height: number },
  ) {
    this.work = this.draw()
  }

  /** Draws one more mark; true once there is nothing left to. */
  step(): boolean {
    return this.work.next().done === true
  }

  finish(): void {
    while (!this.step());
  }

  private *draw(): Generator<void, void> {
    const { width, height } = this.size
    this.picture.width = width
    this.picture.height = height
    const context = this.picture.getContext('2d')
    if (!context) return
    const { text, look } = this.line
    const random = dice(look?.take ? `${text}\n${look.take}` : text)
    const { logo } = this.line
    const withLogo = logo ? logoSheet(context, this.line, logo, this.size, random) : null
    const marks = withLogo?.marks ?? marksOf(context, this.line, this.size, random)
    const before = withLogo?.drawn ?? []
    for (const [i, { start, takes, kind }] of [...before, ...marks].entries()) {
      this.marks.set([start, takes, kind, random()], i * 4)
    }
    context.fillStyle = '#000'
    context.fillRect(0, 0, width, height)
    context.lineJoin = 'round'
    yield
    // Whose spot it is reaches a little past the ink, so that smoothing
    // between pixels never mixes two marks where there is any. Where two
    // overlap it is the earlier one's, or that would have a hole until the
    // later one is written: so the last goes first, under the others.
    const reach = width * 0.004
    for (let i = marks.length - 1; i >= 0; i--) {
      marks[i]!.draw(
        context,
        (along) => `rgb(0 ${greenOf(i + before.length)} ${Math.round(along * 255)})`,
        reach,
      )
      yield
    }
    if (logo && withLogo) {
      const { x, y, width: wide, height: high, turn } = withLogo.spot
      context.save()
      context.translate(x, y)
      context.rotate(turn)
      // Not smoothed, which would make up marks between two.
      context.imageSmoothingEnabled = false
      context.drawImage(logo.whose, -wide / 2, -high / 2, wide, high)
      context.imageSmoothingEnabled = true
      context.globalCompositeOperation = 'lighter'
      context.drawImage(logo.ink, -wide / 2, -high / 2, wide, high)
      context.restore()
      yield
    }
    context.globalCompositeOperation = 'lighter'
    for (const mark of marks) {
      mark.draw(context, () => '#f00', 0)
      yield
    }
  }
}
