/** Where a line of lyrics goes in a scene that leaves room in a different
 * spot every few seconds (Fractal Zoom, see lyricPicture.ts): somewhere the
 * picture is calm, clear of what the app shows over it, a little askew. The
 * next line stays about there until the fractal grows into it.
 *
 * Places are in the shaders' measure: from the middle of the picture, right
 * and down, in lengths of its shorter side. */

export interface Place {
  x: number
  y: number
  /** Clockwise, in radians. */
  turn: number
}

/** A place and the size of the words there. */
export interface Standing extends Place {
  width: number
  height: number
}

/** A box in shares of the picture. */
export interface Area {
  left: number
  top: number
  right: number
  bottom: number
}

/** A small copy of the picture, 0 (calm) to 1 (busy) for each pixel. */
export interface BusyMap {
  width: number
  height: number
  busy: Float32Array
}

// Steps between neighbours, of 255: a wide band of colour stays below the
// first, the fractal's edge is above the second.
const CALM_STEP = 14
const BUSY_STEP = 60

export function busyMap(rgba: Uint8ClampedArray, width: number, height: number): BusyMap {
  const busy = new Float32Array(width * height)
  const step = (a: number, b: number) =>
    Math.max(
      Math.abs(rgba[a]! - rgba[b]!),
      Math.abs(rgba[a + 1]! - rgba[b + 1]!),
      Math.abs(rgba[a + 2]! - rgba[b + 2]!),
    )
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const at = (y * width + x) * 4
      const most = Math.max(
        x + 1 < width ? step(at, at + 4) : 0,
        y + 1 < height ? step(at, at + width * 4) : 0,
      )
      busy[y * width + x] = Math.min(1, Math.max(0, (most - CALM_STEP) / (BUSY_STEP - CALM_STEP)))
    }
  }
  return { width, height, busy }
}

export interface Room {
  /** Width of the picture by its height. */
  aspect: number
  map: BusyMap | null
  /** What lies over the picture. */
  covered: Area[]
  /** Where the line before this one stands. */
  last: Standing | null
}

const COLUMNS = 13
const ROWS = 11
const TURNS = 3
const LEAST_TURN = 0.02
const MOST_TURN = 0.09
// The least distance to the picture's edge, in its shorter side.
const MARGIN = 0.05
// The zoom carries everything outwards while a line stands: what will be at a
// spot by then is now this much nearer to the middle.
const ZOOMED = [1, 0.7, 0.5]
// Points across and down a line at which the picture is looked up.
const ACROSS = 9
const DOWN = 4
// What it costs to stand all over the fractal, and to move on - the most from
// this far on.
const BUSY = 1.5
const MOVING = 0.6
const FAR = 0.6

/** The calmest place for words of this size (in the picture's shorter side). */
export function findPlace(
  width: number,
  height: number,
  { aspect, map, covered, last }: Room,
  random: () => number = Math.random,
): Place {
  const wide = Math.max(1, aspect)
  const high = Math.max(1, 1 / aspect)
  const calm = map && last ? without(last, map, wide, high) : map
  let best: Place = { x: 0, y: 0, turn: 0 }
  let least = Infinity
  // A long line keeps flatter, or its ends would take up the whole height.
  const most = Math.min(MOST_TURN, (0.35 * high) / Math.max(width, 0.01))
  for (let i = 0; i < TURNS; i++) {
    const size = Math.min(LEAST_TURN, most) + random() * Math.max(0, most - LEAST_TURN)
    const turn = random() < 0.5 ? -size : size
    const cos = Math.cos(turn)
    const sin = Math.sin(turn)
    // The box round the turned words, and how far its middle may go.
    const halfWide = (width * cos + height * Math.abs(sin)) / 2
    const halfHigh = (width * Math.abs(sin) + height * cos) / 2
    const reachX = Math.max(0, wide / 2 - MARGIN - halfWide)
    const reachY = Math.max(0, high / 2 - MARGIN - halfHigh)
    for (let n = 0; n < COLUMNS * ROWS; n++) {
      const x = (((n % COLUMNS) / (COLUMNS - 1)) * 2 - 1) * reachX
      const y = ((Math.floor(n / COLUMNS) / (ROWS - 1)) * 2 - 1) * reachY
      let cost = 0
      for (let k = 0; k < ACROSS * DOWN; k++) {
        // A little more than the words, for the bands around them.
        const along = ((k % ACROSS) / (ACROSS - 1) - 0.5) * (width + 0.04)
        const down = (Math.floor(k / ACROSS) / (DOWN - 1) - 0.5) * (height + 0.04)
        const shareX = (x + along * cos - down * sin) / wide
        const shareY = (y + along * sin + down * cos) / high
        if (covered.some((area) => within(area, shareX + 0.5, shareY + 0.5))) cost += 6
        if (!calm) continue
        for (const zoomed of ZOOMED) {
          cost += (BUSY / ZOOMED.length) * at(calm, shareX * zoomed, shareY * zoomed)
        }
      }
      cost /= ACROSS * DOWN
      if (last) {
        cost += MOVING * Math.min(1, Math.hypot(x - last.x, y - last.y) / FAR)
        cost += Math.abs(turn - last.turn)
      }
      cost += random() * 0.03
      if (cost < least) {
        least = cost
        best = { x, y, turn }
      }
    }
  }
  return best
}

// How far the bands around a line reach.
const BANDS = 0.08

/** The map without the last line, which is about to go: what is behind it is
 * judged by what comes out above and below. */
function without(last: Standing, map: BusyMap, wide: number, high: number): BusyMap {
  const { width, height } = map
  const busy = map.busy.slice()
  const cos = Math.cos(last.turn)
  const sin = Math.sin(last.turn)
  const reach = last.height / 2 + BANDS
  const beside = (along: number, edge: number) => {
    const y = (last.y + along * sin + edge * cos) / high
    return Math.abs(y) < 0.5 ? at(map, (last.x + along * cos - edge * sin) / wide, y) : 0
  }
  for (let i = 0; i < busy.length; i++) {
    const x = (((i % width) + 0.5) / width - 0.5) * wide - last.x
    const y = ((Math.floor(i / width) + 0.5) / height - 0.5) * high - last.y
    const along = x * cos + y * sin
    if (Math.abs(along) > last.width / 2 + BANDS || Math.abs(y * cos - x * sin) > reach) continue
    busy[i] = Math.max(beside(along, -reach), beside(along, reach))
  }
  return { width, height, busy }
}

function within(area: Area, x: number, y: number): boolean {
  return x > area.left && x < area.right && y > area.top && y < area.bottom
}

/** `x` and `y` as shares of the picture, from its middle. */
function at({ width, height, busy }: BusyMap, x: number, y: number): number {
  const column = Math.min(width - 1, Math.max(0, Math.floor((x + 0.5) * width)))
  const row = Math.min(height - 1, Math.max(0, Math.floor((y + 0.5) * height)))
  return busy[row * width + column]!
}

const LOOK_EVERY_MS = 500
const LOOK_SIZE = 96

/** Keeps an eye on the picture, for the next line to find its place in. */
export class PictureWatch {
  map: BusyMap | null = null
  private lookedAt = -Infinity
  private small: OffscreenCanvasRenderingContext2D | null = null

  /** Right after a frame is drawn: later the canvas is empty. */
  look(canvas: HTMLCanvasElement, now: number): void {
    if (now - this.lookedAt < LOOK_EVERY_MS || !canvas.width || !canvas.height) return
    this.lookedAt = now
    const scale = LOOK_SIZE / Math.max(canvas.width, canvas.height)
    const width = Math.max(1, Math.round(canvas.width * scale))
    const height = Math.max(1, Math.round(canvas.height * scale))
    // Not waited for: reading the picture back at once would hold up the frame.
    createImageBitmap(canvas, { resizeWidth: width, resizeHeight: height })
      .then((picture) => {
        this.small ??= new OffscreenCanvas(1, 1).getContext('2d', { willReadFrequently: true })
        if (!this.small) return
        this.small.canvas.width = width
        this.small.canvas.height = height
        this.small.drawImage(picture, 0, 0)
        picture.close()
        this.map = busyMap(this.small.getImageData(0, 0, width, height).data, width, height)
      })
      // Without it a line only keeps clear of what lies over the picture.
      .catch(() => {})
  }

  clear(): void {
    this.map = null
    this.lookedAt = -Infinity
  }
}
