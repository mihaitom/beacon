import type { MilkdropPreset, MilkdropVisualizer } from 'butterchurn'
import { MAX_HOLD_MS, fitRows, type Face, type LyricNow } from './lyricLayer'
import { FALL_SECONDS, drawFall, lettersOf, standing, type FallingLetter } from './lyricFall'
import {
  prepareStrokes,
  strokesOf,
  writingFace,
  writtenRow,
  type WrittenLine,
} from './lyricStrokes'
import { setTexture } from './textures'

/** The line being sung, handed to a preset of Beacon's own that works it
 * into its scene itself, instead of being drawn over it (lyricLayer.ts).
 * Such a preset reads it in its shaders as `sampler_lyrics`: red is the
 * line there now, green the one before it, on black. Over water
 * blue is the rings on it, and green comes apart (lyricFall.ts). Its
 * frame equations find the timing in `globalThis.beaconLyric`. */
export const LYRICS_SAMPLER = 'lyrics'

export interface LyricTiming {
  /** Seconds since the line came, below 0 for none. */
  here: number
  /** Seconds since the one before it ended, below 0 for none yet. */
  gone: number
  /** Whether there is singing at all, breaks between lines included: a
   * scene that makes room for the words need not close it for each. */
  singing: boolean
  /** For a preset that writes them: the line there now, and the one before. */
  line?: WrittenLine | null
  before?: WrittenLine | null
}

// A break this long is an instrumental part.
const BREAK_MS = 8000
/** The picture the words are written in, in pixels: what they are set in,
 * at most how many rows, and where those stand. */
interface Shape {
  width: number
  height: number
  size: number
  rows: number
  /** The share of the width a row may take up. */
  share: number
  /** Standing just over the water instead of in the middle. */
  low: boolean
  /** Where the water is, as a share of the height; null where there is none
   * for a sung line to fall into (lyricFall.ts). */
  water: number | null
  /** Seconds before the next line at which one lets go already, to be out of
   * the way when it comes. */
  ahead: number
  /** Handed over as strokes to write (lyricStrokes.ts), not as a picture. */
  written: boolean
}

// Wide and low, for the strip a scene has to spare under its middle; on a
// picture held upright half as wide, for letters twice the size.
const STRIP: Shape = {
  width: 2048,
  height: 512,
  size: 84,
  rows: 2,
  share: 0.84,
  low: false,
  water: null,
  ahead: 0,
  written: false,
}
const STRIP_UPRIGHT: Shape = { ...STRIP, width: 1024 }
// A line takes about as long to fall.
const STRIP_OVER_WATER: Shape = { ...STRIP, water: 0.85, ahead: 0.9 }
const STRIP_UPRIGHT_OVER_WATER: Shape = { ...STRIP_UPRIGHT, water: 0.85, ahead: 0.9 }
// For beside the middle. A preset tells it from a strip by its proportions.
const BLOCK_OVER_WATER: Shape = {
  width: 1024,
  height: 640,
  size: 112,
  rows: 4,
  share: 0.96,
  low: true,
  water: 1,
  ahead: 0.9,
  written: false,
}
const STRIP_WRITTEN: Shape = { ...STRIP, size: 124, ahead: 0.6, written: true }
const STRIP_UPRIGHT_WRITTEN: Shape = { ...STRIP_UPRIGHT, size: 124, ahead: 0.6, written: true }
// From this on a picture is wide enough for words beside its middle.
const BESIDE_FROM = 1.2
// Readable soon, but slow enough to see the pen.
const WRITE_SECONDS = 0.9

/** What a preset does with the words other than reading them from the picture
 * (its file's `lyricsAs`): stands them over water, beside its middle where
 * the picture is wide enough, or writes them as lines. */
export type LyricsAs = 'water' | 'lines'

/** The same object each time for the same answer. */
export function lyricShape(as: LyricsAs | undefined, width: number, height: number): Shape {
  const upright = height > width
  if (as === 'lines') return upright ? STRIP_UPRIGHT_WRITTEN : STRIP_WRITTEN
  if (as === undefined) return upright ? STRIP_UPRIGHT : STRIP
  if (width >= height * BESIDE_FROM) return BLOCK_OVER_WATER
  return upright ? STRIP_UPRIGHT_OVER_WATER : STRIP_OVER_WATER
}

/** Whether a line should let go now - but not of what is still being sung in
 * a short one. */
function makesWay({ next }: LyricNow, ahead: number): boolean {
  return next !== undefined && next.in <= Math.min(ahead, next.after / 4)
}

export function drawsLyrics(preset: MilkdropPreset): boolean {
  return `${String(preset.warp ?? '')}${String(preset.comp ?? '')}`.includes(
    `sampler_${LYRICS_SAMPLER}`,
  )
}

/** Handed to the frame equations like the beat (see beatSignal.ts); null
 * for no lyrics. */
export function showLyric(timing: LyricTiming | null): void {
  ;(globalThis as { beaconLyric?: LyricTiming | null }).beaconLyric = timing
}

const NOTHING_WRITTEN = { line: null, before: null }

export class LyricPicture {
  private canvas: HTMLCanvasElement | null = null
  private current: { key: string; text: string; since: number } | null = null
  private before: { text: string; ended: number } | null = null
  /** Its hold is over; the same line must not come back. */
  private spent: string | null = null
  private shape: Shape | null = null
  /** Lines still falling into the water, by when they ended. */
  private falls: { ended: number; letters: FallingLetter[] }[] = []
  private written: { line: WrittenLine | null; before: WrittenLine | null } = NOTHING_WRITTEN
  private lines = 0

  /** Before each frame, as the preset reads it while drawing. */
  step(
    visualizer: MilkdropVisualizer,
    line: LyricNow | null,
    now: number,
    shape: Shape,
  ): LyricTiming {
    const key = line?.text ? line.key : null
    if (key !== this.spent) this.spent = null
    let changed = shape !== this.shape
    if (changed) {
      this.falls = []
      this.written = NOTHING_WRITTEN
    }
    this.shape = shape
    const over =
      this.current !== null &&
      (now - this.current.since >= MAX_HOLD_MS ||
        (shape.ahead > 0 && line !== null && makesWay(line, shape.ahead)))
    if (this.current && (key !== this.current.key || over)) {
      if (key === this.current.key) this.spent = key
      this.before = { text: this.current.text, ended: now }
      if (shape.water !== null) this.letFall(this.current.text, now, shape)
      this.written = { line: null, before: this.written.line }
      this.current = null
      changed = true
    }
    if (!this.current && key !== null && key !== this.spent) {
      this.current = { key, text: line!.text, since: now }
      if (shape.written) this.written = { ...this.written, line: this.write(line!, shape) }
      changed = true
    }
    // Once more after the last ring, for an empty picture.
    if (this.falls.length) {
      this.falls = this.falls.filter(({ ended }) => now - ended < FALL_SECONDS * 1000)
      changed = true
    }
    if (shape.written) {
      if (!changed && line?.next) prepareStrokes(line.next.text)
    } else if (changed) {
      this.upload(visualizer, shape, now)
    }
    const gone = this.before ? now - this.before.ended : -1
    return {
      here: this.current ? (now - this.current.since) / 1000 : -1,
      gone: gone < 0 ? -1 : gone / 1000,
      singing: this.current !== null || (gone >= 0 && gone < BREAK_MS),
      ...this.written,
    }
  }

  clear(): void {
    this.current = null
    this.before = null
    this.spent = null
    this.shape = null
    this.falls = []
    this.written = NOTHING_WRITTEN
  }

  private upload(visualizer: MilkdropVisualizer, shape: Shape, now: number): void {
    this.canvas ??= document.createElement('canvas')
    this.canvas.width = shape.width
    this.canvas.height = shape.height
    const context = this.canvas.getContext('2d')
    if (!context) return
    const { width, height } = this.canvas
    context.fillStyle = '#000'
    context.fillRect(0, 0, width, height)
    // Added up, so each keeps its channel where the two overlap.
    context.globalCompositeOperation = 'lighter'
    for (const { ended, letters } of this.falls) drawFall(context, letters, (now - ended) / 1000)
    for (const [text, colour] of [
      [shape.water === null ? this.before?.text : null, '#0f0'],
      [this.current?.text, '#f00'],
    ] as const) {
      if (!text) continue
      context.fillStyle = colour
      for (const { row, y } of this.lay(context, text, shape).rows) {
        context.fillText(row, width / 2, y)
      }
    }
    setTexture(visualizer, LYRICS_SAMPLER, this.canvas)
  }

  /** The rows of a line and the height each is drawn at. */
  private lay(context: CanvasRenderingContext2D, text: string, shape: Shape, face?: Face) {
    const { rows, size, rowHeight } = fitRows(
      context,
      text,
      shape.width * shape.share,
      shape.size,
      shape.rows,
      face,
    )
    const last = shape.low
      ? shape.height * 0.97 - rowHeight * 0.6
      : shape.height / 2 + ((rows.length - 1) / 2) * rowHeight
    return {
      size,
      rows: rows.map((row, i) => ({ row, y: last - (rows.length - 1 - i) * rowHeight })),
    }
  }

  private write({ text, next }: LyricNow, shape: Shape): WrittenLine | null {
    this.canvas ??= document.createElement('canvas')
    const context = this.canvas.getContext('2d')
    if (!context) return null
    const face = writingFace(text)
    const { rows, size } = this.lay(context, text, shape, face)
    const points: number[] = []
    const ends: number[] = []
    for (const { row, y } of rows) {
      const strokes = standing(context, row, 0, face.joined).flatMap((letter) =>
        strokesOf(letter.text, face).map((stroke) =>
          stroke.map((value, i) =>
            i % 2
              ? (value * size + y - shape.height / 2) / shape.width
              : (value * size + letter.x) / shape.width,
          ),
        ),
      )
      points.push(...writtenRow(strokes))
      ends.push(points.length / 4)
    }
    return {
      id: ++this.lines,
      points: Float32Array.from(points),
      rows: ends,
      size: size / shape.width,
      takes: Math.min(WRITE_SECONDS, (next?.after ?? Infinity) * 0.35),
    }
  }

  private letFall(text: string, now: number, shape: Shape): void {
    const context = this.canvas?.getContext('2d')
    if (!context || shape.water === null) return
    const water = shape.water * shape.height
    const { rows, size } = this.lay(context, text, shape)
    this.falls.push({
      ended: now,
      letters: rows.flatMap(({ row, y }) =>
        lettersOf(context, row, shape.width / 2, y, size, water),
      ),
    })
  }
}
