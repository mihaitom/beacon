import type { LyricLine } from './parseLrc'

/** Index of the last line whose timestamp has passed, -1 before the first.
 * Lines are always sorted by time (see parseLrc.ts). */
export function activeLineIndex(lines: readonly LyricLine[], position: number): number {
  let index = -1
  for (let i = 0; i < lines.length; i++) {
    if (lines[i]!.time > position) break
    index = i
  }
  return index
}
