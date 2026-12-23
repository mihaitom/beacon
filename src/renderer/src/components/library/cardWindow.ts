/** Which cards of a long shelf are worth drawing: those in view and a
 * screen's worth either side. The rest is room kept free, so the shelf
 * stays as long as it is. A "Various Artists" page has thousands of
 * albums, and drawing each card took seconds. */

import { CARD_GAP, CARD_WIDTH, cardsAcross } from './cardRowFit'

/** Shelves up to this long are drawn whole. */
export const WINDOW_THRESHOLD = 100
/** Drawn before anything has been measured. */
const UNMEASURED = 60

export interface CardWindow {
  first: number
  /** One past the last. */
  end: number
  /** Room for the cards left out, in pixels along the scrolling axis,
   * without the gap that follows it or goes before it. */
  before: number
  after: number
}

/** `perLine` cards share a line, lines are `pitch` pixels apart. `from` is
 * how far the view starts past the shelf's own start (negative while the
 * shelf is still below it) and `extent` how much the view shows. */
export function cardWindow(
  count: number,
  perLine: number,
  pitch: number,
  from: number,
  extent: number,
): CardWindow {
  const lines = Math.ceil(count / perLine)
  const clamp = (line: number) => Math.min(lines, Math.max(0, line))
  // At least one line, so there is always a card to measure.
  const firstLine = Math.min(clamp(Math.floor((from - extent) / pitch)), Math.max(0, lines - 1))
  const endLine = Math.max(firstLine + 1, clamp(Math.ceil((from + 2 * extent) / pitch)))
  const room = (left: number) => Math.max(0, left * pitch - CARD_GAP)
  return {
    first: firstLine * perLine,
    end: Math.min(count, endLine * perLine),
    before: room(firstLine),
    after: room(lines - endLine),
  }
}

export function unmeasuredWindow(count: number): CardWindow {
  return { first: 0, end: Math.min(count, UNMEASURED), before: 0, after: 0 }
}

/** The window of a row as it is laid out now; null while it is not. */
export function measureCardWindow(
  row: HTMLElement,
  count: number,
  wrap: boolean,
): CardWindow | null {
  const box = row.getBoundingClientRect()
  if (box.width === 0) return null
  if (!wrap) return cardWindow(count, 1, CARD_WIDTH + CARD_GAP, row.scrollLeft, box.width)
  const card = row.querySelector<HTMLElement>('.album-card')
  if (!card?.offsetHeight) return null
  const pitch = card.offsetHeight + CARD_GAP
  return cardWindow(count, cardsAcross(box.width), pitch, -box.top, window.innerHeight)
}
