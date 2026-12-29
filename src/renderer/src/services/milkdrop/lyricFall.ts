/** A sung line coming apart over water: every letter lets go in its own
 * moment, falls with a gravity of its own, tumbling, and sends rings out
 * where it goes under. Drawn into the picture a preset reads (see
 * lyricPicture.ts): the letters in green as they are seen from the front,
 * the rings in blue as the water is seen from above, the line they fell
 * along running across its middle. All lengths in pixels, times in seconds. */

export interface FallingLetter {
  text: string
  font: string
  size: number
  /** Its middle, before it lets go. */
  x: number
  y: number
  /** Where the water is. */
  water: number
  delay: number
  gravity: number
  /** Its speed sideways. */
  aside: number
  /** Turns, in radians a second. */
  spin: number
  /** How far before or behind the others it goes under. */
  depth: number
}

/** How long there is anything to see of a line that ended. */
export const FALL_SECONDS = 3
// The share of its speed a letter keeps under water.
const SINKING = 0.3
const RING_SPEED = 170

// Letters that join up, or build on one another, fall a word at a time.
const JOINED = /[\p{Script=Arabic}\p{Script=Syriac}\p{Script=Devanagari}\p{Script=Bengali}]/u
const RIGHT_TO_LEFT = /[\p{Script=Arabic}\p{Script=Hebrew}\p{Script=Syriac}]/u

function pieces(row: string, joined: boolean): string[] {
  if (joined || JOINED.test(row)) return row.split(/(\s+)/)
  return Array.from(new Intl.Segmenter().segment(row), ({ segment }) => segment)
}

/** The letters of a row drawn around `middle`, and the middle of each;
 * whole words where the font joins them (`joined`). The context has the
 * row's font set. */
export function standing(
  context: CanvasRenderingContext2D,
  row: string,
  middle: number,
  joined = false,
): { text: string; x: number }[] {
  const width = (text: string) => context.measureText(text).width
  const whole = width(row)
  const back = RIGHT_TO_LEFT.test(row)
  let before = ''
  return pieces(row, joined).flatMap((text) => {
    // Up to its far side, less its own width: with the kerning before it.
    const from = width(before + text) - width(text) / 2
    before += text
    return text.trim() ? [{ text, x: middle + (back ? whole / 2 - from : from - whole / 2) }] : []
  })
}

/** The same, ready to fall. */
export function lettersOf(
  context: CanvasRenderingContext2D,
  row: string,
  middle: number,
  y: number,
  size: number,
  water: number,
): FallingLetter[] {
  return standing(context, row, middle).map(({ text, x }) => ({
    text,
    font: context.font,
    size,
    x,
    y,
    water,
    delay: 0.45 * Math.random() ** 1.5,
    gravity: 1400 + 2400 * Math.random(),
    aside: 260 * (Math.random() - 0.5),
    spin: 9 * (Math.random() - 0.5),
    depth: 90 * (Math.random() - 0.5),
  }))
}

/** Seconds from the line's end until the letter meets the water. */
export function meetsWater({ delay, gravity, y, water }: FallingLetter): number {
  return delay + Math.sqrt((2 * Math.max(0, water - y)) / gravity)
}

/** Where the letter is `since` seconds after its line ended. */
export function letterAt(
  letter: FallingLetter,
  since: number,
): { x: number; y: number; angle: number } {
  const meets = meetsWater(letter) - letter.delay
  const falling = Math.max(0, since - letter.delay)
  const inAir = Math.min(falling, meets)
  const under = (falling - inAir) * SINKING
  const speed = letter.gravity * meets
  return {
    x: letter.x + letter.aside * (inAir + under),
    y: letter.y + (letter.gravity * inAir * inAir) / 2 + speed * under,
    angle: letter.spin * (inAir + under),
  }
}

/** Added to what the context holds, `since` seconds after the line ended. */
export function drawFall(
  context: CanvasRenderingContext2D,
  letters: FallingLetter[],
  since: number,
): void {
  const middle = context.canvas.height / 2
  // Each round its middle: resizing the canvas has put these back.
  context.textAlign = 'center'
  context.textBaseline = 'middle'
  for (const letter of letters) {
    const { x, y, angle } = letterAt(letter, since)
    if (y < letter.water + letter.size) {
      // The last ones dimmer, to leave the next line readable.
      context.globalAlpha = 1 - 0.45 * Math.min(1, Math.max(0, since - 0.4) / 0.4)
      context.fillStyle = '#0f0'
      context.font = letter.font
      context.save()
      context.translate(x, y)
      context.rotate(angle)
      context.fillText(letter.text, 0, 0)
      context.restore()
    }
    const age = since - meetsWater(letter)
    if (age <= 0) continue
    const left = Math.min(1, (FALL_SECONDS - since) * 2)
    context.strokeStyle = '#00f'
    for (const late of [0, 0.16]) {
      if (age <= late) continue
      context.globalAlpha = 0.5 * Math.exp(-(age - late) * 1.9) * left
      context.lineWidth = 9 + 14 * (age - late)
      context.beginPath()
      context.arc(x, middle + letter.depth, 6 + RING_SPEED * (age - late), 0, Math.PI * 2)
      context.stroke()
    }
  }
  context.globalAlpha = 1
}
