import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  fetchReleaseCover,
  loadRelease,
  type HeardSounds,
  type ReleaseCover,
  type ReleaseMatch,
  type SongOption,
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
  /** What it says is wrong and what is right is not known. */
  | { kind: 'clear' }
  | { kind: 'song'; option: SongOption }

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

const BUSY_TRIES = 5
const BUSY_WAIT_MS = 1000

/** The library regroups its albums after each change, and refuses the next
 * one until it is through. */
async function saveOnceFree(request: TagSaveRequest, songs: string[]) {
  for (let attempt = 1; ; attempt += 1) {
    try {
      return await useTaggingStore().save(request, { songs }, { quiet: true })
    } catch (error) {
      if (ownLibraryErrorKey(error) !== 'busy' || attempt === BUSY_TRIES) throw error
      await new Promise((resolve) => setTimeout(resolve, BUSY_WAIT_MS))
    }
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

/** One save for each album, as each has a cover of its own. One that fails
 * leaves the others alone. It goes on when nobody watches any more. */
export async function assignSongs(
  { files, choices, sounds, name, hardlinks }: Assigning,
  onProgress: (done: number) => void = () => {},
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
    const change = await saveOnceFree(request, songs)
    // Of one that got only part of the way it is not known which files.
    if (change?.state !== 'done') throw new NotWritten(change?.error ?? '', change?.detail ?? '')
    written.push(...songs)
  }

  let done = 0
  for (const [release, some] of albums) {
    try {
      if (release) {
        const chosen = Object.fromEntries(
          some.map(({ id }) => {
            const choice = choices[id]
            return [id, choice?.kind === 'song' ? choice.option.track : null]
          }),
        )
        const heard = Object.fromEntries(
          some.flatMap(({ id }) => (sounds[id] ? [[id, sounds[id]]] : [])),
        )
        const asked = some.map((file) => matchFile(file, { album: {}, songs: {} }))
        const match = await loadRelease({ release, files: asked, chosen, sounds: heard })
        const changes = some.map((file) => replacingChange(file, match.fields[file.id]))
        await write(some, match.release.title, changes, await coverOf(match.release))
      } else {
        await write(
          some,
          name,
          some.map((file) => replacingChange(file)),
          null,
        )
      }
    } catch (error) {
      console.error('[tagging] songs not assigned:', error)
      for (const { id } of some) failed[id] = error
    }
    done += some.length
    onProgress(done)
  }
  if (albums.size) useTaggingStore().refresh({})
  return { written, failed }
}
