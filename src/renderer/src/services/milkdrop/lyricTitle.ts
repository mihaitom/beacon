import type { LyricNow } from './lyricLayer'

// How often a song nobody sings along to says what it is, and for how long.
const EVERY_SECONDS = 45
const SHOWN_SECONDS = 7
// It waits this long for a beat to start on.
const FOR_A_BEAT = 3

const EDITION = String.raw`(?:feat|ft|featuring|with|remaster|remastered|version|edit|mix|remix|live|mono|stereo|bonus|deluxe|explicit)\b`

/** A title without what only tells editions of it apart. */
export function bareTitle(title: string): string {
  const bare = title
    .replace(new RegExp(String.raw`\s*[([][^)\]]*\b${EDITION}[^)\]]*[)\]]`, 'gi'), '')
    .replace(new RegExp(String.raw`\s+[-–]\s+[^-–]*\b${EDITION}.*$`, 'i'), '')
    .trim()
  return bare || title
}

/** The song's title as a line to letter, at its start and now and then after
 * that; null in between. */
export function titleLine(
  song: { id: string; title: string; artist: string },
  position: number,
  beatsBetween: (from: number, to: number) => number[] = () => [],
): LyricNow | null {
  const round = Math.floor(position / EVERY_SECONDS)
  const due = round * EVERY_SECONDS
  if (position < due || position > due + FOR_A_BEAT + SHOWN_SECONDS) return null
  const starts = beatsBetween(due, due + FOR_A_BEAT)[0] ?? due
  const into = position - starts
  if (into < 0 || into > SHOWN_SECONDS) return null
  return {
    key: `title:${song.id}:${round}`,
    text: bareTitle(song.title),
    by: song.artist,
    into,
    // Black and white paper in turn.
    chorus: round % 2 === 1,
    beats: (seconds) => beatsBetween(starts, starts + seconds).map((beat) => beat - starts),
  }
}
