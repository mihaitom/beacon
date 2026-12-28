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
// Wide and low, as a scene has a strip to spare rather than its middle; on
// a picture held upright, half as wide for letters twice the size.
const HEIGHT = 512
const WIDTH = 2048
const WIDTH_UPRIGHT = 1024
const TEXT_SIZE = 84
const TEXT_SHARE = 0.84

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
    upright: boolean,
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
    if (changed) this.upload(visualizer, upright)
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

  private upload(visualizer: MilkdropVisualizer, upright: boolean): void {
    this.canvas ??= document.createElement('canvas')
    this.canvas.width = upright ? WIDTH_UPRIGHT : WIDTH
    this.canvas.height = HEIGHT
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
      const { rows, rowHeight } = fitRows(context, text, width * TEXT_SHARE, TEXT_SIZE)
      context.fillStyle = colour
      rows.forEach((row, i) =>
        context.fillText(row, width / 2, height / 2 + (i - (rows.length - 1) / 2) * rowHeight),
      )
    }
    setTexture(visualizer, LYRICS_SAMPLER, this.canvas)
  }
}
