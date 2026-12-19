/** Putting the lists of several media servers together. */
import { toRaw } from 'vue'
import { serverOf } from '@/services/serverIds'
import { shuffled } from '@/services/shuffle'
import type { Album } from '@/types/library'

export type AlbumListType = 'newest' | 'frequent' | 'recent' | 'random'

/** `all` with one server's part replaced, the servers in the order of
 * `servers` and whatever is not on one of them left out. */
export function withServerPart<T extends { id: string }>(
  all: readonly T[],
  server: string,
  items: T[],
  servers: readonly string[],
): T[] {
  if (servers.length === 1 && servers[0] === server) return items
  const parts = new Map<string, T[]>(servers.map((key) => [key, []]))
  // Raw: the catalogue is tens of thousands of items, and reading every id
  // through a reactive proxy takes longer than everything else here.
  for (const entry of toRaw(all)) parts.get(serverOf(toRaw(entry).id))?.push(entry)
  if (parts.has(server)) parts.set(server, items)
  return [...parts.values()].flat()
}

export function serverPart<T extends { id: string }>(all: readonly T[], server: string): T[] {
  return toRaw(all).filter((entry) => serverOf(toRaw(entry).id) === server)
}

export function hasServerPart(all: readonly { id: string }[], server: string): boolean {
  return toRaw(all).some((entry) => serverOf(toRaw(entry).id) === server)
}

/** Whether the main server's part of a list is there; it always comes first. */
export function hasMain(list: readonly { id: string }[]): boolean {
  return list.length > 0 && !serverOf(list[0]!.id)
}

/** One from each list in turn. */
export function interleave<T>(lists: readonly (readonly T[])[]): T[] {
  const longest = Math.max(0, ...lists.map((list) => list.length))
  const merged: T[] = []
  for (let i = 0; i < longest; i++) {
    for (const list of lists) if (i < list.length) merged.push(list[i]!)
  }
  return merged
}

const collator = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true })

/** Several servers' items, each server's in its own order by name, as one
 * list by name. A server's order is kept rather than sorted over: it knows
 * best where an accented or numbered name goes. */
export function mergeByName<T extends { id: string; name: string; sortName?: string | null }>(
  items: readonly T[],
): T[] {
  const parts = new Map<string, { item: T; name: string }[]>()
  for (const item of items) {
    const raw = toRaw(item)
    const server = serverOf(raw.id)
    const entry = { item, name: raw.sortName || raw.name }
    const part = parts.get(server)
    if (part) part.push(entry)
    else parts.set(server, [entry])
  }
  if (parts.size < 2) return items as T[]
  const queues = [...parts.values()].map((entries) => ({ entries, at: 0 }))
  const merged: T[] = []
  while (merged.length < items.length) {
    let first: (typeof queues)[number] | null = null
    for (const queue of queues) {
      const head = queue.entries[queue.at]
      if (!head) continue
      const best = first?.entries[first.at]
      if (!best || collator.compare(head.name, best.name) < 0) first = queue
    }
    merged.push(first!.entries[first!.at++]!.item)
  }
  return merged
}

const RANK: Record<Exclude<AlbumListType, 'random'>, (album: Album) => number> = {
  newest: (album) => Date.parse(album.created ?? ''),
  recent: (album) => Date.parse(album.played ?? ''),
  frequent: (album) => album.playCount ?? NaN,
}

/** Album lists each server has sorted for itself, as one of `size`. Where
 * one of them does not say what it sorted by, they take turns. */
export function mergeAlbumLists(type: AlbumListType, lists: Album[][], size: number): Album[] {
  const filled = lists.filter((list) => list.length)
  if (filled.length < 2) return (filled[0] ?? []).slice(0, size)
  if (type === 'random') return shuffled(interleave(filled).slice(0, size))
  const rank = RANK[type]
  const albums = filled.flat()
  if (albums.some((album) => Number.isNaN(rank(album)))) return interleave(filled).slice(0, size)
  return albums.sort((a, b) => rank(b) - rank(a)).slice(0, size)
}
