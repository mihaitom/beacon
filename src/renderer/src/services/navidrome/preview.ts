/**
 * Which songs a set of smart playlist rules would pick, worked out from the
 * catalogue Beacon already holds: the editor's live preview, since Navidrome
 * cannot evaluate rules without saving them.
 *
 * An estimate, and it is honest about where. Every rule answers yes, no or
 * "cannot tell" for a song. "Cannot tell" comes from a rule about something
 * a Song does not carry (the album artist and the compilation flag, left
 * off Song on purpose - see subsonic/types.ts on RawSongDetail), from an
 * opaque rule, and from a playlist whose songs are not known. Those songs
 * are counted apart instead of being guessed in or out.
 *
 * Where a Song is thinner than Navidrome's own data, the comparison mirrors
 * Navidrome's SQL (`persistence/criteria_sql.go`) on what there is: the
 * artist is read from its credit string.
 */

import { creditedNames } from '@/services/artistCredits'
import { genresOf } from '@/services/library/songGenres'
import type { Album, Artist, Song } from '@/types/library'
import { fieldDef, type RuleNode, type SmartRules, type TopNode } from './smartRules'

type Verdict = boolean | null

export interface PreviewContext {
  /** Milliseconds, for "in the last N days". */
  now: number
  /** The songs of the playlists rules refer to, by playlist id, where
   * known. A playlist missing here makes its rule "cannot tell". */
  playlistSongs?: ReadonlyMap<string, ReadonlySet<string>>
  /** What the order needs beyond the songs: album artists, editions' years
   * and sort names. Without them the songs' own fields stand in. */
  albums?: readonly Album[]
  artists?: readonly Artist[]
}

export interface Preview {
  /** Certain matches, sorted and cut to the limit. */
  songs: Song[]
  /** Certain matches before the limit. */
  matched: number
  /** Songs the preview cannot place either way. */
  uncertain: number
  /** When nothing matches: the top-level rule (or group) that on its own
   * matches nothing, so the editor can say which one emptied the list. */
  emptiedBy: number | null
}

function lower(values: (string | null | undefined)[]): string[] {
  return values.filter((value): value is string => !!value).map((value) => value.toLowerCase())
}

/** A text field's values, lower case; undefined where a Song cannot say. */
function textValues(song: Song, field: string): string[] | undefined {
  switch (field) {
    case 'title':
      return lower([song.title])
    case 'artist':
      // Already lower case, and both the whole credit and each performer.
      return [...creditedNames(song.artist)]
    case 'album':
      return lower([song.album])
    case 'genre':
      return lower(genresOf(song))
    case 'filetype':
      return lower([song.format])
    default:
      return undefined
  }
}

function numberValue(song: Song, field: string): number | null {
  switch (field) {
    case 'year':
      return song.year
    case 'rating':
      return song.rating
    case 'playcount':
      return song.playCount
    case 'duration':
      return song.duration
    case 'bpm':
      return song.bpm ?? null
    default:
      return null
  }
}

function dateValue(song: Song, field: string): string | null {
  const value = field === 'dateadded' ? song.added : song.lastPlayed
  return value ?? null
}

/** Local midnight the given days before now, as the server counts "in
 * the last": a whole day back, not a 24-hour window. */
function startOfDay(now: number, days: number): number {
  const day = new Date(now)
  day.setHours(0, 0, 0, 0)
  // Whole days, as the server takes them (setDate would round a half).
  day.setDate(day.getDate() - Math.trunc(days))
  return day.getTime()
}

/** A rule's date, YYYY-MM-DD (the only form the editor reads, see
 * smartRules.ts), as local midnight, as the server reads it. */
function dateOf(value: string): number {
  const [year, month, day] = value.split('-').map(Number)
  return new Date(year!, month! - 1, day!).getTime()
}

function judgeText(values: string[], operator: string, wanted: string): boolean {
  const target = wanted.toLowerCase()
  switch (operator) {
    case 'is':
      return values.includes(target)
    case 'isNot':
      return !values.includes(target)
    case 'contains':
      return values.some((value) => value.includes(target))
    case 'notContains':
      return !values.some((value) => value.includes(target))
    case 'startsWith':
      return values.some((value) => value.startsWith(target))
    case 'endsWith':
      return values.some((value) => value.endsWith(target))
    default:
      return false
  }
}

function judgeRule(rule: RuleNode, song: Song, context: PreviewContext): Verdict {
  const field = fieldDef(rule.field)
  if (!field) return null
  const { operator, value } = rule

  if (field.kind === 'playlist') {
    const songs = context.playlistSongs?.get(String(value))
    if (!songs) return null
    return songs.has(song.id) === (operator === 'inPlaylist')
  }

  if (operator === 'isMissing' || operator === 'isPresent') {
    let missing: boolean | undefined
    if (field.kind === 'text') {
      const values = textValues(song, field.key)
      missing = values === undefined ? undefined : values.length === 0
    } else if (field.kind === 'number') {
      missing = numberValue(song, field.key) === null
    }
    if (missing === undefined) return null
    return missing === (operator === 'isMissing')
  }

  switch (field.kind) {
    case 'text': {
      const values = textValues(song, field.key)
      if (values === undefined) return null
      return judgeText(values, operator, String(value))
    }
    case 'number': {
      const actual = numberValue(song, field.key)
      // SQL: a comparison with NULL is never true.
      if (actual === null) return false
      if (operator === 'inTheRange') {
        const [from, to] = value as [number, number]
        return actual >= from && actual <= to
      }
      const wanted = value as number
      if (operator === 'is') return actual === wanted
      if (operator === 'isNot') return actual !== wanted
      if (operator === 'gt') return actual > wanted
      return actual < wanted
    }
    case 'date': {
      const actual = dateValue(song, field.key)
      if (operator === 'inTheLast' || operator === 'notInTheLast') {
        const since = startOfDay(context.now, value as number)
        const within = actual !== null && Date.parse(actual) >= since
        // notInTheLast includes what never happened at all (`IS NULL`).
        return operator === 'inTheLast' ? within : !within
      }
      if (actual === null) return false
      const wanted = dateOf(String(value))
      return operator === 'before' ? Date.parse(actual) < wanted : Date.parse(actual) > wanted
    }
    case 'boolean':
      if (field.key === 'loved') return song.starred === value
      return null
  }
}

function judge(node: TopNode, song: Song, context: PreviewContext): Verdict {
  if (node.type === 'opaque') return null
  if (node.type === 'rule') return judgeRule(node, song, context)
  return combine(node.conjunction, node.children, song, context)
}

/** Three-valued all/any: a definite answer wins over "cannot tell" only
 * where it settles the question on its own. */
function combine(
  conjunction: 'all' | 'any',
  nodes: readonly TopNode[],
  song: Song,
  context: PreviewContext,
): Verdict {
  let unsure = false
  for (const node of nodes) {
    const verdict = judge(node, song, context)
    if (verdict === null) unsure = true
    else if (verdict === (conjunction === 'any')) return verdict
  }
  return unsure ? null : conjunction === 'all'
}

function sortKey(song: Song, field: string): SortKey {
  const def = fieldDef(field)
  if (!def) return null
  switch (def.kind) {
    case 'text':
      return textValues(song, field)?.[0] ?? null
    case 'number':
      return numberValue(song, field)
    case 'date':
      return dateValue(song, field)
    case 'boolean':
      return field === 'loved' ? Number(song.starred) : null
    default:
      return null
  }
}

/** A name as the servers sort it: without accents, and without its article
 * where they leave it out (artists and albums, not titles). */
function orderName(name: string, article: 'without' | 'with'): string {
  const folded = name.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
  return article === 'with'
    ? folded
    : folded.replace(/^(the|el|la|los|las|le|les|os|as|o|a) (?=.)/, '')
}

type SortKey = string | number | null

/** What each song sorts by: the columns of the servers' song lists, an
 * artist's songs going on by album and an album's by track. A year stands in
 * for the release date, which neither a song nor an album has in full. */
function sortKeysFor(field: string, context: PreviewContext): (song: Song) => SortKey[] {
  if (field === 'title') return (song) => [orderName(song.title, 'with')]
  if (field !== 'artist' && field !== 'albumartist' && field !== 'album') {
    return (song) => [sortKey(song, field)]
  }

  const albums = new Map(context.albums?.map((album) => [album.id, album]))
  const artists = new Map(context.artists?.map((artist) => [artist.id, artist]))
  const artistName = (song: Song) => {
    const artist = artists.get(song.artistId)
    return orderName(artist ? artist.sortName || artist.name : song.artist, 'without')
  }

  return (song) => {
    const album = albums.get(song.albumId)
    const name = orderName(album ? album.sortName || album.name : song.album, 'without')
    const track = [song.discNumber ?? 0, song.trackNumber ?? 0]
    if (field === 'album') {
      return [name, song.albumId, ...track, artistName(song), song.title.toLowerCase()]
    }
    const by =
      field === 'albumartist' && album ? orderName(album.artist, 'without') : artistName(song)
    const released = album?.reissueYear ?? album?.originalYear ?? album?.year ?? song.year ?? 0
    return [by, name, released, ...track]
  }
}

function compareKeys(left: SortKey[], right: SortKey[], direction: number): number {
  for (const [i, a] of left.entries()) {
    const b = right[i]!
    if (a === b) continue
    // Songs without a value go last either way.
    if (a === null || b === null) return a === null ? 1 : -1
    return (a < b ? -1 : 1) * direction
  }
  return 0
}

/** Stable while the rules are being edited, so "random" does not reshuffle
 * the preview on every keystroke. */
function scatter(id: string): number {
  let hash = 0
  for (let i = 0; i < id.length; i++) hash = (hash * 31 + id.charCodeAt(i)) | 0
  return hash
}

function sorted(songs: Song[], rules: SmartRules, context: PreviewContext): Song[] {
  // Navidrome's own default when nothing is given.
  const sort =
    rules.sort && 'field' in rules.sort ? rules.sort : { field: 'title', descending: false }
  if (sort.field === 'random') return [...songs].sort((a, b) => scatter(a.id) - scatter(b.id))
  const direction = sort.descending ? -1 : 1
  const keysOf = sortKeysFor(sort.field, context)
  return songs
    .map((song) => ({ song, keys: keysOf(song) }))
    .sort((a, b) => compareKeys(a.keys, b.keys, direction))
    .map(({ song }) => song)
}

export function previewRules(
  rules: SmartRules,
  catalogue: readonly Song[],
  context: PreviewContext,
): Preview {
  const matches: Song[] = []
  let uncertain = 0
  for (const song of catalogue) {
    const verdict = combine(rules.conjunction, rules.children, song, context)
    if (verdict === true) matches.push(song)
    else if (verdict === null) uncertain++
  }

  let emptiedBy: number | null = null
  if (matches.length === 0 && uncertain === 0) {
    const culprit = rules.children.find(
      (node) => !catalogue.some((song) => judge(node, song, context) !== false),
    )
    emptiedBy = culprit?.key ?? null
  }

  const ordered = sorted(matches, rules, context)
  return {
    songs: rules.limit !== null ? ordered.slice(0, rules.limit) : ordered,
    matched: matches.length,
    uncertain,
    emptiedBy,
  }
}
