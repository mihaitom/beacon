import type { StructuredLyrics } from '@/services/subsonic/types'

/** When the singing gets to a place in a line's text: a word, or a syllable
 * of one. */
export interface SungFrom {
  /** The index in the text. */
  from: number
  /** Seconds, on the song's clock like the line's own. */
  time: number
}

export interface LyricLine {
  time: number
  text: string
  /** In order; only where the source times its words. */
  words?: SungFrom[]
  /** When its last word is over, or begins where the source does not say;
   * along with `words`. The next line may have begun by then. */
  ends?: number
}

export interface ParsedLyrics {
  synced: boolean
  lines: LyricLine[]
  /** Songwriter/producer credits some sources put at the top of a sheet —
   * kept out of `lines` and shown next to the source instead (see
   * splitOffCredits). Empty for the vast majority of lyrics. */
  credits: string[]
}

// One leading LRC timestamp tag. Matched in a loop (not a single regex over
// the whole line) because a line can carry more than one tag — LRC's
// convention for a repeated line (e.g. a chorus) is `[00:10.00][00:40.00]text`,
// one shared line of text sung at several timestamps.
//
// The trailing `-N` is a suffix some sources append (`[00:00.00-1]`, seen
// in the wild 2026-08-27). Whatever it numbers, the timestamp in front of
// it is a perfectly ordinary one — and refusing to match it was worse than
// ignoring it: the line then counted as untimed and kept the whole tag as
// part of its text, which is how "[00:00.00-1] 作词 : ..." ended up on
// screen as if it were a lyric.
//
// Minutes are 1-3 digits, not exactly 2: a track past an hour, or a source
// that writes them unpadded, is still a valid timestamp.
//
// Some have a colon before the fraction too ([00:10:50] is 10.5 seconds, not
// an hour's notation) or spaces around the tags.
const LEADING_TAG = /^\s*\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?(?:-\d+)?\]/

// The headers known by name, which an untimed sheet would show as lyrics. Not
// any tag: "[Chorus: Both]" belongs to the words.
const HEADER = /^\[(?:ti|ar|al|au|by|re|ve|length|offset|la|lang|tool):.*\]$/i

function isPlainLine(line: string): boolean {
  return line.length > 0 && !HEADER.test(line)
}

// lrc.red's word times: `<00:08.90>it's <00:09.24>me <00:10.34>`, the last
// one being where the line ends.
const WORD_TAG = /<(\d{1,3}):(\d{2})(?:\.(\d{1,3}))?>/g

function seconds(minutes: string, whole: string, fraction?: string): number {
  // LRC's fraction is centiseconds (2 digits) by convention, though some
  // sources emit 3 (milliseconds) — pad/truncate to milliseconds either
  // way before dividing, rather than assuming a fixed digit count.
  const millis = fraction ? Number(fraction.padEnd(3, '0').slice(0, 3)) : 0
  return Number(minutes) * 60 + Number(whole) + millis / 1000
}

/** Spaces a line must not break at: no-break, figure and narrow no-break.
 * NetEase separates the words of some sheets with nothing else (401 of them
 * against 30 plain spaces in one, measured 2026-10-10), and a line made of
 * them is one unbreakable word to the browser - it ran off the side of the
 * lyrics panel instead of wrapping. */
const NON_BREAKING_SPACE = /[\u00a0\u2007\u202f]/g

// Cyrillic letters that look just like Latin ones, each above its twin.
const CYRILLIC_TWINS = 'асеорхуіјѕАВЕКМНОРСТХІЈЅ'
const LATIN_TWINS = 'aceopxyijsABEKMHOPCTXIJS'
const LETTERS = /\p{L}+/gu

/** Some sheets have Cyrillic letters in the middle of Latin words ("mak\u0435";
 * 67 of 48,000 cached lines, 2027-01-01). A font without them shows the
 * word, or in Strange Attractors the whole line, in another one. Changed
 * only inside such words, and everywhere in a line that is Latin but for
 * them, so real Cyrillic stays. One letter for one: the places of `words`
 * stay right. */
function withoutCyrillicTwins(value: string): string {
  if (!/\p{Script=Cyrillic}/u.test(value)) return value
  const cyrillic = value.match(/\p{Script=Cyrillic}/gu)!
  const allTwins = (letters: string[]) => letters.every((letter) => CYRILLIC_TWINS.includes(letter))
  const latinLine = /\p{Script=Latin}/u.test(value) && allTwins(cyrillic)
  return value.replace(LETTERS, (word) => {
    const foreign = word.match(/\p{Script=Cyrillic}/gu)
    if (!foreign || !allTwins(foreign)) return word
    if (!latinLine && !/\p{Script=Latin}/u.test(word)) return word
    return word.replace(
      /\p{Script=Cyrillic}/gu,
      (letter) => LATIN_TWINS[CYRILLIC_TWINS.indexOf(letter)]!,
    )
  })
}

/** A lyric's text as it is shown: plain spaces, trimmed, in one alphabet. */
function lyricText(value: string): string {
  return withoutCyrillicTwins(value.replace(NON_BREAKING_SPACE, ' ')).trim()
}

/** Lines parsed before the above existed, or before word times in a file were
 * read, as the lyrics cache still holds them, brought up to how they are
 * parsed now. */
export function withCleanText(lines: LyricLine[]): LyricLine[] {
  return withSoundWords(
    lines.map((line) =>
      line.words ? { ...line, text: lyricText(line.text) } : timedLine(line.time, line.text),
    ),
  )
}

/** One line and its text as a source has it, its words' times included. */
function timedLine(time: number, tagged: string): LyricLine {
  const { text, words, ends } = wordTimed(tagged)
  return words.length ? { time, text, words, ends } : { time, text }
}

function parseLine(line: string): LyricLine[] {
  let rest = line
  const times: number[] = []
  let match: RegExpExecArray | null
  while ((match = LEADING_TAG.exec(rest))) {
    times.push(seconds(match[1]!, match[2]!, match[3]))
    rest = rest.slice(match[0].length)
  }
  const { text, words, ends } = wordTimed(rest)
  if (!words.length) return times.map((time) => ({ time, text }))
  // Told for the first of several times a line is sung at.
  return times.map((time) => ({
    time,
    text,
    words: words.map((word) => ({ ...word, time: word.time - times[0]! + time })),
    ends: ends - times[0]! + time,
  }))
}

function wordTimed(tagged: string): { text: string; words: SungFrom[]; ends: number } {
  let plain = ''
  let read = 0
  const marks: SungFrom[] = []
  for (const match of tagged.matchAll(WORD_TAG)) {
    plain += tagged.slice(read, match.index)
    read = match.index + match[0].length
    marks.push({ from: plain.length, time: seconds(match[1]!, match[2]!, match[3]) })
  }
  plain += tagged.slice(read)
  const text = lyricText(plain)
  const cut = plain.length - plain.trimStart().length
  const words: SungFrom[] = []
  for (const { from, time } of marks) {
    let start = Math.max(0, from - cut)
    while (text[start] === ' ') start++
    if (start >= text.length) continue
    if (words.at(-1)?.from === start) words.pop()
    words.push({ from: start, time })
  }
  return { text, words, ends: marks.at(-1)?.time ?? 0 }
}

// Rounding is no reason to give up on a line.
const WORDS_EARLY_SECONDS = 0.5

/** Without the word times that cannot be right: those running backwards or
 * from before their line. The line's own time still holds. Running on into
 * the next line is right where two are sung at once. */
function withSoundWords(lines: LyricLine[]): LyricLine[] {
  return lines.map((line) => {
    if (!line.words) return line
    const sound = line.words.every(
      ({ time }, k) => time >= (line.words![k - 1]?.time ?? line.time - WORDS_EARLY_SECONDS),
    )
    return sound ? line : { time: line.time, text: line.text }
  })
}

/** Parses the raw string /lyrics/auto returns — LRC-formatted
 * (`[mm:ss.xx]text`, one or more leading tags per line) when a synced match
 * was found, otherwise plain text. Nothing in the API response says which;
 * this is the detection. Non-timestamp LRC metadata lines (`[ar:Artist]`,
 * `[ti:Title]`, ...) simply produce no tag match and are dropped once real
 * timed lines exist — same as any other unmatched line. */
export function parseLyrics(raw: string): ParsedLyrics {
  const rawLines = raw.split(/\r?\n/)
  const synced = rawLines.flatMap(parseLine)

  if (synced.length > 0) {
    const lines = withSoundWords(synced.sort((a, b) => a.time - b.time))
    return { synced: true, ...splitOffCredits(lines, true) }
  }

  const plain = rawLines.map(lyricText).filter(isPlainLine)
  return {
    synced: false,
    ...splitOffCredits(
      plain.map((text) => ({ time: 0, text })),
      false,
    ),
  }
}

/** Credits some providers put at the top of a lyric sheet: "作曲 : ...",
 * "制作人 : ...", "Written by ...". NetEase does it on essentially every
 * song (verified 2026-08-27 across four).
 *
 * They are timed at the very start and packed together — four of them on
 * "Bohemian Rhapsody" between 0.000s and 0.075s, so each would be on
 * screen for 25 milliseconds before the next replaced it. Unreadable in
 * the karaoke flow, and they are the songwriters, composer and producer
 * being named, so they are moved rather than dropped: out of the lines
 * and in beside the source, where they stay legible for as long as the
 * song plays.
 *
 * Only ever taken from the *front* of a sheet, stopping at the first line
 * that is actually sung: a colon or the word "by" can legitimately appear
 * in a lyric, and no rule here should be able to pull real lines out of
 * the middle of a song. */
const CREDIT_PREFIX = /^\s*(?:[^:\s][^:]{0,29})\s:\s/
// The roles such a line names. French puts a space before every colon, and
// duets name the singer that way: "Elle me dit : viens danser".
const CREDIT_ROLE = new RegExp(
  '^\\s*(?:[^:]{0,20}(?:' +
    '作词|作詞|填词|填詞|作曲|编曲|編曲|制作|製作|监制|監製|' +
    '出品|发行|發行|企划|企劃|统筹|統籌|混音|母带|母帶|录音|錄音|' +
    '和声|和聲|配唱|吉他|贝斯|貝斯|鼓|键盘|鍵盤|钢琴|鋼琴|弦乐|弦樂|[词詞曲]' +
    ')[^:]{0,20}|(?:[a-z/&,.-]+\\s+){0,3}(?:' +
    'producers?|composers?|lyricists?|lyrics?|songwriters?|writers?|arrangers?|' +
    'arrangement|engineers?|mix(?:er|ing)?|mastering|publishers?|music|guitars?|bass|' +
    'drums|piano|keyboards?|strings|(?:backing|background)\\s+vocals?' +
    '))\\s:\\s',
  'i',
)
const CREDIT_BY =
  /^\s*(?:lyrics?|music|composed|written|arranged|produced|mixed|mastered|vocals?)\s+by\b/i

// Any other role counts only where the block of them sits: nobody sings yet
// in the first second of a timed sheet.
const CREDITS_UNTIL_S = 1
// Lines spread further than this are sung, whatever they look like.
const CREDITS_SPAN_S = 30

function isCreditLine({ text, time }: LyricLine, synced: boolean): boolean {
  return (
    CREDIT_ROLE.test(text) ||
    CREDIT_BY.test(text) ||
    (synced && time < CREDITS_UNTIL_S && CREDIT_PREFIX.test(text))
  )
}

/** Merges credits naming the same people under one line: a song written
 * and composed by the same person arrives as two lines with identical
 * halves after the colon ("作词 : X", "作曲 : X"), which reads as a
 * duplicate. Both roles are kept — they are what the credit is for — so
 * the result is "作词/作曲 : X" rather than either one dropped. */
function mergeSameCredits(credits: string[]): string[] {
  const byValue = new Map<string, { roles: string[]; whole: string }>()
  for (const credit of credits) {
    const separator = credit.indexOf(' : ')
    if (separator === -1) {
      if (!byValue.has(credit)) byValue.set(credit, { roles: [], whole: credit })
      continue
    }
    const role = credit.slice(0, separator).trim()
    const value = credit.slice(separator + 3).trim()
    const existing = byValue.get(value)
    if (existing) {
      if (!existing.roles.includes(role)) existing.roles.push(role)
    } else {
      byValue.set(value, { roles: [role], whole: credit })
    }
  }
  return [...byValue.entries()].map(([value, { roles, whole }]) =>
    roles.length > 0 ? `${roles.join('/')} : ${value}` : whole,
  )
}

function splitOffCredits(
  lines: LyricLine[],
  synced: boolean,
): { lines: LyricLine[]; credits: string[] } {
  let count = 0
  while (count < lines.length && isCreditLine(lines[count]!, synced)) count += 1
  const spread = count > 0 && lines[count - 1]!.time - lines[0]!.time > CREDITS_SPAN_S
  if (count === 0 || (spread && !lines.slice(count).some((line) => line.text)))
    return { lines, credits: [] }
  // A sheet that is credits all the way down is one some sources return
  // for a song they have no words for (NetEase does, verified 2026-08-27).
  // Emptying it out is right: two names are not a lyric sheet, and the
  // caller treats "no lines" as nothing found, which is the truth.
  return {
    lines: lines.slice(count),
    credits: mergeSameCredits(lines.slice(0, count).map((line) => line.text)),
  }
}

/** Lyrics read out of a file's own tags arrive with the tag's structure
 * still in them: the last line is the frame's NUL terminator, which every
 * server tested passes straight through (Navidrome and Jellyfin alike,
 * checked against both on 2026-08-27). Stripped here rather than in one
 * server's adapter, since the cause is the tag, not the server.
 *
 * What is left of that line — nothing — is deliberately kept as a line of
 * its own. A timed lyric line with no text is how LRC says "nobody is
 * singing from here on", and providers emit them mid-song for
 * instrumental breaks (seen in lrclib's and NetEase's own sheets).
 * Dropping them would leave the previous line highlighted through the
 * whole gap: in "Blinding Lights", a single "Yeah" would stay lit from
 * 0:13 to 0:27.
 *
 * replaceAll over a regex on purpose — a literal NUL inside a regex is
 * exactly what no-control-regex exists to flag. */
function withoutNul(value: string): string {
  return value.replaceAll('\u0000', '')
}

/** Converts OpenSubsonic's getLyricsBySongId.view shape (already split
 * into lines with millisecond timestamps) into the same ParsedLyrics
 * shape parseLyrics() produces from raw LRC text, so the rest of the app
 * doesn't need to care which source a song's lyrics came from. */
export function fromStructuredLyrics(lyrics: StructuredLyrics): ParsedLyrics {
  if (lyrics.synced) {
    const lines = lyrics.line
      .filter((line): line is { start: number; value: string } => line.start != null)
      .map((line) => timedLine(line.start / 1000, withoutNul(line.value)))
    // Nothing but blanks is not a lyric sheet — answering with those would
    // stop the caller from falling back to a third-party lookup (see
    // stores/lyrics.ts) and leave an empty panel instead.
    if (!lines.some((line) => line.text.length > 0)) {
      return { synced: true, lines: [], credits: [] }
    }
    // Lyrics copied into a file's tags carry whatever the source put at the
    // top, credits included.
    const sorted = withSoundWords(lines.sort((a, b) => a.time - b.time))
    return { synced: true, ...splitOffCredits(sorted, true) }
  }
  const lines = lyrics.line
    .map((line) => lyricText(withoutNul(line.value)))
    .filter(isPlainLine)
    .map((text) => ({ time: 0, text }))
  return { synced: false, ...splitOffCredits(lines, false) }
}
