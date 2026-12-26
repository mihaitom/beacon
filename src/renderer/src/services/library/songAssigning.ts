import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  fetchReleaseCover,
  describeTagError,
  describeTagRefusal,
  loadRelease,
  type HeardSounds,
  type ReleaseCover,
  type ReleaseMatch,
  type FoundSong,
  type SongAlbums,
  type SongElsewhere,
  type SongOption,
  type TagFields,
  type TagFile,
  type TagSaveRequest,
} from '@/services/connect/tagging'
import { matchFile, replacingChange, saveRequest, type FileChange } from './tagEditing'
import { useTaggingStore } from '@/stores/tagging'

/** Giving each song of a folder the tags of its own album: for songs
 * somebody tagged as one album they are not from. */

export type SongChoice =
  /** Nobody has said yet, so nothing is done to it. */
  | { kind: 'open' }
  | { kind: 'keep' }
  /** It is there under its right name, so this file is one too many. */
  | { kind: 'there'; file: SongElsewhere }
  /** What it says is wrong and what is right is not known. */
  | { kind: 'clear' }
  | { kind: 'song'; option: SongOption }

/** What to do with a song while nobody has said. */
export function suggestionFor(found: FoundSong | undefined): SongChoice {
  if (!found) return { kind: 'keep' }
  const option = found.clear ? found.songs[0]?.options[0] : undefined
  // An album that lacks it is worth more than a second copy less, and the
  // better file is not the one to go.
  if (found.elsewhere && found.elsewhere.quality <= 0 && !option?.there)
    return { kind: 'there', file: found.elsewhere }
  return option ? { kind: 'song', option } : { kind: 'open' }
}

/** A choice as it is kept: only one that a save would act on. */
export function choiceToKeep(choice: SongChoice): SongChoice | null {
  return choice.kind === 'song' || choice.kind === 'clear' ? choice : null
}

/** One kept before, null for what this version does not know. `named` is its
 * song where it is not among those found: it was searched for by name. */
export function choiceKept(
  kept: unknown,
  found: FoundSong | undefined,
): { choice: SongChoice; named?: SongAlbums } | null {
  const choice = kept as SongChoice | null | undefined
  if (choice?.kind === 'clear') return { choice }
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

/** Why a song stays as it is, in words. */
export function describeNotAssigned(
  error: unknown,
  t: (key: string, named?: Record<string, unknown>) => string,
): string {
  if (error instanceof TrackGone) return t('tagging.single.trackGone')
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
async function saveOnceFree(
  request: TagSaveRequest,
  songs: string[],
  goOn: () => boolean,
  onHeld: (held: boolean) => void,
) {
  const until = Date.now() + BUSY_LONGEST_MS
  try {
    for (let attempt = 1; ; attempt += 1) {
      try {
        return await useTaggingStore().save(request, { songs }, { quiet: true })
      } catch (error) {
        if (ownLibraryErrorKey(error) !== 'busy' || Date.now() >= until) throw error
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

async function coverOf(release: ReleaseMatch['release']): Promise<ReleaseCover | null> {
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

/** One save for each album, as each has a cover of its own. One that fails
 * leaves the others alone. It goes on when nobody watches any more, until
 * `goOn`, asked before each album, says no. `onHeld` hears when the library is
 * busy with something else for longer, and when that is over. */
export async function assignSongs(
  { files, choices, sounds, name, hardlinks }: Assigning,
  onProgress: (done: number, so: Assigned) => void = () => {},
  goOn: () => boolean = () => true,
  onHeld: (held: boolean) => void = () => {},
): Promise<Assigned> {
  const written: string[] = []
  const failed: Record<string, unknown> = {}
  const albums = new Map<string, TagFile[]>()
  for (const file of files) {
    const choice = choices[file.id]
    if (choice?.kind !== 'song' && choice?.kind !== 'clear') continue
    const release = choice.kind === 'song' ? choice.option.release : ''
    albums.set(release, [...(albums.get(release) ?? []), file])
  }

  const write = async (
    some: TagFile[],
    what: string,
    changes: FileChange[],
    cover: ReleaseCover | null,
  ): Promise<void> => {
    const songs = some.map(({ id }) => id)
    const request = saveRequest(what, some, changes, {
      hardlinks,
      cover: cover && { id: cover.id, mode: 'replace' },
      // Taking an album apart is what was asked for.
      confirm: ['split', 'merge'],
    })
    if (!cover) request.coverMode = 'remove'
    let change: Awaited<ReturnType<typeof saveOnceFree>>
    try {
      change = await saveOnceFree(request, songs, goOn, onHeld)
    } catch (error) {
      if (ownLibraryErrorKey(error) !== 'nothing') throw error
      written.push(...songs) // all of it is in the files already
      return
    }
    // Of one that got only part of the way it is not known which files.
    if (change?.state !== 'done') throw new NotWritten(change?.error ?? '', change?.detail ?? '')
    written.push(...songs)
  }

  let done = 0
  for (const [release, some] of albums) {
    if (!goOn()) break
    try {
      if (release) {
        const { about, fields } = await fieldsFor(release, some, { choices, sounds })
        const known = some.filter(({ id }) => fields[id])
        for (const { id } of some) if (!fields[id]) failed[id] = new TrackGone()
        if (about && known.length) {
          const changes = known.map((file) => replacingChange(file, fields[file.id]))
          await write(known, about.title, changes, await coverOf(about))
        }
      } else {
        await write(
          some,
          name,
          some.map((file) => replacingChange(file)),
          null,
        )
      }
    } catch (error) {
      if (error instanceof Stopped) break
      console.error('[tagging] songs not assigned:', error)
      for (const { id } of some) failed[id] = error
      // Still busy after all that time: the others would wait as long each.
      if (ownLibraryErrorKey(error) === 'busy') break
    }
    done += some.length
    onProgress(done, { written, failed })
  }
  if (albums.size) useTaggingStore().refresh({})
  return { written, failed }
}
