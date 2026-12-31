import type { MilkdropPreset, MilkdropVisualizer } from 'butterchurn'
import { MAX_HOLD_MS, fitRows, type Face, type LyricNow } from './lyricLayer'
import { haloOf } from './lyricHalo'
import { Lettering, MOST_MARKS, pensReady } from './lyricLettering'
import { sungBy } from './lyricWords'
import { findPlace, type Area, type BusyMap, type Standing } from './lyricPlace'
import { FALL_SECONDS, drawFall, lettersOf, standing, type FallingLetter } from './lyricFall'
import {
  prepareStrokes,
  strokesOf,
  writingFace,
  writtenRow,
  type WrittenLine,
} from './lyricStrokes'
import { setDataTexture, setTexture } from './textures'

/** The line being sung, handed to a preset of Beacon's own that works it
 * into its scene itself, instead of being drawn over it (lyricLayer.ts).
 * Such a preset reads it in its shaders as `sampler_lyrics`: red is the
 * line there now, green the one before it, on black. Over water
 * blue is the rings on it, and green comes apart (lyricFall.ts). Its
 * frame equations find the timing in `globalThis.beaconLyric`. */
export const LYRICS_SAMPLER = 'lyrics'
/** How much of the words is around each spot of it, in the same colours
 * (lyricHalo.ts); only for a preset that asks for it. */
export const LYRICS_HALO_SAMPLER = 'lyricshalo'
/** Where each line stands, for the same: a texel for the line there now, one
 * for the one before it. x, y and turn as in lyricPlace.ts, and how wide the
 * sheet is on the picture, in its shorter side. */
const LYRICS_PLACE_SAMPLER = 'lyricsplace'

/** The words' and scribbles' times, for a preset that has them lettered
 * (lyricLettering.ts). */
const LYRICS_MARKS_SAMPLER = 'lyricsmarks'

/** What a line finds its place in. */
export interface LyricScene {
  aspect: number
  map: BusyMap | null
  covered: () => Area[]
}

export interface LyricTiming {
  /** Seconds since the line came, below 0 for none. */
  here: number
  /** Seconds since the one before it ended, below 0 for none yet. */
  gone: number
  /** Whether there is singing at all, breaks between lines included: a
   * scene that makes room for the words need not close it for each. */
  singing: boolean
  /** Whether the last line belongs to the chorus. */
  chorus: boolean
  /** For a preset that writes them: the line there now, and the one before. */
  line?: WrittenLine | null
  before?: WrittenLine | null
}

// A break this long is an instrumental part.
const BREAK_MS = 8000
// Less where the sheet would be empty for as long.
const BREAK_LETTERED_MS = 2500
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
  /** With their halo (lyricHalo.ts), and each line in a place of its own:
   * the share of the picture's width their sheet takes up there. */
  halo: number | null
  /** Lettered by hand, word by word (lyricLettering.ts). */
  lettered: boolean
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
  halo: null,
  lettered: false,
}
const STRIP_UPRIGHT: Shape = { ...STRIP, width: 1024 }
// A line takes about as long to fall.
const STRIP_OVER_WATER: Shape = { ...STRIP, water: 0.85, ahead: 0.9 }
const STRIP_UPRIGHT_OVER_WATER: Shape = { ...STRIP_UPRIGHT, water: 0.85, ahead: 0.9 }
// More of a block, which finds room in more places. Fading already when the
// next one comes up.
const BLOCK_HALO: Shape = {
  ...STRIP,
  width: 1280,
  height: 640,
  size: 96,
  rows: 3,
  share: 0.92,
  ahead: 0.3,
  halo: 0.56,
}
const BLOCK_UPRIGHT_HALO: Shape = { ...BLOCK_HALO, width: 1024, height: 768, rows: 4, halo: 0.9 }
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
  halo: null,
  lettered: false,
}
// The whole picture, or as much of a wide one as words should spread over.
const SHEET_LETTERED: Shape = { ...STRIP, width: 1920, height: 1200, lettered: true }
const SHEET_UPRIGHT_LETTERED: Shape = { ...SHEET_LETTERED, width: 1200, height: 1500 }
const STRIP_WRITTEN: Shape = { ...STRIP, size: 124, ahead: 0.6, written: true }
const STRIP_UPRIGHT_WRITTEN: Shape = { ...STRIP_UPRIGHT, size: 124, ahead: 0.6, written: true }
// From this on a picture is wide enough for words beside its middle.
const BESIDE_FROM = 1.2
// Readable soon, but slow enough to see the pen.
const WRITE_SECONDS = 0.9

/** What a preset does with the words other than reading them from the picture
 * (its file's `lyricsAs`): stands them over water, beside its middle where
 * the picture is wide enough, writes them as lines, bends its scene round
 * them, or has them lettered word by word. */
export type LyricsAs = 'water' | 'lines' | 'halo' | 'lettering'

/** The same object each time for the same answer. */
export function lyricShape(as: LyricsAs | undefined, width: number, height: number): Shape {
  const upright = height > width
  if (as === 'lines') return upright ? STRIP_UPRIGHT_WRITTEN : STRIP_WRITTEN
  if (as === 'halo') return upright ? BLOCK_UPRIGHT_HALO : BLOCK_HALO
  if (as === 'lettering') return upright ? SHEET_UPRIGHT_LETTERED : SHEET_LETTERED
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

/** In the picture's shorter side. */
function sheetWidth(shape: Shape, aspect: number): number {
  return (shape.halo ?? 1) * Math.max(1, aspect)
}

/** Whether two lines come out alike: a repeated one has a look of its own. */
function sameLettering(a: Pick<LyricNow, 'text' | 'look'>, b: Pick<LyricNow, 'text' | 'look'>) {
  return a.text === b.text && a.look === b.look
}

const NOTHING_WRITTEN = { line: null, before: null }

const OPEN_SCENE: LyricScene = { aspect: 16 / 9, map: null, covered: () => [] }
const MIDDLE: Standing = { x: 0, y: 0, turn: 0, width: 0, height: 0 }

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
  private chorus = false
  private titled = false
  private pens = false
  private nextLettering: {
    lettering: Lettering
    done: boolean
    bitmap: ImageBitmap | null
  } | null = null
  private place: Standing | null = null
  private placeBefore: Standing | null = null

  /** Before each frame, as the preset reads it while drawing. `now` must
   * stand still while the picture does. */
  step(
    visualizer: MilkdropVisualizer,
    line: LyricNow | null,
    now: number,
    shape: Shape,
    scene: LyricScene = OPEN_SCENE,
  ): LyricTiming {
    const key = line?.text ? line.key : null
    // Lettering keeps to the song: a line sought back into is written again.
    const into = shape.lettered && line?.into !== undefined ? line.into * 1000 : null
    // Not taken away while it is still being written.
    const hold = into === null ? MAX_HOLD_MS : Math.max(MAX_HOLD_MS, sungBy(line?.words) * 1000)
    if (key !== this.spent || (into !== null && into < hold)) this.spent = null
    if (this.current && into !== null && key === this.current.key) this.current.since = now - into
    let changed = shape !== this.shape
    if (changed) {
      this.falls = []
      this.written = NOTHING_WRITTEN
    }
    this.shape = shape
    const over =
      this.current !== null &&
      ((now - this.current.since >= hold && line?.ends === undefined) ||
        (shape.ahead > 0 && line !== null && makesWay(line, shape.ahead)))
    if (this.current && (key !== this.current.key || over)) {
      if (key === this.current.key) this.spent = key
      this.before = { text: this.current.text, ended: now }
      if (shape.water !== null) this.letFall(this.current.text, now, shape)
      this.written = { line: null, before: this.written.line }
      this.placeBefore = this.place
      this.current = null
      changed = true
    }
    if (!this.current && key !== null && key !== this.spent) {
      this.current = { key, text: line!.text, since: now - (into ?? 0) }
      this.chorus = line!.chorus === true
      this.titled = line!.by !== undefined
      if (shape.written) this.written = { ...this.written, line: this.write(line!, shape) }
      if (shape.halo !== null) this.place = this.placeFor(line!.text, shape, scene)
      changed = true
    }
    // Once more after the last ring, for an empty picture.
    if (this.falls.length) {
      this.falls = this.falls.filter(({ ended }) => now - ended < FALL_SECONDS * 1000)
      changed = true
    }
    if (shape.lettered) {
      const pens = pensReady()
      if (pens !== this.pens) this.nextLettering = null
      if (line && this.current && (changed || pens !== this.pens))
        this.letter(visualizer, line, shape)
      else if (line) this.letterAhead(line.sung ?? line, shape)
      this.pens = pens
    } else if (shape.written) {
      if (!changed && line?.next) prepareStrokes(line.next.text)
    } else if (changed) {
      this.upload(visualizer, shape, now)
      if (shape.halo !== null) this.uploadPlaces(visualizer, sheetWidth(shape, scene.aspect))
    }
    const gone = this.before ? now - this.before.ended : -1
    const pause = shape.lettered ? BREAK_LETTERED_MS : BREAK_MS
    return {
      here: this.current ? (now - this.current.since) / 1000 : -1,
      gone: gone < 0 ? -1 : gone / 1000,
      singing: this.current !== null || (!this.titled && gone >= 0 && gone < pause),
      chorus: this.chorus,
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
    this.place = null
    this.placeBefore = null
    this.nextLettering = null
  }

  private placeFor(text: string, shape: Shape, { aspect, map, covered }: LyricScene): Standing {
    this.canvas ??= document.createElement('canvas')
    const context = this.canvas.getContext('2d')
    if (!context) return MIDDLE
    const { rows, size } = this.lay(context, text, shape)
    const widest = Math.max(...rows.map(({ row }) => context.measureText(row).width))
    const pixel = sheetWidth(shape, aspect) / shape.width
    // Only just the letters: findPlace leaves room around them.
    const high = (rows.length - 1) * (rows[1] ? rows[1].y - rows[0]!.y : 0) + size
    const room = { aspect, map, covered: covered(), last: this.placeBefore }
    const words = { width: widest * pixel, height: high * pixel }
    return { ...findPlace(words.width, words.height, room), ...words }
  }

  private letter(visualizer: MilkdropVisualizer, line: LyricNow, shape: Shape): void {
    const ahead = this.nextLettering
    this.nextLettering = null
    const ready =
      ahead !== null && sameLettering(ahead.lettering.line, line) && ahead.lettering.size === shape
    const lettering = ready
      ? ahead.lettering
      : new Lettering(
          {
            text: line.text,
            title: line.title,
            by: line.by,
            logo: line.logo,
            look: line.look,
            sung: line.words,
            after: line.next?.after ?? line.room,
            beats: line.beats?.(line.next?.after ?? 6),
          },
          shape,
        )
    lettering.finish()
    setTexture(visualizer, LYRICS_SAMPLER, (ready && ahead.bitmap) || lettering.picture)
    setDataTexture(visualizer, LYRICS_MARKS_SAMPLER, lettering.marks, MOST_MARKS, 1)
    if (ready) ahead.bitmap?.close()
  }

  /** The next line, a word a frame; then as a bitmap, which is on the
   * graphics card sooner than a canvas. */
  private letterAhead({ next, title, beats }: LyricNow, shape: Shape): void {
    if (!next) return
    if (!this.nextLettering || !sameLettering(this.nextLettering.lettering.line, next)) {
      const { text, after, lasts, look, words } = next
      const heard = beats?.(after + (lasts ?? 6)).flatMap((beat) =>
        beat >= after ? [beat - after] : [],
      )
      const lettering = new Lettering(
        { text, title, after: lasts, beats: heard, look, sung: words },
        shape,
      )
      this.nextLettering = { lettering, done: false, bitmap: null }
      return
    }
    const ahead = this.nextLettering
    if (ahead.done || !ahead.lettering.step()) return
    ahead.done = true
    createImageBitmap(ahead.lettering.picture)
      .then((bitmap) => {
        if (this.nextLettering === ahead) ahead.bitmap = bitmap
        else bitmap.close()
      })
      // The canvas does as well.
      .catch(() => {})
  }

  private uploadPlaces(visualizer: MilkdropVisualizer, sheet: number): void {
    const texels = [this.place ?? MIDDLE, this.placeBefore ?? MIDDLE].flatMap(({ x, y, turn }) => [
      x,
      y,
      turn,
      sheet,
    ])
    setDataTexture(visualizer, LYRICS_PLACE_SAMPLER, Float32Array.from(texels), 2, 1)
  }

  private upload(visualizer: MilkdropVisualizer, shape: Shape, now: number): void {
    this.canvas ??= document.createElement('canvas')
    this.canvas.width = shape.width
    this.canvas.height = shape.height
    const context = this.canvas.getContext('2d')
    if (!context) return
    this.paint(context, shape, now)
    setTexture(visualizer, LYRICS_SAMPLER, this.canvas)
    const halo =
      shape.halo !== null ? haloOf(shape, (small) => this.paint(small, shape, now)) : null
    if (halo) setTexture(visualizer, LYRICS_HALO_SAMPLER, halo)
  }

  private paint(context: CanvasRenderingContext2D, shape: Shape, now: number): void {
    context.fillStyle = '#000'
    context.fillRect(0, 0, shape.width, shape.height)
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
        context.fillText(row, shape.width / 2, y)
      }
    }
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
