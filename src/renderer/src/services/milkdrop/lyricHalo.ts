/** How much of a line of lyrics is around each spot, for a preset whose scene
 * bends round the words (Fractal Zoom, see lyricPicture.ts): the picture of
 * them, blurred until only smooth hills are left. */

/** `across` pixels each way, three times over, which comes close to a
 * Gaussian blur of about that size. Beyond the edges there is nothing. */
export function blur(
  values: Float32Array,
  width: number,
  height: number,
  across: number,
): Float32Array {
  let from = values
  for (let round = 0; round < 3; round++) {
    from = slide(from, width, height, 1, width, across)
    from = slide(from, height, width, width, 1, across)
  }
  return from
}

/** The mean over `across` on either side, along lines of `length` values
 * `step` apart. */
function slide(
  from: Float32Array,
  length: number,
  lines: number,
  step: number,
  nextLine: number,
  across: number,
): Float32Array {
  const to = new Float32Array(from.length)
  const share = 1 / (2 * across + 1)
  for (let line = 0; line < lines; line++) {
    const start = line * nextLine
    let sum = 0
    for (let i = 0; i < Math.min(across, length); i++) sum += from[start + i * step]!
    for (let i = 0; i < length; i++) {
      if (i + across < length) sum += from[start + (i + across) * step]!
      if (i > across) sum -= from[start + (i - across - 1) * step]!
      to[start + i * step] = sum * share
    }
  }
  return to
}

// One pixel of it for this many of the letters' picture: coarse, since the
// blur runs in the frame a line changes in.
const HALO_SHRINK = 8
// In its own pixels: about half a letter's height.
const ACROSS = 3

let small: HTMLCanvasElement | null = null

/** The red and green of what `paint` draws on a sheet of that size, each
 * blurred for itself. Painted once more, small: reading the large picture
 * back from the graphics card would take several frames' time. */
export function haloOf(
  sheet: { width: number; height: number },
  paint: (context: CanvasRenderingContext2D) => void,
): HTMLCanvasElement | null {
  const width = Math.round(sheet.width / HALO_SHRINK)
  const height = Math.round(sheet.height / HALO_SHRINK)
  small ??= document.createElement('canvas')
  small.width = width
  small.height = height
  const context = small.getContext('2d', { willReadFrequently: true })
  if (!context) return null
  context.scale(1 / HALO_SHRINK, 1 / HALO_SHRINK)
  paint(context)
  const image = context.getImageData(0, 0, width, height)
  for (const channel of [0, 1]) {
    const values = new Float32Array(width * height)
    for (let i = 0; i < values.length; i++) values[i] = image.data[i * 4 + channel]!
    const soft = blur(values, width, height, ACROSS)
    // Letters fill about half of their row: that is the top.
    for (let i = 0; i < soft.length; i++) image.data[i * 4 + channel] = Math.min(255, soft[i]! * 2)
  }
  context.putImageData(image, 0, 0)
  return small
}
