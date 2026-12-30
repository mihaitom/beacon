import type { LyricNow } from './lyricLayer'
import type { LogoDrawing } from './lyricLogo'

// How often a song nobody sings along to says what it is, and for how long.
const EVERY_SECONDS = 45
const SHOWN_SECONDS = 7
// It waits this long for a beat to start on.
const FOR_A_BEAT = 3

// The last picture: how long before the end it comes, how much of that has to
// be left once the singing is over, and how long before it the title no longer
// comes back.
const CLOSING_SECONDS = 13
const LEAST_CLOSING = 7
const NO_TITLE_BEFORE = 20
// Nothing to look back on yet.
const LEAST_SONG = 60

const EDITION = String.raw`(?:feat|ft|featuring|with|remaster|remastered|version|edit|mix|remix|live|mono|stereo|bonus|deluxe|explicit)\b`

/** A title without what only tells editions of it apart. */
export function bareTitle(title: string): string {
  const bare = title
    .replace(new RegExp(String.raw`\s*[([][^)\]]*\b${EDITION}[^)\]]*[)\]]`, 'gi'), '')
    .replace(new RegExp(String.raw`\s+[-–]\s+[^-–]*\b${EDITION}.*$`, 'i'), '')
    .trim()
  return bare || title
}

/** When the last picture of a song begins; null for one sung to the end.
 * `sungUntil`: when its singing is over. */
function closingAt(duration: number, sungUntil: number): number | null {
  if (!(duration >= LEAST_SONG)) return null
  const at = Math.max(duration - CLOSING_SECONDS, sungUntil)
  return duration - at >= LEAST_CLOSING ? at : null
}

/** The song's last picture, once it is time for it: title and artist, or the
 * artist's logo where there is one. */
export function closingLine(
  song: { id: string; title: string; artist: string },
  position: number,
  duration: number,
  sungUntil = 0,
  beatsBetween: (from: number, to: number) => number[] = () => [],
): LyricNow | null {
  const due = closingAt(duration, sungUntil)
  if (due === null || position < due) return null
  const starts = beatsBetween(due, due + FOR_A_BEAT)[0] ?? due
  if (position < starts) return null
  return {
    key: `closing:${song.id}`,
    text: bareTitle(song.title),
    by: song.artist,
    into: position - starts,
    chorus: false,
    beats: (seconds) => beatsBetween(starts, starts + seconds).map((beat) => beat - starts),
    ends: duration - position,
  }
}

/** The song's title as a line to letter, at its start and now and then after
 * that; null in between. */
export function titleLine(
  song: { id: string; title: string; artist: string },
  position: number,
  beatsBetween: (from: number, to: number) => number[] = () => [],
  duration = 0,
): LyricNow | null {
  const round = Math.floor(position / EVERY_SECONDS)
  const due = round * EVERY_SECONDS
  const closing = closingAt(duration, 0)
  if (closing !== null && due > closing - NO_TITLE_BEFORE) return null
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
    opens: round === 0,
    beats: (seconds) => beatsBetween(starts, starts + seconds).map((beat) => beat - starts),
  }
}

// The first title waits this long for a logo still on its way.
const FOR_THE_LOGO = 0.8

/** The line being sung, or the title while there is none. The song's last
 * picture goes first: a last line can come without an end. That one and the
 * title at the start have the artist's logo, `undefined` while it loads. */
export function wordsToLetter(
  lyric: LyricNow | null,
  title: LyricNow | null,
  logo: LogoDrawing | null | undefined,
): LyricNow | null {
  if (title?.ends !== undefined) return { ...title, logo }
  if (lyric?.text) return lyric
  if (!title?.opens) return title ?? lyric
  if (logo === undefined && (title.into ?? 0) < FOR_THE_LOGO) return lyric
  return { ...title, logo }
}
