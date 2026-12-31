import type { LyricLine } from './parseLrc'

export interface TimedText {
  text: string
  /** Seconds, on the song's clock. */
  time: number
}

/** A line's text in the pieces it is timed in, spaces included, so that put
 * together they read as the line does. */
export function wordsOfLine({ text, words }: LyricLine): TimedText[] | null {
  if (!words?.length) return null
  return words.map(({ from, time }, i) => ({
    text: text.slice(i ? from : 0, words[i + 1]?.from),
    time,
  }))
}

// The position is put right now and then, by less than this. A word that is
// lit stays lit through it.
const CORRECTION_SECONDS = 0.3

/** How many of the words have been sung at `position`; `before` is the
 * answer until now. */
export function sungWords(words: TimedText[], position: number, before: number): number {
  const next = words.findIndex(({ time }) => time > position)
  const sung = next < 0 ? words.length : next
  const last = words[before - 1]
  return sung < before && last && last.time - position < CORRECTION_SECONDS ? before : sung
}
