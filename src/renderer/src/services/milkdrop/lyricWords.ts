import type { SungFrom } from '@/services/lyrics/parseLrc'

/** When each word of a line is sung, for a preset that writes them one by
 * one (lyricLettering.ts). Most lyrics come with a time for the line only
 * (for the others see sungTimes), so this is a guess: the words share the line out by their syllables, at no
 * less than a normal singing pace, and start on a beat that is close by. */

export interface WordTime {
  /** Seconds from the start of the line. */
  start: number
  /** Seconds it takes to write. */
  takes: number
}

export const WITHOUT_SPACES = /[\u3040-\u30ff\u3400-\u9fff]/
const VOWELS = /[aeiouyæœøаеёиоуыэюяєіїαεηιουω]+/gu

export const lettersOnly = (word: string) => word.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '')

export function wordsOf(text: string): string[] {
  const parts = text.split(/\s+/).filter(Boolean)
  if (!WITHOUT_SPACES.test(text) || !('Segmenter' in Intl)) return parts
  const segmenter = new Intl.Segmenter(undefined, { granularity: 'word' })
  return parts.flatMap((part) => {
    const words: string[] = []
    for (const { segment, isWordLike } of segmenter.segment(part)) {
      // Punctuation stays with the word it follows.
      if (isWordLike || !words.length) words.push(segment)
      else words[words.length - 1] += segment
    }
    return words
  })
}

function syllables(word: string): number {
  if (WITHOUT_SPACES.test(word)) return word.length
  // Without accents, which would hide a vowel.
  const plain = word.toLowerCase().normalize('NFD').replace(/\p{M}/gu, '')
  return Math.max(1, plain.match(VOWELS)?.length ?? 0)
}

const SECONDS_PER_SYLLABLE = 0.3
// Of the time until the next line: a singer breathes.
const SHARE_SUNG = 0.88
// Every word has a gap after it, one before a comma a longer one, counted in
// syllables.
const GAP = 0.25
const PAUSE = 0.7
// As far as a word moves to start on a beat, or halfway to the next one.
const TO_BEAT = 0.11
const LEAST_APART = 0.07

// What is written stands for a moment before the next sheet comes, or the last
// word of a fast line would never be seen whole.
const STANDS_SECONDS = 0.25

/** When all of a line has to be on the paper, `after` seconds before the next. */
export const writtenBy = (after: number) => after - Math.min(STANDS_SECONDS, after / 4)

// At most this long is a word written.
const naturally = (word: string) => 0.1 + 0.035 * word.length

/** Seconds until all of a line has been sung and stood for a moment, by its
 * last word's time. */
export const sungBy = (sung: SungFrom[] = []) => (sung.at(-1)?.time ?? -Infinity) + 1.5

/** The same where the lyrics tell it. Null if these are not the words of
 * `text`, or the last time stands for several of them: nothing says how far
 * they reach. */
export function sungTimes(text: string, words: string[], sung: SungFrom[]): WordTime[] | null {
  const starts: number[] = []
  let read = 0
  const last = sung.at(-1)!
  for (const [i, word] of words.entries()) {
    const at = text.indexOf(word, read)
    if (at < 0 || (at >= last.from && i < words.length - 1)) return null
    read = at + word.length
    const next = sung.findIndex(({ from }) => from > at)
    const mark = sung[(next < 0 ? sung.length : next) - 1]
    const then = next < 0 ? undefined : sung[next]
    // Where one time stands for several words, they share it by length.
    const share = mark && then ? (at - mark.from) / (then.from - mark.from) : 0
    const start = mark ? mark.time + share * ((then?.time ?? 0) - mark.time) : sung[0]!.time
    starts.push(Math.max(0, start))
  }
  return starts.map((start, i) => ({
    start,
    takes: Math.max(0.05, Math.min(naturally(words[i]!), (starts[i + 1] ?? Infinity) - start)),
  }))
}

/** `after`: seconds until the next line. `beats`: when they fall in this
 * one, in seconds from its start. */
export function wordTimes(words: string[], after: number, beats: number[] = []): WordTime[] {
  const loads = words.map(
    (word) => syllables(word) + GAP + (/[,.;:!?…]["'”’)]*$/.test(word) ? PAUSE : 0),
  )
  const all = loads.reduce((sum, load) => sum + load, 0)
  const pace = Math.min(SECONDS_PER_SYLLABLE, (after * SHARE_SUNG) / Math.max(all, 1))
  const grid = beats.flatMap((beat, i) =>
    i + 1 < beats.length ? [beat, (beat + beats[i + 1]!) / 2] : [beat],
  )
  // A line begins when its sheet says so; only what follows is a guess.
  const starts: number[] = []
  let sung = 0
  for (const [i, load] of loads.entries()) {
    const guess = sung * pace
    const near = grid.reduce(
      (best, beat) => (Math.abs(beat - guess) < Math.abs(best - guess) ? beat : best),
      Infinity,
    )
    const start = i > 0 && Math.abs(near - guess) < TO_BEAT ? near : guess
    const apart = Math.min(LEAST_APART, pace)
    starts.push(i > 0 ? Math.max(start, starts[i - 1]! + apart) : 0)
    sung += load
  }
  const times = starts.map((start, i) => {
    const until = starts[i + 1] ?? start + loads[i]! * pace
    const natural = naturally(words[i]!)
    return { start, takes: Math.max(0.05, Math.min(natural, (until - start) * 0.95)) }
  })
  // The beats can have moved the last words past the end of a fast line.
  const last = times.at(-1)
  const faster = last ? Math.min(1, writtenBy(after) / (last.start + last.takes)) : 1
  return times.map(({ start, takes }) => ({ start: start * faster, takes: takes * faster }))
}
