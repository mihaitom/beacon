import type { LyricLine } from './parseLrc'

const BRACKETED = /^[(（].*[)）]$/
// Two lines may touch without being sung at once.
const TOUCHING_SECONDS = 0.05

const known = new WeakMap<readonly LyricLine[], ReadonlySet<number>>()

/** The lines sung in the background of another, by their index. No source
 * marks them in LRC, but they stand in brackets and run while another line is
 * sung: held against the marks in lrc.red's TTML sheets, that found all 146
 * in 56 songs, with 3 wrong (2027-01-01). Brackets alone are an echo with a
 * place of its own, and without the times of its words nobody knows how long
 * a line is sung. */
export function backingLines(lines: readonly LyricLine[]): ReadonlySet<number> {
  const before = known.get(lines)
  if (before) return before
  const leads = lines.filter((line) => line.ends !== undefined && !BRACKETED.test(line.text))
  const backing = new Set<number>()
  lines.forEach(({ text, time, ends }, index) => {
    if (ends === undefined || !BRACKETED.test(text)) return
    const during = leads.some(
      (lead) => time < lead.ends! - TOUCHING_SECONDS && ends > lead.time + TOUCHING_SECONDS,
    )
    if (during) backing.add(index)
  })
  known.set(lines, backing)
  return backing
}

const knownLeads = new WeakMap<readonly LyricLine[], readonly LyricLine[]>()

/** The lines without those in the background, for what shows one at a time.
 * The same array every time, as others keep what they know of it. */
export function leadLines(lines: readonly LyricLine[]): readonly LyricLine[] {
  const backing = backingLines(lines)
  if (!backing.size) return lines
  let leads = knownLeads.get(lines)
  if (!leads) {
    leads = lines.filter((_, index) => !backing.has(index))
    knownLeads.set(lines, leads)
  }
  return leads
}

/** Index of the last line whose timestamp has passed, -1 before the first;
 * one in the background does not take over from the line it accompanies.
 * Lines are always sorted by time (see parseLrc.ts). */
export function activeLineIndex(lines: readonly LyricLine[], position: number): number {
  const backing = backingLines(lines)
  let index = -1
  for (let i = 0; i < lines.length; i++) {
    if (lines[i]!.time > position) break
    if (!backing.has(i)) index = i
  }
  return index
}

/** Every line being sung at `position`, by index: the active one, and those
 * that are not over yet or sung in its background. */
export function sungLines(lines: readonly LyricLine[], position: number): number[] {
  const active = activeLineIndex(lines, position)
  return lines.flatMap(({ time, ends }, index) =>
    index === active || (time <= position && (ends ?? 0) > position) ? [index] : [],
  )
}
