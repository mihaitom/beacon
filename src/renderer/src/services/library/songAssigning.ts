import { emitter } from '@/emitter'
import { keepOneOf, ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  fetchReleaseCover,
  describeTagError,
  describeTagRefusal,
  loadRelease,
  readTags,
  type HeardSounds,
  type ReleaseCover,
  type ReleaseMatch,
  type FoundSong,
  type SongAlbums,
  type SongElsewhere,
  type SongFile,
  type SongOption,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import { matchFile, replacingChange, saveRequest, valueText, type FileChange } from './tagEditing'
import { useLibraryStore } from '@/stores/library'
import { useTaggingStore } from '@/stores/tagging'

/** Giving each song of a folder the tags of its own album: for songs
 * somebody tagged as one album they are not from. */

export type SongChoice =
  /** Nobody has said yet, so nothing is done to it. `stays`: but it is not to
   * go for another file of the song. */
  | { kind: 'open'; stays?: boolean }
  | { kind: 'keep' }
  /** There are several files of it, and nobody has said yet which one is to
   * be kept. */
  | { kind: 'there'; there: SongElsewhere }
  | OneChoice
  /** What it says is wrong and what is right is not known. */
  | { kind: 'clear' }
  | { kind: 'song'; option: SongOption }

/** One of its files is kept, by its id, with the right tags, and the others
 * go. `option` is where those tags are from when none of the files has them. */
export interface OneChoice {
  kind: 'one'
  keep: string
  files: SongFile[]
  option?: SongOption
}

/** The one of several files that has the right tags. */
export function withRightTags(files: readonly SongFile[]): SongFile | undefined {
  const right = files.filter(({ tags }) => tags === 'right')
  return right.find(({ worse }) => !worse) ?? right[0]
}

/** What to do with a song while nobody has said. */
export function suggestionFor(found: FoundSong | undefined): SongChoice {
  if (!found) return { kind: 'keep' }
  const option = found.clear ? found.songs[0]?.options[0] : undefined
  const { elsewhere: there } = found
  // An album that lacks it is worth more than a second copy less. But other
  // files with wrong tags would be put onto it as well.
  const completes = !!option?.there && !!there?.files.slice(1).every(({ tags }) => tags === 'right')
  if (there && !completes) return { kind: 'there', there }
  return option ? { kind: 'song', option } : { kind: 'open' }
}

/** Has the files of a song know of each other: one can be found with a song
 * that was itself looked up without it. `here` are the songs of the list.
 * Answers which have others now that they did not have. */
export function linkFiles(
  found: Readonly<Record<string, FoundSong>>,
  here: ReadonlySet<string>,
): Record<string, FoundSong> {
  const linked: Record<string, FoundSong> = {}
  for (const [id, { elsewhere }] of Object.entries(found)) {
    for (const file of elsewhere?.files ?? []) {
      if (file.id === id || !here.has(file.id)) continue
      const other = linked[file.id] ?? found[file.id]
      const known = other?.elsewhere?.files ?? []
      if (known.some((one) => one.id === id) || known.length >= elsewhere!.files.length) continue
      const files = [file, ...elsewhere!.files.filter((one) => one !== file)]
      const group = { files, best: elsewhere!.best }
      linked[file.id] = { ...(other ?? { clear: false, songs: [] }), elsewhere: group }
    }
  }
  return linked
}

/** Whether a choice keeps its song's file, whatever is chosen for another
 * file of the song. */
export function staysPut(id: string, choice: SongChoice | undefined): boolean {
  if (choice?.kind === 'open') return !!choice.stays
  if (choice?.kind === 'one') return choice.keep === id
  return !!choice && choice.kind !== 'there'
}

// Two rips of a song are closer, and further apart one may be another cut.
const SAME_CUT = 3

/** Whether the files are so far apart in length that somebody should look. */
export function differInLength(files: readonly SongFile[]): boolean {
  const lengths = files.map(({ duration }) => duration).filter((length) => length > 0)
  return Math.max(...lengths) - Math.min(...lengths) > SAME_CUT
}

/** The best file to be kept; null where somebody has to look: accounts would
 * lose the song with it, the files differ in length, or it is not clear which
 * album it is from. */
export function keepingBest({ clear, songs, elsewhere }: FoundSong): OneChoice | null {
  const best = elsewhere?.files.find(({ id }) => id === elsewhere.best)
  if (!elsewhere || !best || best.losing.length) return null
  const { files } = elsewhere
  if (differInLength(files)) return null
  if (withRightTags(files)) return { kind: 'one', keep: best.id, files }
  const option = clear ? songs[0]?.options[0] : undefined
  return option ? { kind: 'one', keep: best.id, files, option } : null
}

/** Still to be decided. */
export function isOpen(choice: SongChoice): boolean {
  if (choice.kind === 'one') return !choice.option && !withRightTags(choice.files)
  return choice.kind === 'open' || choice.kind === 'there'
}

/** Whether a save would act on it. */
export function doesSomething(choice: SongChoice): boolean {
  return choice.kind !== 'keep' && !isOpen(choice)
}

/** A choice as it is kept: only one that a save would act on or heed. */
export function choiceToKeep(choice: SongChoice): object | null {
  if (choice.kind === 'open' && choice.stays) return choice
  if (!doesSomething(choice)) return null
  // Of the files only which they are: the rest may have changed by then.
  return choice.kind === 'one'
    ? { ...choice, files: choice.files.map(({ id }) => ({ id })) }
    : choice
}

export interface KeptFile {
  file: SongFile
  /** Where its tags are from, undefined for one that has the right ones. */
  tags?: { like: SongFile } | { option: SongOption }
  drops: string[]
}

/** What the choices come to, each kept file once: several songs of a list can
 * be files of the same song. One kept for a song is never dropped for another. */
export function filesToKeep(choices: Iterable<SongChoice>): KeptFile[] {
  const kept = new Map<string, KeptFile>()
  for (const choice of choices) {
    if (choice.kind !== 'one' || isOpen(choice)) continue
    const { keep, files, option } = choice
    const file = files.find(({ id }) => id === keep)
    if (!file) continue
    const like = withRightTags(files)
    const tags = file.tags === 'right' ? undefined : like ? { like } : { option: option! }
    const one = kept.get(keep) ?? { file, tags, drops: [] }
    one.drops.push(...files.map(({ id }) => id).filter((id) => !one.drops.includes(id)))
    kept.set(keep, one)
  }
  for (const one of kept.values()) one.drops = one.drops.filter((id) => !kept.has(id))
  return [...kept.values()]
}

/** One kept before, null for what this version does not know. `named` is its
 * song where it is not among those found: it was searched for by name. */
export function choiceKept(
  kept: unknown,
  found: FoundSong | undefined,
): { choice: SongChoice; named?: SongAlbums } | null {
  const choice = kept as SongChoice | null | undefined
  if (choice?.kind === 'clear' || (choice?.kind === 'open' && choice.stays)) return { choice }
  if (choice?.kind === 'one') {
    const files = found?.elsewhere?.files ?? []
    const ids = (some: readonly { id: string }[]) =>
      some
        .map(({ id }) => id)
        .sort()
        .join()
    // About other files it says nothing.
    if (!files.length || ids(files) !== ids(choice.files ?? [])) return null
    if (!files.some(({ id }) => id === choice.keep)) return null
    const { option, named } = choice.option ? optionNow(choice.option, found) : {}
    const one: OneChoice = { kind: 'one', keep: choice.keep, files, ...(option ? { option } : {}) }
    return isOpen(one) ? null : { choice: one, ...(named ? { named } : {}) }
  }
  if (choice?.kind !== 'song' || !choice.option?.release) return null
  const { option, named } = optionNow(choice.option, found)
  return { choice: { kind: 'song', option }, ...(named ? { named } : {}) }
}

/** An album chosen before, as it is now. */
function optionNow(
  before: SongOption,
  found: FoundSong | undefined,
): { option: SongOption; named?: SongAlbums } {
  const { release, track, artist, title } = before
  // What the library has of the album may have changed since.
  const now = found?.songs
    .flatMap(({ options }) => options)
    .find((option) => option.release === release && option.track === track)
  if (now) return { option: now }
  const option: SongOption = { ...before, there: undefined }
  const song = `${artist} - ${title}`
  // One found under that name keeps its albums: a named one stands in for it.
  const same = found?.songs.find((one) => one.song === song)
  const named = same
    ? { ...same, options: [...same.options, option] }
    : { song, by: '', entries: 0, fits: true, options: [option] }
  return { option, named }
}

export interface Assigning {
  files: readonly TagFile[]
  choices: Readonly<Record<string, SongChoice>>
  sounds: HeardSounds
  /** The album they are taken out of. */
  name: string
  hardlinks: boolean
}

export interface Assigned {
  written: string[]
  /** Put into the trash, the better one being kept. */
  dropped: string[]
  /** By song: why it stays as it is. */
  failed: Record<string, unknown>
}

/** Thrown for a save that ended without writing: the reason is the
 * library's key. */
export class NotWritten extends Error {
  constructor(
    readonly key: string,
    readonly detail: string,
  ) {
    super(key || 'nothing written')
  }
}

/** Thrown for a song whose track the release has no more. */
export class TrackGone extends Error {}

/** Thrown where the file too many could not be put away. */
export class NotDropped extends Error {
  constructor(readonly key: string) {
    super(key)
  }
}

/** Why a song stays as it is, in words. */
export function describeNotAssigned(
  error: unknown,
  t: (key: string, named?: Record<string, unknown>) => string,
): string {
  if (error instanceof TrackGone) return t('tagging.single.trackGone')
  if (error instanceof NotDropped) return t(`tagging.single.notDropped.${error.key}`)
  if (!(error instanceof NotWritten)) return describeTagError(error, t)
  return error.key ? describeTagRefusal(error.key, error.detail, t) : t('tagging.lostTrack')
}

const BUSY_WAIT_MS = 1000
/** After so many tries in a row it is no longer the change before. */
const BUSY_SOON = 5
const BUSY_LATER_S = 5
/** A scan of a large library on a network share takes this long. */
const BUSY_LONGEST_MS = 30 * 60_000

/** Thrown when it was told to stop while it waited: nothing was written. */
class Stopped extends Error {}

/** The library regroups its albums after each change, and refuses the next
 * one until it is through; so does a scan, which a change can bring about. */
async function onceFree<T>(
  act: () => Promise<T>,
  goOn: () => boolean,
  onHeld: (held: boolean) => void,
): Promise<T> {
  const until = Date.now() + BUSY_LONGEST_MS
  try {
    for (let attempt = 1; ; attempt += 1) {
      try {
        return await act()
      } catch (error) {
        if (!isBusy(error) || Date.now() >= until) throw error
      }
      if (attempt === BUSY_SOON) onHeld(true)
      for (let s = 0; s < (attempt < BUSY_SOON ? 1 : BUSY_LATER_S); s += 1) {
        if (!goOn()) throw new Stopped()
        await new Promise((resolve) => setTimeout(resolve, BUSY_WAIT_MS))
      }
    }
  } finally {
    onHeld(false)
  }
}

/** `running`: a search for duplicates. */
function isBusy(error: unknown): boolean {
  return ['busy', 'running'].includes(ownLibraryErrorKey(error) ?? '')
}

const NOT_DROPPED = ['gone', 'changed', 'move_failed', 'libraries_apart']

async function coverOf(
  release: Parameters<typeof fetchReleaseCover>[0],
): Promise<ReleaseCover | null> {
  try {
    return await fetchReleaseCover(release)
  } catch (error) {
    // The old one is of another album: none is better.
    console.warn('[tagging] no cover for', release.id, error)
    return null
  }
}

/** A file to be written. */
interface Job {
  file: TagFile
  tags: { option: SongOption } | { like: TagFile } | null
  /** To go once it is written. */
  drops: string[]
  /** The songs of the list it is about. */
  rows: string[]
}

/** The new tags of each file. A track goes to one file of a question, so two
 * copies of a song are asked about one after the other. */
async function fieldsFor(release: string, jobs: readonly Job[], sounds: HeardSounds) {
  const rounds: Map<string, TagFile>[] = []
  for (const { file, tags } of jobs) {
    if (!tags || !('option' in tags)) continue
    const { track } = tags.option
    let round = rounds.find((tracks) => !tracks.has(track))
    if (!round) rounds.push((round = new Map()))
    round.set(track, file)
  }
  const fields: Record<string, TagFields> = {}
  let about: ReleaseMatch['release'] | null = null
  for (const round of rounds) {
    const files = [...round.values()]
    const match = await loadRelease({
      release,
      files: files.map((file) => matchFile(file, { album: {}, songs: {} })),
      chosen: Object.fromEntries([...round].map(([track, { id }]) => [id, track])),
      sounds: Object.fromEntries(files.flatMap(({ id }) => (sounds[id] ? [[id, sounds[id]]] : []))),
    })
    about = match.release
    // One that is not there any more would leave the file to a guess, or
    // to nothing at all.
    for (const [track, { id }] of round) {
      const { [id]: found } = match.fields
      if (match.pairs[id]?.track === track && found) fields[id] = found
    }
  }
  return { about, fields }
}

/** The release a file's tags name. */
function releaseOf({ fields }: TagFile) {
  return {
    id: valueText(fields.mb_release),
    releaseGroup: valueText(fields.mb_releasegroup),
    artist: valueText(fields.albumartist) || valueText(fields.artist),
    title: valueText(fields.album),
  }
}

/** What is written together: the songs of one album, as each has a cover of
 * its own. */
function batchesOf(jobs: readonly Job[]): Job[][] {
  const batches = new Map<string, Job[]>()
  for (const job of jobs) {
    const { tags } = job
    const key = !tags
      ? ''
      : 'option' in tags
        ? `release ${tags.option.release}`
        : `like ${Object.values(releaseOf(tags.like)).join('/')}`
    batches.set(key, [...(batches.get(key) ?? []), job])
  }
  return [...batches.values()]
}

/** The history's name for a batch, the new tags of each file and the cover. */
async function prepare(
  jobs: readonly Job[],
  { sounds, name }: Pick<Assigning, 'sounds' | 'name'>,
): Promise<{ name: string; fields: Record<string, TagFields>; cover: ReleaseCover | null }> {
  const tags = jobs[0]?.tags
  if (!tags) {
    return { name, fields: Object.fromEntries(jobs.map(({ file }) => [file.id, {}])), cover: null }
  }
  if ('option' in tags) {
    const { about, fields } = await fieldsFor(tags.option.release, jobs, sounds)
    const known = !!about && Object.keys(fields).length > 0
    return { name: about?.title ?? '', fields, cover: known ? await coverOf(about) : null }
  }
  const about = releaseOf(tags.like)
  const fields: Record<string, TagFields> = {}
  for (const { file, tags } of jobs) {
    if (!tags || !('like' in tags)) continue
    // A comment is somebody's own.
    const { comment: _, ...right } = tags.like.fields
    fields[file.id] = right
  }
  return { name: about.title || name, fields, cover: about.id ? await coverOf(about) : null }
}

/** So many files are read at once. */
const AT_ONCE = 50
/** So many albums are loaded while another one is written: a cover takes
 * longer than the writing. */
const AHEAD = 2

/** One save for each album. One that fails leaves the others alone. Of several
 * files of a song those too many go last, once the one kept has the right
 * tags. It goes on when nobody watches any more, until `goOn`, asked before
 * each step, says no. `onHeld` hears when the library is busy with something
 * else for longer, and when that is over. */
export async function assignSongs(
  what: Assigning,
  onProgress: (done: number, so: Assigned) => void = () => {},
  goOn: () => boolean = () => true,
  onHeld: (held: boolean) => void = () => {},
): Promise<Assigned> {
  const { files, choices, hardlinks } = what
  const written: string[] = []
  const dropped: string[] = []
  const failed: Record<string, unknown> = {}
  const so: Assigned = { written, dropped, failed }

  const write = async (
    name: string,
    changes: FileChange[],
    cover: ReleaseCover | null,
  ): Promise<void> => {
    const some = changes.map(({ file }) => file)
    const request = saveRequest(name, some, changes, {
      hardlinks,
      cover: cover && { id: cover.id, mode: 'replace' },
      // Taking an album apart is what was asked for.
      confirm: ['split', 'merge'],
    })
    if (!cover) request.coverMode = 'remove'
    request.decided = true
    const songs = some.map(({ id }) => id)
    const save = () => useTaggingStore().save(request, { songs }, { quiet: true })
    let change: Awaited<ReturnType<typeof save>>
    try {
      change = await onceFree(save, goOn, onHeld)
    } catch (error) {
      if (ownLibraryErrorKey(error) !== 'nothing') throw error
      return // all of it is in the files already
    }
    // Of one that got only part of the way it is not known which files.
    if (change?.state !== 'done') throw new NotWritten(change?.error ?? '', change?.detail ?? '')
  }

  const drop = async (keep: string, ids: readonly string[]): Promise<void> => {
    try {
      for (const id of ids) {
        const { moved } = await onceFree(() => keepOneOf(keep, id), goOn, onHeld)
        dropped.push(...moved)
      }
    } catch (error) {
      const key = ownLibraryErrorKey(error) ?? ''
      throw NOT_DROPPED.includes(key) ? new NotDropped(key) : error
    }
  }

  let done = 0
  /** Whether to go on with the next step. */
  const step = async (rows: readonly string[], act: () => Promise<void>): Promise<boolean> => {
    if (!goOn()) return false
    try {
      await act()
    } catch (error) {
      if (error instanceof Stopped) return false
      console.error('[tagging] songs not assigned:', error)
      fail(rows, error)
      // Still busy after all that time: the others would wait as long each.
      if (isBusy(error)) return false
    }
    done += rows.length
    onProgress(done, so)
    return true
  }
  const fail = (rows: readonly string[], error: unknown): void => {
    for (const id of rows) if (!written.includes(id) && !dropped.includes(id)) failed[id] = error
  }

  /** Those not among the songs of the list, by id. */
  const readAlso = async (ids: readonly string[]) => {
    const read = new Map(files.map((file) => [file.id, file] as const))
    const wanted = [...new Set(ids)].filter((id) => !read.has(id))
    let unread: unknown
    for (let start = 0; start < wanted.length; start += AT_ONCE) {
      try {
        const some = await readTags({ songs: wanted.slice(start, start + AT_ONCE) })
        for (const file of some) read.set(file.id, file)
      } catch (error) {
        unread = error
      }
    }
    return { read, unread }
  }

  const run = async (): Promise<void> => {
    const rowsOf = (keep: string): string[] =>
      files.flatMap(({ id }) => {
        const choice = choices[id]
        return choice?.kind === 'one' && choice.keep === keep ? [id] : []
      })
    const kept = filesToKeep(files.flatMap(({ id }) => choices[id] ?? []))
    // First what needs no writing.
    for (const { file, tags, drops } of kept) {
      if (!tags && !(await step(rowsOf(file.id), () => drop(file.id, drops)))) return
    }

    const jobs: Job[] = files.flatMap((file): Job[] => {
      const choice = choices[file.id]
      if (choice?.kind !== 'song' && choice?.kind !== 'clear') return []
      const tags = choice.kind === 'song' ? { option: choice.option } : null
      return [{ file, tags, drops: [], rows: [file.id] }]
    })
    const toWrite = kept.flatMap(({ file, tags, drops }) => (tags ? [{ file, tags, drops }] : []))
    const { read, unread } = await readAlso(
      toWrite.flatMap(({ file, tags }) => ('like' in tags ? [file.id, tags.like.id] : [file.id])),
    )
    for (const {
      file: { id },
      tags,
      drops,
    } of toWrite) {
      const file = read.get(id)
      const like = 'like' in tags ? read.get(tags.like.id) : undefined
      const rows = rowsOf(id)
      if (!file || ('like' in tags && !like)) fail(rows, unread ?? new NotDropped('gone'))
      else jobs.push({ file, tags: 'option' in tags ? tags : { like: like! }, drops, rows })
    }

    const batches = batchesOf(jobs)
    const loading = new Map<number, ReturnType<typeof prepare>>()
    const load = (at: number): ReturnType<typeof prepare> => {
      const now = loading.get(at) ?? prepare(batches[at]!, what)
      loading.set(at, now)
      // One that fails is told of when it is its turn.
      now.catch(() => {})
      return now
    }
    for (const [at, some] of batches.entries()) {
      const rows = some.flatMap((job) => job.rows)
      const through = await step(rows, async () => {
        const now = load(at)
        for (let next = at + 1; next <= at + AHEAD && next < batches.length; next += 1) load(next)
        const { name, fields, cover } = await now
        loading.delete(at)
        const known = some.filter(({ file }) => fields[file.id])
        for (const job of some) if (!known.includes(job)) fail(job.rows, new TrackGone())
        if (!known.length) return
        const changes = known.map(({ file }) => replacingChange(file, fields[file.id]))
        await write(name, changes, cover)
        // They are, whatever becomes of the files too many.
        const single = known.filter(({ drops }) => !drops.length)
        written.push(...single.map(({ file }) => file.id))
        for (const { file, drops, rows } of known) {
          if (!drops.length) continue
          try {
            await drop(file.id, drops)
            written.push(file.id)
          } catch (error) {
            if (!(error instanceof NotDropped)) throw error
            fail(rows, error)
          }
        }
      })
      if (!through) return
    }
  }
  await run()
  if (written.length || Object.keys(failed).length) useTaggingStore().refresh({})
  if (dropped.length) {
    emitter.emit('songsDeleted', { songs: dropped, albums: [] })
    void useLibraryStore().reloadAfterScan()
  }
  return so
}
