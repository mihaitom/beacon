/** Pure helpers for reshaping the play queue - kept out of the playback
 * store so they can be tested on their own. */
import type { Song } from '@/types/library'

export function sameIds(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((id, i) => id === b[i])
}

/** `next`, or `current` itself where both hold the same ids: a new array is a
 * change to Vue, and everything built on it is worked out again. */
export function keptIfSame(current: string[] | null, next: string[] | null): string[] | null {
  return current && next && sameIds(current, next) ? current : next
}

/** How many songs play between the ones at `from` and `index` in a queue of
 * `length`, going round at its end. `from` itself comes last. */
export function songsBetween(from: number, index: number, length: number): number {
  return (index - from - 1 + length) % length
}

/** Clones any song in `songs` that's already the same object reference as
 * something in `existingQueue` (or repeated within `songs` itself), so
 * addToQueue()/queueNext() never push the literal same Song object into
 * the queue twice. Two queue slots sharing one object reference is what let
 * QueueDrawer.vue's per-row identity (keyed off the object, not `id` —
 * needed since the same *song* can legitimately be queued more than once)
 * collide between unrelated rows. Only clones on an actual collision — the
 * overwhelmingly common case (no repeats) still pushes the original
 * reference unchanged, same as before this existed. */
export function dedupeForQueue(songs: Song[], existingQueue: Song[]): Song[] {
  const seen = new Set<Song>(existingQueue)
  return songs.map((t) => {
    if (seen.has(t)) return { ...t }
    seen.add(t)
    return t
  })
}

/** Puts `songs` into `queue` at `at`, and into the unshuffled order after
 * whatever precedes them here. Changes both; returns what went in, which may
 * be copies (see dedupeForQueue()). */
export function insertSongs(
  queue: Song[],
  originalQueue: Song[],
  at: number,
  songs: Song[],
): Song[] {
  const toInsert = dedupeForQueue(songs, queue)
  // Read before the splice: the song the new ones follow.
  const before = at > 0 ? queue[at - 1] : undefined
  queue.splice(at, 0, ...toInsert)
  const originalIndex = before ? originalQueue.findIndex((t) => t.id === before.id) : -1
  if (originalIndex >= 0) originalQueue.splice(originalIndex + 1, 0, ...toInsert)
  else originalQueue.push(...toInsert)
  return toInsert
}

/** Where the unshuffled order has the queue entry at `index`, or -1. A song
 * in there more than once is the one that follows what precedes it in the
 * queue, as insertSongs() put it - connect's core/party_queue.py does the
 * same. */
export function originalPlace(queue: Song[], originalQueue: Song[], index: number): number {
  const id = queue[index]?.id
  const places = originalQueue.flatMap((song, i) => (song.id === id ? [i] : []))
  if (places.length > 1) {
    for (let before = index - 1; before >= 0; before--) {
      const place = places.find((i) => originalQueue[i - 1]?.id === queue[before]!.id)
      if (place !== undefined) return place
    }
  }
  return places.at(-1) ?? -1
}

/** `queue` with `songs` moved to right after `playing`, in their order -
 * locked ones kept in place across a reshuffle (see the playback store's
 * lockedIndexes). After a reload the two orders hold different objects for
 * the same song, so one not found as such is found by its id. */
export function keptBehind(queue: Song[], playing: Song, songs: Song[]): Song[] {
  const rest = [...queue]
  const placed = [playing]
  for (const song of songs) {
    let at = rest.indexOf(song)
    if (at < 0) at = rest.findIndex((t) => t.id === song.id && !placed.includes(t))
    const entry = at < 0 ? song : rest.splice(at, 1)[0]!
    rest.splice(rest.indexOf(placed.at(-1)!) + 1, 0, entry)
    placed.push(entry)
  }
  return rest
}

export function shuffledExcept(songs: Song[], keepFirst: Song | null | undefined): Song[] {
  // Removes only the one `keepFirst` instance, not every song sharing its
  // id — a plain .filter() by id would drop *every* occurrence, silently
  // shrinking the queue whenever the same song appears twice in it.
  const rest = [...songs]
  if (keepFirst) {
    const keepIndex = rest.findIndex((t) => t.id === keepFirst.id)
    if (keepIndex >= 0) rest.splice(keepIndex, 1)
  }
  for (let i = rest.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    ;[rest[i], rest[j]] = [rest[j]!, rest[i]!]
  }
  return keepFirst ? [keepFirst, ...rest] : rest
}
