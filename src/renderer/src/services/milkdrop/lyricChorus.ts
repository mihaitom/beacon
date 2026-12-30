import type { LyricLine } from '@/services/lyrics/parseLrc'

const known = new WeakMap<readonly LyricLine[], Set<number>>()

/** A line's words alone, to tell the same line by. */
export const plainLine = (text: string) =>
  text
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .trim()

/** The lines of a song's chorus, by their index: at least two in a row that
 * come again in the same order. One alone is a phrase that happens to
 * return. */
export function chorusLines(lines: readonly LyricLine[]): Set<number> {
  const before = known.get(lines)
  if (before) return before
  const sung = lines
    .map((line, index) => ({ text: plainLine(line.text), index }))
    .filter((l) => l.text)
  const places = new Map<string, number[]>()
  for (let i = 0; i + 1 < sung.length; i++) {
    // The same line over and over is one line, not a pair.
    if (sung[i]!.text === sung[i + 1]!.text) continue
    const pair = `${sung[i]!.text}\n${sung[i + 1]!.text}`
    places.set(pair, [...(places.get(pair) ?? []), i])
  }
  const chorus = new Set<number>()
  for (const starts of places.values()) {
    if (starts.length < 2) continue
    for (const i of starts) chorus.add(sung[i]!.index).add(sung[i + 1]!.index)
  }
  // One line sung differently in the middle of it still belongs to it.
  for (let i = 1; i + 1 < sung.length; i++) {
    if (chorus.has(sung[i - 1]!.index) && chorus.has(sung[i + 1]!.index)) chorus.add(sung[i]!.index)
  }
  known.set(lines, chorus)
  return chorus
}
