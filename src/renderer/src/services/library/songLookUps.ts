import { emitter } from '@/emitter'
import {
  findSongs,
  readTags,
  type FoundSong,
  type HeardSounds,
  type TagFile,
} from '@/services/connect/tagging'
import { hearSongs, rememberSounds } from './heardSounds'
import { matchFile } from './tagEditing'

/** What songs were found to be, kept while the app runs: MusicBrainz takes a
 * second or two for each, and who leaves the page is to find them again. Two
 * asking for the same song wait for one answer. */

export interface SongLookUp {
  file: TagFile
  sound?: HeardSounds[string]
  found?: FoundSong
}

/** Music can also arrive without this app hearing of it. */
const KEPT_MS = 60 * 60_000

const kept = new Map<string, SongLookUp & { at: number; rival?: boolean }>()
const underway = new Map<string, Promise<SongLookUp[]>>()
let account = 0
let changes = 0

async function ask(
  ids: string[],
  beside: string[],
  rivals: Record<string, boolean>,
): Promise<SongLookUp[]> {
  const [forWhom, since] = [account, changes]
  const same = (): boolean => account === forWhom
  const read = await readTags({ songs: ids })
  if (!same()) throw new Error('signed out')
  rememberSounds(read)
  const files = read.map((file) => matchFile(file, { album: {}, songs: {} }))
  const sounds = await hearSongs(files, same)
  if (!same()) throw new Error('signed out')
  const { songs } = await findSongs(files, sounds, beside, rivals)
  if (!same()) throw new Error('signed out')
  const out = read.map((file) => ({ file, sound: sounds[file.id], found: songs[file.id] }))
  if (changes === since) {
    for (const one of out) {
      kept.set(one.file.id, { ...one, at: Date.now(), rival: rivals[one.file.id] })
    }
  }
  return out
}

/** `beside` and `rivals`: as for findSongs. A song that is gone is not in the
 * answer. */
export async function lookUpSongs(
  ids: string[],
  beside: string[],
  rivals: Record<string, boolean> = {},
): Promise<SongLookUp[]> {
  const known = new Map<string, SongLookUp>()
  for (const id of ids) {
    const one = kept.get(id)
    if (one && Date.now() - one.at < KEPT_MS && one.rival === rivals[id]) known.set(id, one)
  }
  const fresh = ids.filter((id) => !known.has(id) && !underway.has(id))
  if (fresh.length) {
    const its = Object.fromEntries(Object.entries(rivals).filter(([id]) => fresh.includes(id)))
    const asking = ask(fresh, beside, its).finally(() => {
      for (const id of fresh) if (underway.get(id) === asking) underway.delete(id)
    })
    for (const id of fresh) underway.set(id, asking)
  }
  const waiting = new Set(ids.flatMap((id) => (known.has(id) ? [] : (underway.get(id) ?? []))))
  for (const some of await Promise.all(waiting)) for (const one of some) known.set(one.file.id, one)
  return ids.flatMap((id) => known.get(id) ?? [])
}

/** Which albums are there, and which song is there twice, may be another
 * matter after any change. MusicBrainz' answers are kept by connect, so
 * looking up again is quick. */
function outdate(): void {
  changes += 1
  kept.clear()
}
emitter.on('tagsChanged', outdate)
emitter.on('songsDeleted', outdate)

export function forgetLookUps(): void {
  account += 1
  outdate()
  underway.clear()
}
