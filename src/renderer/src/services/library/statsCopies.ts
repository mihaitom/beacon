/** The same song on several media servers, counted once on the Stats page. */
import { toRaw } from 'vue'
import { serverOf } from '@/services/serverIds'
import { normalize } from '@/services/stringMatch'
import type { MovedInPlays } from '@/services/connect/ownLibrary'
import type { Song } from '@/types/library'

/** Seconds two servers may differ over one song's length. */
const DURATION_SLACK = 3

export interface JoinedSongs {
  songs: Song[]
  /** A copy's id -> the id of the song it is counted with. */
  countedAs: Map<string, string>
}

/** One entry per song: the first server's, the main one's where it has it,
 * with every copy's plays. Two songs of one server are never joined, so an
 * album kept in two formats stays two. Plays the own library took over from
 * a server (`moved`) are counted there already and come off here. */
export function joinCopies(songs: readonly Song[], moved: MovedInPlays): JoinedSongs {
  const countedAs = new Map<string, string>()
  const raw = toRaw(songs) as Song[]
  const servers = new Map<string, Song[]>([['', []]])
  for (const entry of raw) {
    const song = toRaw(entry)
    const server = serverOf(song.id)
    const part = servers.get(server)
    if (part) part.push(song)
    else servers.set(server, [song])
  }
  if (servers.size === 1) return { songs: raw, countedAs }

  const joined: Song[] = []
  const byName = new Map<string, number[]>()
  for (const [server, part] of servers) {
    const taken = new Set<number>()
    const added: [string, number][] = []
    for (const song of part) {
      const playCount = playsLeft(song, moved[server])
      const name = `${normalize(song.artist)}|${normalize(song.album)}|${normalize(song.title)}`
      const at = bestCopy(song, byName.get(name) ?? [], joined, taken)
      if (at === undefined) {
        added.push([name, joined.length])
        joined.push(playCount === song.playCount ? song : { ...song, playCount })
        continue
      }
      taken.add(at)
      const first = joined[at]!
      joined[at] = {
        ...first,
        playCount: first.playCount + playCount,
        rating: first.rating || song.rating,
      }
      countedAs.set(song.id, first.id)
    }
    // Only once the server is through: its own songs are no copies.
    for (const [name, at] of added) byName.set(name, [...(byName.get(name) ?? []), at])
  }
  return { songs: joined, countedAs }
}

function playsLeft(song: Song, moved: Record<string, number> | undefined): number {
  const plays = song.playCount || 0
  if (!moved) return plays
  const ref = song.id.slice(song.id.indexOf(':', 'srv:'.length) + 1)
  return Math.max(0, plays - (moved[ref] ?? 0))
}

function bestCopy(
  song: Song,
  candidates: readonly number[],
  joined: readonly Song[],
  taken: ReadonlySet<number>,
): number | undefined {
  const fitting = candidates.filter(
    (at) => !taken.has(at) && sameLength(joined[at]!.duration, song.duration),
  )
  return (
    fitting.find(
      (at) =>
        joined[at]!.trackNumber === song.trackNumber && joined[at]!.discNumber === song.discNumber,
    ) ?? fitting[0]
  )
}

function sameLength(a: number, b: number): boolean {
  return !a || !b || Math.abs(a - b) <= DURATION_SLACK
}

/** How many different songs `ids` are. */
export function countOnce(ids: readonly string[], { countedAs }: JoinedSongs): number {
  return new Set(ids.map((id) => countedAs.get(id) ?? id)).size
}

/** Plays per song id, a copy's added to the song it is counted with. */
export function sumOnce(
  plays: Record<string, number>,
  { countedAs }: JoinedSongs,
): Record<string, number> {
  if (!countedAs.size) return plays
  const sums: Record<string, number> = {}
  for (const [id, count] of Object.entries(plays)) {
    const song = countedAs.get(id) ?? id
    sums[song] = (sums[song] ?? 0) + count
  }
  return sums
}
