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
  type SongOption,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import { matchFile, replacingChange, saveRequest, valueText, type FileChange } from './tagEditing'
import { useLibraryStore } from '@/stores/library'
import { useTaggingStore } from '@/stores/tagging'

/** Giving each song of a folder the tags of its own album: for songs
 * somebody tagged as one album they are not from. */

/** Of a file with wrong tags and the one that has the right ones. */
export type Kept = 'this' | 'other'

export type SongChoice =
  /** Nobody has said yet, so nothing is done to it. */
  | { kind: 'open' }
  | { kind: 'keep' }
  /** It is there under its right name, and nobody has said yet which of the
   * two files is to be kept. */
  | { kind: 'there'; file: SongElsewhere }
  /** That one is kept, with the right tags, and the other goes. */
  | { kind: 'one'; keep: Kept; file: SongElsewhere }
  /** What it says is wrong and what is right is not known. */
  | { kind: 'clear' }
  | { kind: 'song'; option: SongOption }

/** What to do with a song while nobody has said. */
export function suggestionFor(found: FoundSong | undefined): SongChoice {
  if (!found) return { kind: 'keep' }
  const option = found.clear ? found.songs[0]?.options[0] : undefined
  // An album that lacks it is worth more than a second copy less.
  if (found.elsewhere && !option?.there) return { kind: 'there', file: found.elsewhere }
  return option ? { kind: 'song', option } : { kind: 'open' }
}

/** Still to be decided. */
export function isOpen({ kind }: SongChoice): boolean {
  return kind === 'open' || kind === 'there'
}

/** Whether a save would act on it. */
export function doesSomething({ kind }: SongChoice): boolean {
  return kind === 'song' || kind === 'clear' || kind === 'one'
}

/** The better of the two files; of equals the one with the right tags. */
export function betterOf({ quality }: SongElsewhere): Kept {
  return quality > 0 ? 'this' : 'other'
}

/** A choice as it is kept: only one that a save would act on. */
export function choiceToKeep(choice: SongChoice): SongChoice | null {
  return doesSomething(choice) ? choice : null
}

/** One kept before, null for what this version does not know. `named` is its
 * song where it is not among those found: it was searched for by name. */
export function choiceKept(
  kept: unknown,
  found: FoundSong | undefined,
): { choice: SongChoice; named?: SongAlbums } | null {
  const choice = kept as SongChoice | null | undefined
  if (choice?.kind === 'clear') return { choice }
  if (choice?.kind === 'one') {
    const file = found?.elsewhere
    // About another file it says nothing.
    if (!file || file.id !== choice.file?.id) return null
    return { choice: { kind: 'one', keep: choice.keep === 'this' ? 'this' : 'other', file } }
  }
  if (choice?.kind !== 'song' || !choice.option?.release) return null
  const { release, track, artist, title } = choice.option
  // What the library has of the album may have changed since.
  const now = found?.songs
    .flatMap(({ options }) => options)
    .find((option) => option.release === release && option.track === track)
  if (now) return { choice: { kind: 'song', option: now } }
  const option: SongOption = { ...choice.option, there: undefined }
  const song = `${artist} - ${title}`
  // One found under that name keeps its albums: a named one stands in for it.
  const same = found?.songs.find((one) => one.song === song)
  const named = same
    ? { ...same, options: [...same.options, option] }
    : { song, entries: 0, fits: true, options: [option] }
  return { choice: { kind: 'song', option }, named }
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

const NOT_DROPPED = ['gone', 'changed', 'move_failed']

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

/** The new tags of each file. A track goes to one file of a question, so two
 * copies of a song are asked about one after the other. */
async function fieldsFor(
  release: string,
  some: readonly TagFile[],
  { choices, sounds }: Pick<Assigning, 'choices' | 'sounds'>,
) {
  const rounds: Map<string, TagFile>[] = []
  for (const file of some) {
    const choice = choices[file.id]
    if (choice?.kind !== 'song') continue
    const { track } = choice.option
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

interface Batch {
  files: TagFile[]
  /** The history's name for it, and the new tags of each file. */
  prepare: () => Promise<{
    name: string
    fields: Record<string, TagFields>
    cover: ReleaseCover | null
  }>
}

/** What is written together: the songs of one album, as each has a cover of
 * its own. */
function batchesOf({ files, choices, sounds, name }: Assigning, read: Map<string, TagFile>) {
  const batches = new Map<string, Batch>()
  const add = (
    key: string,
    file: TagFile,
    prepare: (some: TagFile[]) => Batch['prepare'],
  ): void => {
    const batch = batches.get(key)
    if (batch) return void batch.files.push(file)
    const some = [file]
    batches.set(key, { files: some, prepare: prepare(some) })
  }
  for (const file of files) {
    const choice = choices[file.id]
    if (choice?.kind === 'clear') {
      add('clear', file, (some) => async () => ({
        name,
        fields: Object.fromEntries(some.map(({ id }) => [id, {}])),
        cover: null,
      }))
    } else if (choice?.kind === 'song') {
      const { release } = choice.option
      add(`release ${release}`, file, (some) => async () => {
        const { about, fields } = await fieldsFor(release, some, { choices, sounds })
        const known = !!about && Object.keys(fields).length > 0
        return { name: about?.title ?? '', fields, cover: known ? await coverOf(about) : null }
      })
    } else if (choice?.kind === 'one' && choice.keep === 'this') {
      // The other file has the right tags, whoever gave it those.
      const tags = read.get(choice.file.id)?.fields ?? {}
      const about = {
        id: valueText(tags.mb_release),
        releaseGroup: valueText(tags.mb_releasegroup),
        artist: valueText(tags.albumartist) || valueText(tags.artist),
        title: valueText(tags.album),
      }
      add(`like ${Object.values(about).join('/')}`, file, (some) => async () => {
        const fields: Record<string, TagFields> = {}
        for (const { id } of some) {
          const mine = choices[id]
          const other = mine?.kind === 'one' ? read.get(mine.file.id) : undefined
          if (!other) continue
          // A comment is somebody's own.
          const { comment: _, ...right } = other.fields
          fields[id] = right
        }
        const cover = Object.keys(fields).length && about.id ? await coverOf(about) : null
        return { name: about.title || name, fields, cover }
      })
    }
  }
  return [...batches.values()]
}

/** So many files are read at once. */
const AT_ONCE = 50

/** One save for each album. One that fails leaves the others alone. Of two
 * files of a song the one too many goes last, once the other has the right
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

  const drop = async (keep: string, id: string): Promise<void> => {
    try {
      const { moved } = await onceFree(() => keepOneOf(keep, id), goOn, onHeld)
      dropped.push(...moved)
    } catch (error) {
      const key = ownLibraryErrorKey(error) ?? ''
      throw NOT_DROPPED.includes(key) ? new NotDropped(key) : error
    }
  }

  let done = 0
  /** Whether to go on with the next step. */
  const step = async (some: readonly TagFile[], act: () => Promise<void>): Promise<boolean> => {
    if (!goOn()) return false
    try {
      await act()
    } catch (error) {
      if (error instanceof Stopped) return false
      console.error('[tagging] songs not assigned:', error)
      for (const { id } of some) if (!written.includes(id)) failed[id] = error
      // Still busy after all that time: the others would wait as long each.
      if (isBusy(error)) return false
    }
    done += some.length
    onProgress(done, so)
    return true
  }

  const run = async (): Promise<void> => {
    // First, while the files they are kept for are surely there.
    for (const file of files) {
      const choice = choices[file.id]
      if (choice?.kind !== 'one' || choice.keep !== 'other') continue
      if (!(await step([file], () => drop(choice.file.id, file.id)))) return
    }
    const others = files.flatMap(({ id }) => {
      const choice = choices[id]
      return choice?.kind === 'one' && choice.keep === 'this' ? [choice.file.id] : []
    })
    const read = new Map<string, TagFile>()
    let unread: unknown
    const wanted = [...new Set(others)]
    for (let start = 0; start < wanted.length; start += AT_ONCE) {
      try {
        const some = await readTags({ songs: wanted.slice(start, start + AT_ONCE) })
        for (const file of some) read.set(file.id, file)
      } catch (error) {
        unread = error
      }
    }
    for (const { files: some, prepare } of batchesOf(what, read)) {
      const through = await step(some, async () => {
        const { name, fields, cover } = await prepare()
        const known = some.filter(({ id }) => fields[id])
        for (const { id } of some) {
          if (fields[id]) continue
          failed[id] =
            choices[id]?.kind === 'one' ? (unread ?? new NotDropped('gone')) : new TrackGone()
        }
        if (!known.length) return
        await write(
          name,
          known.map((file) => replacingChange(file, fields[file.id])),
          cover,
        )
        for (const { id } of known) {
          const choice = choices[id]
          try {
            if (choice?.kind === 'one') await drop(id, choice.file.id)
          } catch (error) {
            if (!(error instanceof NotDropped)) throw error
            failed[id] = error
            continue
          }
          written.push(id)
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
