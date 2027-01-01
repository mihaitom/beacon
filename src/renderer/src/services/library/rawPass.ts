/**
 * Passes over the whole catalogue without Vue's reactive proxies. Through
 * them a pass makes a proxy for every song and a dependency for every field
 * it reads, which is most of what it costs with 20,000 songs.
 *
 * What is handed out stays the reactive songs, or a heart set later would
 * not show. The fields read are not followed, so a pass that depends on one
 * that changes in place says so with followSongFields().
 */
import { isReactive, reactive, toRaw } from 'vue'

/** What changes on a song without a new catalogue: each is written in
 * markFavorite(), markRating() or notePlayed() of the library store, for
 * every copy of the song. Everything else arrives as a new list. */
const CHANGING_FIELDS = ['starred', 'rating', 'playCount', 'lastPlayed'] as const
type ChangingField = (typeof CHANGING_FIELDS)[number]

// A count per field: a heart must not have a list by play count sorted again.
const changes = reactive<Record<ChangingField, number>>({
  starred: 0,
  rating: 0,
  playCount: 0,
  lastPlayed: 0,
})

/** For whoever writes one of them, after writing. */
export function songFieldsChanged(...fields: ChangingField[]): void {
  for (const field of fields) changes[field]++
}

/** Has the running computed or watcher run again when one of `fields`
 * changes on any song. Answers with their state, for a cache to compare. */
export function followSongFields(fields: readonly string[]): string {
  return CHANGING_FIELDS.filter((field) => fields.includes(field))
    .map((field) => changes[field])
    .join()
}

/** `items` to read from, never to hand out. Follows the list, not its
 * entries. */
export function rawList<T extends object>(items: readonly T[]): T[] {
  // Asking for the iterator is what follows the list as a whole.
  items.values()
  return (toRaw(items) as T[]).map((item) => toRaw(item))
}

/** What `pick` chooses from the raw `items`, as the entries of `items`. */
export function pickRaw<T extends object>(items: readonly T[], pick: (raw: T[]) => T[]): T[] {
  const raw = rawList(items)
  const picked = pick(raw)
  if (isReactive(items)) return picked.map((item) => reactive(item) as T)
  if (raw.every((item, index) => item === items[index])) return picked
  const entries = new Map(raw.map((item, index) => [item, items[index]!]))
  return picked.map((item) => entries.get(item)!)
}
