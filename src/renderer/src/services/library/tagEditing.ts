import { isMobileWebNow } from '@/composables/useIsMobileWeb'
import { splitCredit } from '@/services/artistCredits'
import { useAuthStore } from '@/stores/auth'
import type {
  MatchFile,
  TagChangeRequest,
  TagFields,
  TagFile,
  TagSaveRequest,
  TagValueChange,
  TagWarningKind,
} from '@/services/connect/tagging'
import { canDeleteFromOwnLibrary } from './songDeletion'

/**
 * What editing tags comes down to, without a component: whose songs may be
 * edited, what an album's files have in common, and which of the values
 * typed or taken from MusicBrainz are a change to a file at all
 * (docs/plans/tagging.md).
 *
 * Edits are kept apart from the files and only laid over them here. A file
 * read again after somebody else changed it then keeps what was typed.
 */

/** Whether the signed-in account edits tags at all: an administrator of
 * the own library, in the desktop shell. */
export function editsTags(): boolean {
  return useAuthStore().administersOwnLibrary && !isMobileWebNow()
}

/** Whether it may edit these songs' or albums' tags: only what it could
 * also delete, so nothing of another server. */
export function canEditTags(ids: readonly string[]): boolean {
  return editsTags() && canDeleteFromOwnLibrary(ids)
}

/** Fields that hold one entry per value. The others are one text. */
const SEVERAL: ReadonlySet<string> = new Set([
  'artists',
  'albumartists',
  'genre',
  'label',
  'isrc',
  'releasetype',
  'mb_artist',
  'mb_albumartist',
])

export function holdsSeveral(field: string): boolean {
  return SEVERAL.has(field)
}

const NUMBERS: ReadonlySet<string> = new Set(['track', 'tracktotal', 'disc', 'disctotal'])
const DATES: ReadonlySet<string> = new Set(['date', 'originaldate'])

/** Values as they are written: no stray whitespace, none empty, none twice. */
export function cleanValues(field: string, values: readonly string[]): string[] {
  const clean = values.map((value) => {
    const text = value.normalize('NFC').trim()
    // The one field whose line breaks mean something.
    if (field === 'comment') return text.replace(/\r\n?/g, '\n')
    return text.replace(/\s+/g, ' ')
  })
  return [...new Set(clean.filter(Boolean))]
}

function comparable(field: string, value: string): string {
  // "03" and "3" are one number, and rewriting a file for it is no gain.
  if (NUMBERS.has(field) && /^\d+$/.test(value)) return String(Number(value))
  return field.startsWith('mb_') ? value.toLowerCase() : value
}

export function sameValues(
  field: string,
  a: readonly string[] = [],
  b: readonly string[] = [],
): boolean {
  const left = cleanValues(field, a)
  const right = cleanValues(field, b)
  return (
    left.length === right.length &&
    left.every((value, i) => comparable(field, value) === comparable(field, right[i]!))
  )
}

/** Of the wanted values, those the file does not have already. */
export function changedFields(current: TagFields, wanted: TagFields): TagFields {
  const changed: TagFields = {}
  for (const [field, values] of Object.entries(wanted)) {
    if (!sameValues(field, current[field], values)) changed[field] = cleanValues(field, values)
  }
  return changed
}

/** What the files of an album have in a field: the value they share, or
 * that they differ. */
export function sharedValues(
  files: readonly TagFile[],
  field: string,
): { values: string[]; various: boolean } {
  const [first, ...rest] = files
  const values = first?.fields[field] ?? []
  const various = rest.some((file) => !sameValues(field, file.fields[field], values))
  return { values: various ? [] : values, various }
}

export type FieldProblem = '' | 'number' | 'date' | 'mbid'

const MBID = /[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}/i
const WHOLE_MBID = new RegExp(`^${MBID.source}$`, 'i')

/** What is wrong with a value typed into a field, '' when nothing is. */
export function fieldProblem(field: string, values: readonly string[]): FieldProblem {
  const clean = cleanValues(field, values)
  if (NUMBERS.has(field)) return clean.every((v) => /^\d{1,4}$/.test(v)) ? '' : 'number'
  if (DATES.has(field)) {
    const valid = (v: string): boolean =>
      /^\d{4}(-(0[1-9]|1[0-2])(-(0[1-9]|[12]\d|3[01]))?)?$/.test(v)
    return clean.every(valid) ? '' : 'date'
  }
  if (field.startsWith('mb_')) return clean.every((v) => WHOLE_MBID.test(v)) ? '' : 'mbid'
  return ''
}

export function hasProblem(edits: TagFields): boolean {
  return Object.entries(edits).some(([field, values]) => fieldProblem(field, values) !== '')
}

/** The library's own separators (library/internal/tags, artistSeparators). */
const CREDIT_SEPARATORS = / \/ | feat\. | feat | ft\. | ft |; /i

/** The artists a printed credit names, one each. "&" and "," only part
 * artists the library knows, since names hold both. */
export function creditedArtists(
  printed: string,
  knownArtists: ReadonlyMap<string, string>,
): string[] {
  return cleanValues(
    'artists',
    printed
      .split(CREDIT_SEPARATORS)
      .flatMap((part) => splitCredit(part, knownArtists).map((piece) => piece.name)),
  )
}

interface CreditFields {
  printed: string
  single: string
  sort: string
  ids: string
}

const CREDITS: readonly CreditFields[] = [
  { printed: 'artist', single: 'artists', sort: 'artistsort', ids: 'mb_artist' },
  {
    printed: 'albumartist',
    single: 'albumartists',
    sort: 'albumartistsort',
    ids: 'mb_albumartist',
  },
]

/**
 * What a hand-edited artist takes along. The library reads the list of
 * artists before the printed one, and names an artist by its MusicBrainz
 * id: left as they were, both would keep the old artist in effect. So a
 * new printed artist brings its own list and drops the ids and the sort
 * name, unless those were edited as well.
 */
export function withCredits(
  current: TagFields,
  edits: TagFields,
  knownArtists: ReadonlyMap<string, string>,
): TagFields {
  const out = { ...edits }
  for (const { printed, single, sort, ids } of CREDITS) {
    const printedChanged =
      !!edits[printed] && !sameValues(printed, current[printed], edits[printed])
    const singleChanged = !!edits[single] && !sameValues(single, current[single], edits[single])
    if (printedChanged) {
      out[single] ??= creditedArtists(edits[printed]!.join('; '), knownArtists)
      out[sort] ??= []
    }
    if (printedChanged || singleChanged) out[ids] ??= []
  }
  return out
}

/** Fields decided on together: an artist's name, list and ids say one
 * thing, and ids of two releases in one file say nothing. */
export const FIELD_GROUPS: readonly { key: string; fields: readonly string[] }[] = [
  { key: 'title', fields: ['title'] },
  { key: 'artist', fields: ['artist', 'artists', 'artistsort', 'mb_artist'] },
  { key: 'album', fields: ['album'] },
  {
    key: 'albumartist',
    fields: ['albumartist', 'albumartists', 'albumartistsort', 'mb_albumartist'],
  },
  { key: 'track', fields: ['track', 'tracktotal'] },
  { key: 'disc', fields: ['disc', 'disctotal'] },
  { key: 'discsubtitle', fields: ['discsubtitle'] },
  { key: 'date', fields: ['date'] },
  { key: 'originaldate', fields: ['originaldate'] },
  { key: 'genre', fields: ['genre'] },
  { key: 'titlesort', fields: ['titlesort'] },
  { key: 'albumsort', fields: ['albumsort'] },
  { key: 'albumversion', fields: ['albumversion'] },
  { key: 'label', fields: ['label'] },
  { key: 'catalognumber', fields: ['catalognumber'] },
  { key: 'barcode', fields: ['barcode'] },
  { key: 'isrc', fields: ['isrc'] },
  { key: 'media', fields: ['media'] },
  { key: 'releasecountry', fields: ['releasecountry'] },
  { key: 'releasestatus', fields: ['releasestatus'] },
  { key: 'releasetype', fields: ['releasetype'] },
  { key: 'compilation', fields: ['compilation'] },
  { key: 'comment', fields: ['comment'] },
  { key: 'mbids', fields: ['mb_recording', 'mb_releasetrack', 'mb_release', 'mb_releasegroup'] },
  { key: 'acoustid', fields: ['acoustid'] },
]

const GROUP_OF = new Map(FIELD_GROUPS.flatMap(({ key, fields }) => fields.map((f) => [f, key])))
const FIELD_ORDER = new Map(
  FIELD_GROUPS.flatMap(({ fields }) => [...fields]).map((field, i) => [field, i]),
)

/** The group a field is ticked with; a field this app does not know yet
 * stands for itself. */
export function groupOf(field: string): string {
  return GROUP_OF.get(field) ?? field
}

export function inFieldOrder(fields: readonly string[]): string[] {
  const at = (field: string): number => FIELD_ORDER.get(field) ?? FIELD_ORDER.size
  return [...fields].sort((a, b) => at(a) - at(b))
}

/** What makes a file another song than its tags say: the new values, and
 * nothing left of the old song. Without new ones the tags are emptied. A
 * comment is somebody's own. */
export function replacingChange(file: TagFile, fields: TagFields = {}): FileChange {
  const old = Object.keys(file.fields).filter((field) => field !== 'comment')
  const wanted = { ...Object.fromEntries(old.map((field) => [field, []])), ...fields }
  const changed = changedFields(file.fields, wanted)
  const names = inFieldOrder(Object.keys(changed))
  return {
    file,
    whole: true,
    loose: names,
    fields: names.map((name) => ({
      name,
      before: file.fields[name] ?? [],
      after: changed[name]!,
    })),
  }
}

/** A field's values as one text, for the fields that are one. */
export function valueText(values: readonly string[] = []): string {
  return values.join('; ')
}

/** A song's artist where that is not the album's, whose page says it once: in
 * every row it would only take the place of the titles. */
export function ownArtist({ fields }: TagFile, album = ''): string {
  const artist = valueText(fields.artist)
  return [album, valueText(fields.albumartist)].includes(artist) ? '' : artist
}

/** The edits with one more: typing the old value back undoes it. Compared
 * to the letter, or a space typed between two words would vanish. */
export function withEdit(
  edits: TagFields,
  field: string,
  values: string[] | null,
  original: readonly string[] | null = null,
): TagFields {
  const { [field]: _, ...others } = edits
  if (!values || (original && valueText(values) === valueText(original))) return others
  // Edited as one text, several names stay several.
  const wereSeveral = (original?.length ?? 0) > 1 && field !== 'comment' && !holdsSeveral(field)
  const [text = ''] = values
  return { ...others, [field]: wereSeveral && values.length === 1 ? text.split('; ') : values }
}

/** Everything decided about an album, laid over its files. */
export interface TagEdits {
  /** Typed for the whole album. */
  album: TagFields
  /** Typed for one song, by id. */
  songs: Record<string, TagFields>
  /** What MusicBrainz has, by song id. */
  matched: Record<string, TagFields>
  /** Groups of the match that are not taken. */
  unticked: ReadonlySet<string>
  /** The match is only to fill in what is missing. Groups that would replace
   * a value are unticked then; this is about what does not go beside it. */
  onlyMissing?: boolean
  /** The songs are to become one album: what makes them one goes beside values
   * of another edition too. */
  joins?: boolean
}

/** What is taken from the match for a file. An empty list is a value
 * MusicBrainz lacks, not one to remove. */
function takenFields(file: TagFile, edits: TagEdits): TagFields {
  const match = edits.matched[file.id]
  if (!match) return {}
  const taken = Object.fromEntries(
    Object.entries(match).filter(
      ([field, values]) => values.length > 0 && !edits.unticked.has(groupOf(field)),
    ),
  )
  return withoutOld(
    file,
    edits.onlyMissing ? besideOld(file, taken, match, edits.joins) : taken,
    edits,
  )
}

/** Fields that differ from one edition of an album to the next, and when a
 * file is of another one than the match: as the library has it
 * (library/internal/importing/edition.go). */
const EDITION: readonly string[] = [
  'mb_release',
  'mb_releasetrack',
  'date',
  'tracktotal',
  'disctotal',
  'discsubtitle',
  'media',
  'barcode',
  'catalognumber',
  'label',
  'releasecountry',
  'releasestatus',
  'albumversion',
]

/** Barcodes or catalogue numbers without what is only written in some
 * places: "CK 64935" and "ck-64935", the zeros in front. */
function codes(values: readonly string[] = []): string[] {
  const bare = (code: string): string =>
    code
      .replace(/[^\p{L}\p{Nd}]/gu, '')
      .toLowerCase()
      .replace(/^0+/, '')
  return values.map(bare).filter(Boolean)
}

function isOtherEdition(has: TagFields, match: TagFields): boolean {
  if (has.mb_release?.length && !sameValues('mb_release', has.mb_release, match.mb_release)) {
    return true
  }
  return ['barcode', 'catalognumber'].some((field) => {
    const [mine, theirs] = [codes(has[field]), codes(match[field])]
    // One release can have several, of which a file names one.
    return mine.length > 0 && theirs.length > 0 && !mine.some((code) => theirs.includes(code))
  })
}

/**
 * The match of a shop with the ids the files have, both by file: where it has
 * their barcode, it is the release they name, and nothing they say of that is
 * of another edition. As it was where they name several, or it has ids of its
 * own (library/internal/importing/edition.go, Named).
 */
export function withKnownIds(
  files: readonly TagFile[],
  matched: Record<string, TagFields>,
): Record<string, TagFields> {
  const pairs = files
    .map(({ id, fields }) => ({ id, has: fields, match: matched[id] ?? {} }))
    .filter(({ match }) => Object.keys(match).length > 0)
  const naming = pairs.filter(({ has }) => cleanValues('mb_release', has.mb_release ?? []).length)
  const release = naming[0]?.has.mb_release
  const shares = ({ has, match }: (typeof pairs)[number]): boolean =>
    codes(has.barcode).some((code) => codes(match.barcode).includes(code))
  const isOther = (pair: (typeof pairs)[number]): boolean =>
    !!pair.match.mb_release?.length ||
    (codes(pair.has.barcode).length > 0 && codes(pair.match.barcode).length > 0 && !shares(pair))
  if (
    !release ||
    !naming.some(shares) ||
    pairs.some(isOther) ||
    !naming.every(({ has }) => sameValues('mb_release', has.mb_release, release))
  ) {
    return matched
  }
  const group = naming.find(({ has }) => has.mb_releasegroup?.length)?.has.mb_releasegroup
  const known = pairs.map(({ id, has, match }) => {
    // Its track's as long as it is that song.
    const isSong = sameName(valueText(has.title), valueText(match.title))
    const track = isSong ? has.mb_releasetrack : undefined
    const ids = {
      mb_release: release,
      ...(group ? { mb_releasegroup: group } : {}),
      ...(track?.length ? { mb_releasetrack: track } : {}),
    }
    return [id, { ...match, ...ids }]
  })
  return { ...matched, ...Object.fromEntries(known) }
}

/** Without what is filled in beside a value that stays and says something
 * else: details of an edition beside another one's. */
function besideOld(file: TagFile, taken: TagFields, match: TagFields, joins = false): TagFields {
  const then = { ...file.fields, ...taken }
  const isOther = (field: string): boolean =>
    !!then[field]?.length && !sameValues(field, then[field], match[field])
  const wrong = new Set([
    ...(isOtherEdition(then, match) ? EDITION : []),
    ...(isOther('albumartist') ? ['compilation'] : []),
    ...(isOther('disc') ? ['discsubtitle'] : []),
  ])
  return Object.fromEntries(
    Object.entries(taken).filter(
      ([field]) =>
        !wrong.has(field) ||
        file.fields[field]?.length ||
        (joins && JOINING_GROUPS.includes(groupOf(field))),
    ),
  )
}

/** What goes with names: ids, sort names, and whether it is a compilation. */
const OF_NAMES: readonly { names: readonly string[]; with: readonly string[] }[] = [
  { names: ['artist'], with: ['artistsort', 'mb_artist'] },
  { names: ['albumartist'], with: ['albumartistsort', 'mb_albumartist', 'compilation'] },
  { names: ['title'], with: ['titlesort'] },
  { names: ['album'], with: ['albumsort'] },
  { names: ['title', 'artist'], with: ['mb_recording'] },
  { names: ['album', 'albumartist'], with: ['mb_releasegroup'] },
  { names: [], with: ['mb_release', 'mb_releasetrack'] },
]

/** "JAY Z" is "Jay-Z". */
function sameName(a: string, b: string): boolean {
  const bare = (name: string): string =>
    name
      .normalize('NFKD')
      .replace(/[^\p{L}\p{N}]/gu, '')
      .toLowerCase()
  return bare(a) || bare(b) ? bare(a) === bare(b) : a === b
}

/** Also takes away what the match does not say and is of another song or
 * album: the library tells artists by their ids. The import does the same
 * (library/internal/importing/match.go, fieldsOf). */
function withoutOld(file: TagFile, taken: TagFields, edits: TagEdits): TagFields {
  // A file none of whose songs is on the album has nothing to take.
  if (!Object.keys(taken).length) return taken
  const typed = { ...edits.album, ...edits.songs[file.id] }
  const out = { ...taken }
  const takeAway = (fields: readonly string[]): void => {
    for (const field of fields) {
      const keeps = field in out || field in typed || edits.unticked.has(groupOf(field))
      if (!keeps && file.fields[field]?.length) out[field] = []
    }
  }
  const match = edits.matched[file.id]!
  const newEdition = !edits.onlyMissing && !edits.unticked.has(groupOf('mb_release'))
  if (newEdition && isOtherEdition(file.fields, match)) {
    // The year of another edition is better than none.
    const hasYear = !!match.originaldate?.length || !!file.fields.originaldate?.length
    takeAway(EDITION.filter((field) => field !== 'date' || hasYear))
  }
  for (const { names, with: fields } of OF_NAMES) {
    const isOther = (name: string): boolean =>
      !!taken[name] && !sameName(valueText(file.fields[name]), valueText(taken[name]))
    if (!names.length || names.some(isOther)) takeAway(fields)
  }
  return out
}

/** A file's new values. What MusicBrainz has goes over what was typed; a
 * field it lacks, or that was unticked, keeps the typed value or the old. */
export function fileChanges(
  file: TagFile,
  edits: TagEdits,
  knownArtists: ReadonlyMap<string, string>,
): TagFields {
  const typed = withCredits(file.fields, { ...edits.album, ...edits.songs[file.id] }, knownArtists)
  return changedFields(file.fields, { ...typed, ...takenFields(file, edits) })
}

/** Whether a file is written: nothing is in the way, or only a second name
 * and that was allowed. */
export function isWritable(file: TagFile, hardlinks: boolean): boolean {
  return file.locked === '' || (file.locked === 'hardlinked' && hardlinks)
}

export interface FileChange {
  file: TagFile
  fields: TagValueChange[]
  /** The fields nobody typed, see TagChangeRequest. */
  loose: string[]
  /** It becomes another song, see TagChangeRequest. */
  whole?: boolean
}

/** The files that would change, with old and new values. */
export function albumChanges(
  files: readonly TagFile[],
  edits: TagEdits,
  hardlinks: boolean,
  knownArtists: ReadonlyMap<string, string>,
): FileChange[] {
  const out: FileChange[] = []
  for (const file of files) {
    if (!isWritable(file, hardlinks)) continue
    const changed = fileChanges(file, edits, knownArtists)
    const names = inFieldOrder(Object.keys(changed))
    if (!names.length) continue
    const taken = takenFields(file, edits)
    const typed = { ...edits.album, ...edits.songs[file.id] }
    out.push({
      file,
      loose: names.filter((name) => name in taken || !(name in typed)),
      fields: names.map((name) => ({
        name,
        before: file.fields[name] ?? [],
        after: changed[name]!,
      })),
    })
  }
  return out
}

export interface GroupSummary {
  key: string
  /** How many files it changes. */
  files: number
  /** The change, where it is the same in all of them. */
  change: TagValueChange | null
}

/** The changes by group rather than by file: what the ticks stand beside. */
export function summarizeGroups(changes: readonly FileChange[]): GroupSummary[] {
  const byGroup = new Map<string, { files: number; first: TagValueChange; same: boolean }>()
  for (const { fields } of changes) {
    const seen = new Set<string>()
    for (const change of fields) {
      const key = groupOf(change.name)
      // A group is shown by its first field that changes.
      if (seen.has(key)) continue
      seen.add(key)
      const entry = byGroup.get(key)
      if (!entry) {
        byGroup.set(key, { files: 1, first: change, same: true })
        continue
      }
      entry.files += 1
      entry.same &&=
        entry.first.name === change.name &&
        sameValues(change.name, entry.first.before, change.before) &&
        sameValues(change.name, entry.first.after, change.after)
    }
  }
  const order = new Map(FIELD_GROUPS.map(({ key }, i) => [key, i]))
  return [...byGroup]
    .map(([key, { files, first, same }]) => ({ key, files, change: same ? first : null }))
    .sort((a, b) => (order.get(a.key) ?? order.size) - (order.get(b.key) ?? order.size))
}

/** Where a song stands on its album, by disc and number. */
export interface TrackPlace {
  disc: number
  track: number
}

/** By a file's own tags: "3/12" is 3. Null without a number, and a disc
 * that is not named is the first. */
export function placeOf({ fields }: Pick<TagFile, 'fields'>): TrackPlace | null {
  const track = parseInt(fields.track?.[0] ?? '', 10)
  return track > 0 ? { disc: parseInt(fields.disc?.[0] ?? '', 10) || 1, track } : null
}

/** As the album plays, songs without a number last and by their file names. */
export function inTrackOrder<T extends Pick<TagFile, 'fields' | 'path'>>(
  files: readonly T[],
  at: (file: T) => TrackPlace | null = placeOf,
): T[] {
  return files
    .map((file) => ({ file, place: at(file), name: fileName(file.path) }))
    .sort((a, b) => {
      if (!a.place || !b.place) {
        if (a.place || b.place) return a.place ? -1 : 1
      } else if (a.place.disc !== b.place.disc || a.place.track !== b.place.track) {
        return a.place.disc - b.place.disc || a.place.track - b.place.track
      }
      return a.name.localeCompare(b.name, undefined, { numeric: true })
    })
    .map(({ file }) => file)
}

/** The groups fields belong to, each once. */
export function groupsOf(fields: readonly string[]): string[] {
  return [...new Set(inFieldOrder(fields).map(groupOf))]
}

/** The groups that would replace a value there is, rather than only fill in
 * what is missing. */
export function replacingGroups(changes: readonly FileChange[]): string[] {
  const fields = changes.flatMap((change) => change.fields)
  return groupsOf(fields.filter(({ before }) => before.length > 0).map(({ name }) => name))
}

/** What makes one album of songs that name different ones. */
export const JOINING_GROUPS: readonly string[] = [
  'album',
  'albumartist',
  'albumversion',
  'compilation',
  'track',
  'disc',
  'mbids',
]

export interface CoverChoice {
  id: string
  mode: 'missing' | 'replace'
}

export function saveRequest(
  name: string,
  files: readonly TagFile[],
  changes: readonly FileChange[],
  options: { hardlinks: boolean; cover?: CoverChoice | null; confirm?: TagWarningKind[] },
): TagSaveRequest {
  const { hardlinks, cover, confirm = [] } = options
  const fieldsOf = new Map(
    changes.map(({ file, fields }) => [
      file.id,
      Object.fromEntries(fields.map(({ name: field, after }) => [field, after])),
    ]),
  )
  const looseOf = new Map(changes.map(({ file, loose }) => [file.id, loose]))
  const whole = new Set(changes.filter((change) => change.whole).map(({ file }) => file.id))
  // A cover is for every song, the ones whose tags stay as they are too.
  const written = files.filter(
    (file) => fieldsOf.has(file.id) || (!!cover && isWritable(file, hardlinks)),
  )
  return {
    name,
    changes: written.map((file): TagChangeRequest => ({
      id: file.id,
      revision: file.revision,
      fields: fieldsOf.get(file.id) ?? {},
      loose: looseOf.get(file.id) ?? [],
      ...(whole.has(file.id) ? { whole: true } : {}),
    })),
    cover: cover?.id ?? '',
    coverMode: cover?.mode ?? 'missing',
    hardlinks,
    confirm,
  }
}

/** What MusicBrainz is asked with about a file, typed values included. */
export function matchFile(file: TagFile, edits: Pick<TagEdits, 'album' | 'songs'>): MatchFile {
  const fields = { ...file.fields, ...edits.album, ...edits.songs[file.id] }
  const text = (field: string): string => cleanValues(field, fields[field] ?? []).join('; ')
  return {
    id: file.id,
    title: text('title'),
    artist: text('artist'),
    album: text('album'),
    albumartist: text('albumartist'),
    track: text('track'),
    disc: text('disc'),
    duration: file.duration,
    mb_release: text('mb_release'),
    mb_recording: text('mb_recording'),
    mb_releasetrack: text('mb_releasetrack'),
  }
}

/** The release a pasted link or id names, or null for anything else: a
 * release group is several, a recording none. */
export function releaseIdIn(text: string): string | null {
  const trimmed = text.trim()
  if (WHOLE_MBID.test(trimmed)) return trimmed.toLowerCase()
  const link = new RegExp(`musicbrainz\\.org/release/(${MBID.source})`, 'i').exec(trimmed)
  return link ? link[1]!.toLowerCase() : null
}

/** The administrator's own pairs with one more choice. A track belongs to
 * one file, so whoever was given it before is asked for anew. */
export function choosePair(
  chosen: Record<string, string | null>,
  file: string,
  track: string | null,
): Record<string, string | null> {
  const others = Object.entries(chosen).filter(
    ([id, taken]) => id !== file && (track === null || taken !== track),
  )
  return { ...Object.fromEntries(others), [file]: track }
}

/** The part of a path worth reading: a file's own name. */
export function fileName(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1)
}
