import {
  listenToSongs,
  type HeardSounds,
  type MatchFile,
  type TagFile,
} from '@/services/connect/tagging'

/** What AcoustID heard, kept while the app runs: decoding an album takes a
 * while, and tags change nothing about its sound. The library keeps it for
 * good, but for the songs of the import folder and those AcoustID does not
 * know. */

const KEPT = 2000
const kept = new Map<string, HeardSounds[string]>()

/** With the length, as a file replaced by a better one keeps its id. */
function keyOf({ id, duration }: Pick<MatchFile, 'id' | 'duration'>): string {
  return `${id}:${Math.round(duration)}`
}

/** Takes over what the library kept of files it read. */
export function rememberSounds(files: readonly TagFile[]): void {
  for (const file of files) if (file.sound) kept.set(keyOf(file), file.sound)
}

/** Of these files, what was heard before. */
export function soundsKept(files: readonly MatchFile[]): HeardSounds {
  return Object.fromEntries(
    files.flatMap((file) => {
      const sound = kept.get(keyOf(file))
      return sound ? [[file.id, sound]] : []
    }),
  )
}

/** Listens to those not heard before. `wanted` is asked before each part. */
export async function hearSongs(
  files: readonly MatchFile[],
  wanted: () => boolean = () => true,
): Promise<HeardSounds> {
  const fresh = files.filter((file) => !kept.has(keyOf(file)))
  const heard = fresh.length
    ? await listenToSongs(
        fresh.map(({ id }) => id),
        wanted,
      )
    : {}
  for (const file of fresh) if (heard[file.id]) kept.set(keyOf(file), heard[file.id]!)
  const sounds = { ...soundsKept(files), ...heard }
  for (const key of kept.keys()) {
    if (kept.size <= KEPT) break
    kept.delete(key)
  }
  return sounds
}

export function forgetSounds(): void {
  kept.clear()
}
