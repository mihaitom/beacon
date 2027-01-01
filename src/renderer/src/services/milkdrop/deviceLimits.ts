/** The presets this device cannot draw, remembered here and nowhere else:
 * it is about the graphics card, so the account's other devices are not
 * held back by it.
 *
 * A preset lands on the list two ways: the picture gave up on it (far too
 * slow even at the smallest size, see resolution.ts), or it twice took the
 * page or the graphics context with it. Once is no proof: a computer shut
 * down with Beacon open looks the same, and a favourite was gone for it.
 * The page dying while a preset starts is a browser that hung on it.
 * For that, a preset is noted as starting before its shaders compile and
 * cleared once it has drawn for a while; one still noted at the next load
 * never got there. Without that the same preset would start again the
 * moment Now Playing opened, with no way left to reach the switch. */

const TOO_HEAVY_KEY = 'beacon.milkdrop.tooHeavy'
const STARTING_KEY = 'beacon.milkdrop.starting'
const SUSPECTS_KEY = 'beacon.milkdrop.suspects'
const PIXELS_KEY = 'beacon.milkdrop.pixels'

function read(list = TOO_HEAVY_KEY): string[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(list) ?? '[]')
    return Array.isArray(value) ? value.filter((key) => typeof key === 'string') : []
  } catch {
    return []
  }
}

function write(keys: string[], list = TOO_HEAVY_KEY): void {
  try {
    localStorage.setItem(list, JSON.stringify(keys))
  } catch {
    // Without storage the list lasts as long as the page.
  }
}

/** Takes in a start that never finished, from before this page load. */
function adoptUnfinishedStart(): void {
  try {
    const starting = localStorage.getItem(STARTING_KEY)
    if (starting === null) return
    localStorage.removeItem(STARTING_KEY)
    noteTrouble(starting)
  } catch {
    // Nothing to adopt.
  }
}

let adopted = false

/** Once per page load, before this load notes a start of its own. */
function ensureAdopted(): void {
  if (adopted) return
  adopted = true
  adoptUnfinishedStart()
}

export function tooHeavyHere(): Set<string> {
  ensureAdopted()
  return new Set(read())
}

/** `keys` without the ones this device cannot draw. */
export function drawableHere(keys: readonly string[]): string[] {
  const tooHeavy = tooHeavyHere()
  return keys.filter((key) => !tooHeavy.has(key))
}

export function markTooHeavy(key: string): void {
  const keys = read()
  if (!keys.includes(key)) write([...keys, key])
  // Tried again, it starts small.
  const pixels = readPixels()
  delete pixels[key]
  writePixels(pixels)
}

/** The page or the graphics context died under this preset. */
export function noteTrouble(key: string): void {
  if (read(SUSPECTS_KEY).includes(key)) {
    clearTrouble(key)
    markTooHeavy(key)
  } else {
    write([...read(SUSPECTS_KEY), key], SUSPECTS_KEY)
  }
}

/** It ran well for a good while: the last time was something else. */
export function clearTrouble(key: string): void {
  const suspects = read(SUSPECTS_KEY)
  if (!suspects.includes(key)) return
  const others = suspects.filter((other) => other !== key)
  write(others, SUSPECTS_KEY)
}

function readPixels(): Record<string, unknown> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(PIXELS_KEY) ?? '{}')
    return value && typeof value === 'object' && !Array.isArray(value)
      ? (value as Record<string, unknown>)
      : {}
  } catch {
    return {}
  }
}

function writePixels(pixels: Record<string, unknown>): void {
  try {
    localStorage.setItem(PIXELS_KEY, JSON.stringify(pixels))
  } catch {
    // Then it starts small the next time.
  }
}

/** How many pixels a demanding preset was last drawn in here, so it can
 * start there. Pixels, not the scale: the window may be another size. */
export function knownPixels(key: string): number | null {
  const pixels = readPixels()[key]
  return typeof pixels === 'number' && pixels > 0 ? pixels : null
}

export function rememberPixels(key: string, pixels: number): void {
  writePixels({ ...readPixels(), [key]: pixels })
}

/** Picked by hand: the listener wants to try it again. */
export function forgetTooHeavy(key: string): void {
  write(read().filter((other) => other !== key))
  clearTrouble(key)
}

export function noteStarting(key: string): void {
  ensureAdopted()
  try {
    localStorage.setItem(STARTING_KEY, key)
  } catch {
    // Then a hang goes unnoticed, as before.
  }
}

/** It drew, or the page closed normally before it could. */
export function clearStarting(key?: string): void {
  try {
    if (key === undefined || localStorage.getItem(STARTING_KEY) === key) {
      localStorage.removeItem(STARTING_KEY)
    }
  } catch {
    // Nothing to clear.
  }
}
