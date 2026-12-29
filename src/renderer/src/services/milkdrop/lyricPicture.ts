import type { MilkdropPreset, MilkdropVisualizer } from 'butterchurn'
import { MAX_HOLD_MS, fitRows, type LyricNow } from './lyricLayer'
import { setTexture } from './textures'

/** The line being sung, handed to a preset of Beacon's own that works it
 * into its scene itself, instead of being drawn over it (lyricLayer.ts).
 * Such a preset reads it in its shaders as `sampler_lyrics`: red is the
 * line there now, green the one before it, white on black in the middle. Its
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
  /** Standing on the lower edge instead of in the middle. */
  low: boolean
}

// Wide and low, for the strip a scene has to spare under its middle; on a
// picture held upright half as wide, for letters twice the size.
const STRIP: Shape = { width: 2048, height: 512, size: 84, rows: 2, share: 0.84, low: false }
const STRIP_UPRIGHT: Shape = { ...STRIP, width: 1024 }
// For beside the middle. A preset tells it from a strip by its proportions.
const BLOCK: Shape = { width: 1024, height: 640, size: 112, rows: 4, share: 0.96, low: true }
// From this on a picture is wide enough for words beside its middle.
const BESIDE_FROM = 1.2

/** `beside`: whether the preset has room for words next to its middle where
 * the picture is wide enough (its file says `lyricsBeside`). */
export function lyricShape(beside: boolean, width: number, height: number): Shape {
  if (beside && width >= height * BESIDE_FROM) return BLOCK
  return height > width ? STRIP_UPRIGHT : STRIP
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

export class LyricPicture {
  private canvas: HTMLCanvasElement | null = null
  private current: { key: string; text: string; since: number } | null = null
  private before: { text: string; ended: number } | null = null
  /** Its hold is over; the same line must not come back. */
  private spent: string | null = null

  /** Before each frame, as the preset reads it while drawing. */
  step(
    visualizer: MilkdropVisualizer,
    line: LyricNow | null,
    now: number,
    shape: Shape,
  ): LyricTiming {
    const key = line?.text ? line.key : null
    if (key !== this.spent) this.spent = null
    let changed = false
    if (this.current && (key !== this.current.key || now - this.current.since >= MAX_HOLD_MS)) {
      if (key === this.current.key) this.spent = key
      this.before = { text: this.current.text, ended: now }
      this.current = null
      changed = true
    }
    if (!this.current && key !== null && key !== this.spent) {
      this.current = { key, text: line!.text, since: now }
      changed = true
    }
    if (changed) this.upload(visualizer, shape)
    const gone = this.before ? now - this.before.ended : -1
    return {
      here: this.current ? (now - this.current.since) / 1000 : -1,
      gone: gone < 0 ? -1 : gone / 1000,
      singing: this.current !== null || (gone >= 0 && gone < BREAK_MS),
    }
  }

  clear(): void {
    this.current = null
    this.before = null
    this.spent = null
  }

  private upload(visualizer: MilkdropVisualizer, shape: Shape): void {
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
    for (const [text, colour] of [
      [this.before?.text, '#0f0'],
      [this.current?.text, '#f00'],
    ] as const) {
      if (!text) continue
      const { rows, rowHeight } = fitRows(
        context,
        text,
        width * shape.share,
        shape.size,
        shape.rows,
      )
      context.fillStyle = colour
      const last = shape.low
        ? height - rowHeight * 0.6
        : height / 2 + ((rows.length - 1) / 2) * rowHeight
      rows.forEach((row, i) =>
        context.fillText(row, width / 2, last - (rows.length - 1 - i) * rowHeight),
      )
    }
    setTexture(visualizer, LYRICS_SAMPLER, this.canvas)
  }
}
