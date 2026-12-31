import { greenOf } from './lyricLettering'

/** An artist's logo as something drawn by hand (lyricLettering.ts): a pen
 * goes round its shapes, then a brush fills them. */
export interface LogoDrawing {
  width: number
  height: number
  /** How much ink there is, in red. */
  ink: HTMLCanvasElement
  /** As the lettering's picture has it: which mark a spot belongs to in
   * green, 0 the outline and 1 the filling, and how far along it in blue. */
  whose: HTMLCanvasElement
}

// Fine enough for thin letters, and small enough to work out within a frame
// or so.
const MOST_WIDTH = 800
const MOST_HEIGHT = 480
// Half see-through is a shadow or a glow, not the logo.
const SOLID = 128
// Tones this far apart, of 255, with few in between, are a drawing in two
// colours; closer or blended ones are shading.
const TWO_TONES_APART = 70
const MOST_BETWEEN = 0.1
// Fewer than this are only a rim or a detail.
const LEAST_SHARE = 0.04
// The outline's width, and how far whose spot it is reaches past the ink.
const PEN = 3
const REACH = 3
const HATCHES = 12

type Pixels = { data: Uint8ClampedArray; width: number; height: number }

/** Where a logo has ink, 0 to 255: all of it, or of one in two tones, like
 * dark letters on a light plate, the one it has most of. */
export function logoInk({ data, width, height }: Pixels): Uint8ClampedArray {
  const count = width * height
  const ink = new Uint8ClampedArray(count)
  const tone = new Uint8ClampedArray(count)
  const tones = new Float64Array(256)
  let solid = 0
  for (let i = 0; i < count; i++) {
    ink[i] = data[i * 4 + 3]!
    tone[i] = 0.3 * data[i * 4]! + 0.59 * data[i * 4 + 1]! + 0.11 * data[i * 4 + 2]!
    if (ink[i]! < SOLID) continue
    tones[tone[i]!]!++
    solid++
  }
  if (!solid) return ink
  const split = twoTones(tones, solid)
  if (!split) return ink
  const { dark, light, mostlyLight } = split
  const middle = (dark + light) / 2
  const soft = (light - dark) / 4
  for (let i = 0; i < count; i++) {
    const lightness = Math.min(1, Math.max(0, (tone[i]! - middle) / (2 * soft) + 0.5))
    ink[i] = ink[i]! * (mostlyLight ? lightness : 1 - lightness)
  }
  return ink
}

/** The two tones a histogram falls into (Otsu's method), or null for one. */
function twoTones(tones: Float64Array, all: number) {
  let sum = 0
  tones.forEach((count, tone) => (sum += count * tone))
  let below = 0
  let sumBelow = 0
  let best = { apart: 0, dark: 0, light: 0, share: 0 }
  for (let tone = 0; tone < 255; tone++) {
    below += tones[tone]!
    sumBelow += tones[tone]! * tone
    if (!below || below === all) continue
    const dark = sumBelow / below
    const light = (sum - sumBelow) / (all - below)
    const apart = below * (all - below) * (light - dark) ** 2
    if (apart > best.apart) best = { apart, dark, light, share: below / all }
  }
  const { dark, light, share } = best
  if (light - dark < TWO_TONES_APART || Math.min(share, 1 - share) < LEAST_SHARE) return null
  const third = (light - dark) / 3
  let between = 0
  tones.forEach((count, tone) => {
    if (tone > dark + third && tone < light - third) between += count
  })
  return between / all > MOST_BETWEEN ? null : { dark, light, mostlyLight: share < 0.5 }
}

/** Which mark each spot belongs to, 0 for the outline, 1 for the filling and
 * -1 for neither, and how far along it, 0 to 1. */
export function logoStrokes(ink: Uint8ClampedArray, width: number, height: number) {
  const count = width * height
  const whose = new Int8Array(count).fill(-1)
  const along = new Float32Array(count)
  const inside = (x: number, y: number) =>
    x >= 0 && y >= 0 && x < width && y < height && ink[y * width + x]! >= SOLID
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      if (!inside(x, y)) continue
      const edge =
        !inside(x - PEN, y) || !inside(x + PEN, y) || !inside(x, y - PEN) || !inside(x, y + PEN)
      const i = y * width + x
      whose[i] = edge ? 0 : 1
      if (edge) continue
      // Up and down, a slanted row of strokes from left to right.
      const across = ((x + 0.3 * (height - y)) / (width + 0.3 * height)) * HATCHES
      const hatch = Math.floor(across)
      const down = y / height
      along[i] = Math.min(1, (hatch + (hatch % 2 ? 1 - down : down)) / HATCHES)
    }
  }
  traceOutlines(whose, along, width, height)
  reachOut(whose, along, width, height)
  return { whose, along }
}

/** Has the pen follow each outline from its leftmost spot on; shapes further
 * right are begun later. */
function traceOutlines(whose: Int8Array, along: Float32Array, width: number, height: number) {
  const steps = new Int32Array(width * height).fill(-1)
  const begun = new Float32Array(width * height)
  const queue = new Int32Array(width * height)
  let longest = 1
  let tail = 0
  // By columns: the first spot of a shape met is its leftmost.
  for (let x = 0; x < width; x++) {
    for (let y = 0; y < height; y++) {
      const start = y * width + x
      if (whose[start] !== 0 || steps[start] !== -1) continue
      let head = tail
      queue[tail++] = start
      steps[start] = 0
      while (head < tail) {
        const at = queue[head++]!
        begun[at] = x / width
        longest = Math.max(longest, steps[at]!)
        for (const next of neighbours(at, width, height)) {
          if (whose[next] !== 0 || steps[next] !== -1) continue
          steps[next] = steps[at]! + 1
          queue[tail++] = next
        }
      }
    }
  }
  let last = 0
  for (let n = 0; n < tail; n++) {
    const at = queue[n]!
    along[at] = begun[at]! * 0.6 + (steps[at]! / longest) * 0.4
    last = Math.max(last, along[at]!)
  }
  if (last) for (let n = 0; n < tail; n++) along[queue[n]!]! /= last
}

/** Past the ink, so that smoothing between pixels never mixes two marks. */
function reachOut(whose: Int8Array, along: Float32Array, width: number, height: number) {
  let rim = Array.from(whose.keys()).filter((i) => whose[i] === 0)
  for (let round = 0; round < REACH; round++) {
    const next: number[] = []
    for (const at of rim) {
      for (const beside of neighbours(at, width, height)) {
        if (whose[beside] !== -1) continue
        whose[beside] = 0
        along[beside] = along[at]!
        next.push(beside)
      }
    }
    rim = next
  }
}

function neighbours(at: number, width: number, height: number): number[] {
  const x = at % width
  const beside: number[] = []
  if (x > 0) beside.push(at - 1)
  if (x < width - 1) beside.push(at + 1)
  if (at >= width) beside.push(at - width)
  if (at < width * (height - 1)) beside.push(at + width)
  return beside
}

function sheet(width: number, height: number) {
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  return { canvas, context: canvas.getContext('2d', { willReadFrequently: true }) }
}

/** Null for a picture with nothing on it. */
export function drawnLogo(picture: ImageBitmap): LogoDrawing | null {
  const scale = Math.min(1, MOST_WIDTH / picture.width, MOST_HEIGHT / picture.height)
  const wide = Math.max(1, Math.round(picture.width * scale))
  const high = Math.max(1, Math.round(picture.height * scale))
  const { context } = sheet(wide, high)
  if (!context) return null
  context.drawImage(picture, 0, 0, wide, high)
  const all = logoInk(context.getImageData(0, 0, wide, high))

  // Without its empty margins, but with room for the reach.
  let [left, top, right, bottom] = [wide, high, -1, -1]
  all.forEach((value, i) => {
    if (value < SOLID) return
    const x = i % wide
    const y = Math.floor(i / wide)
    left = Math.min(left, x)
    right = Math.max(right, x)
    top = Math.min(top, y)
    bottom = Math.max(bottom, y)
  })
  if (right < 0) return null
  const width = right - left + 1 + 2 * REACH
  const height = bottom - top + 1 + 2 * REACH
  const ink = new Uint8ClampedArray(width * height)
  for (let y = top; y <= bottom; y++) {
    const row = all.subarray(y * wide + left, y * wide + right + 1)
    ink.set(row, (y - top + REACH) * width + REACH)
  }

  const { whose, along } = logoStrokes(ink, width, height)
  const inked = new ImageData(width, height)
  const owned = new ImageData(width, height)
  for (let i = 0; i < ink.length; i++) {
    inked.data.set([ink[i]!, 0, 0, 255], i * 4)
    if (whose[i]! >= 0) owned.data.set([0, greenOf(whose[i]!), along[i]! * 255, 255], i * 4)
  }
  const inkSheet = sheet(width, height)
  const whoseSheet = sheet(width, height)
  inkSheet.context?.putImageData(inked, 0, 0)
  whoseSheet.context?.putImageData(owned, 0, 0)
  return { width, height, ink: inkSheet.canvas, whose: whoseSheet.canvas }
}

const TIMEOUT_MS = 15_000

async function loadLogo(url: string, signal: AbortSignal): Promise<LogoDrawing | null> {
  const response = await fetch(url, {
    signal: AbortSignal.any([signal, AbortSignal.timeout(TIMEOUT_MS)]),
  })
  if (!response.ok) return null
  const picture = await createImageBitmap(await response.blob())
  try {
    return drawnLogo(picture)
  } finally {
    picture.close()
  }
}

interface HeldLogo {
  load: AbortController
  /** Undefined while it is on its way. */
  drawing: LogoDrawing | null | undefined
  failed: boolean
}

/** The logos needed now and next, as drawings: the first title of a song has
 * no time to wait for one. */
export class LogoShelf {
  private readonly held = new Map<string, HeldLogo>()

  constructor(private readonly load = loadLogo) {}

  /** Fetches those not here yet, and lets go of all others. */
  keep(urls: (string | null | undefined)[]): void {
    const wanted = new Set(urls.filter((url) => typeof url === 'string'))
    for (const [url, logo] of this.held) {
      if (wanted.has(url)) continue
      logo.load.abort()
      this.held.delete(url)
    }
    for (const url of wanted) {
      const logo = this.held.get(url)
      if (!logo || logo.failed) void this.fetch(url)
    }
  }

  /** Null for one that cannot be drawn, undefined while it is on its way. */
  get(url: string): LogoDrawing | null | undefined {
    return this.held.get(url)?.drawing
  }

  private async fetch(url: string): Promise<void> {
    const logo: HeldLogo = { load: new AbortController(), drawing: undefined, failed: false }
    this.held.set(url, logo)
    try {
      logo.drawing = await this.load(url, logo.load.signal)
    } catch (error) {
      if (logo.load.signal.aborted) return
      logo.drawing = null
      logo.failed = true
      console.error('[milkdrop] Could not load the logo:', error)
    }
  }
}
