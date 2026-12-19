/** One artist on several media servers as one entry. Albums and songs stay
 * apart: those are copies with a quality, a rating and a heart of their own. */
import { artistNameKey } from '@/services/artistCredits'
import { serverOf } from '@/services/serverIds'
import type { Artist } from '@/types/library'

/** An artist's id on each server it was found on. */
export function artistIds(artist: { id: string; elsewhere?: string[] }): string[] {
  return artist.elsewhere ? [artist.id, ...artist.elsewhere] : [artist.id]
}

/** Two artists can share a name. One server listing both says so, and so do
 * two different MusicBrainz ids. */
function samePerson(group: Artist[], artist: Artist): boolean {
  return group.every(
    (known) =>
      serverOf(known.id) !== serverOf(artist.id) &&
      (!known.musicBrainzId ||
        !artist.musicBrainzId ||
        known.musicBrainzId === artist.musicBrainzId),
  )
}

/** The artists by who they are, the first one found leading each group. */
function groupArtists(artists: readonly Artist[]): Artist[][] {
  const groups: Artist[][] = []
  const byName = new Map<string, Artist[][]>()
  for (const artist of artists) {
    const name = artistNameKey(artist.name)
    let named = byName.get(name)
    if (!named) byName.set(name, (named = []))
    const group = named.find((candidate) => samePerson(candidate, artist))
    if (group) {
      group.push(artist)
      continue
    }
    const started = [artist]
    named.push(started)
    groups.push(started)
  }
  return groups
}

/** Artists who share a name without being the same, by that name. Each has a
 * key of its own, since the name does not tell them apart. */
export type Namesakes = ReadonlyMap<
  string,
  { key: string; ids: Set<string>; servers: Set<string> }[]
>

export function namesakesAmong(artists: readonly Artist[]): Namesakes {
  const byName = new Map<string, { key: string; ids: Set<string>; servers: Set<string> }[]>()
  for (const entries of groupArtists(artists)) {
    const name = artistNameKey(entries[0]!.name)
    const ids = entries.map((entry) => entry.id)
    const person = {
      key: `${name}|${ids[0]}`,
      ids: new Set(ids),
      servers: new Set(ids.map(serverOf)),
    }
    byName.set(name, [...(byName.get(name) ?? []), person])
  }
  return new Map([...byName].filter(([, people]) => people.length > 1))
}

/** The entries of one artist as one, with the id and the name of the first. */
export function mergeArtist(entries: readonly Artist[]): Artist {
  const [first, ...others] = entries as [Artist, ...Artist[]]
  if (!others.length) return first
  const pictured = entries.find((entry) => entry.imageUrl || entry.coverArtId) ?? first
  return {
    ...first,
    albumCount: entries.reduce((sum, entry) => sum + entry.albumCount, 0),
    coverArtId: pictured.coverArtId,
    imageUrl: pictured.imageUrl,
    starred: entries.some((entry) => entry.starred),
    rating: entries.find((entry) => entry.rating)?.rating ?? 0,
    albums: entries.flatMap((entry) => entry.albums),
    elsewhere: others.map((entry) => entry.id),
  }
}

export function mergeArtists(artists: readonly Artist[]): Artist[] {
  return groupArtists(artists).map(mergeArtist)
}

/** The entries of the artist `id` among `artists`, its own first. Empty for
 * one that is not listed, such as a guest without an album. */
export function entriesOf(id: string, artists: readonly Artist[]): Artist[] {
  const own = artists.find((artist) => artist.id === id)
  if (!own) return []
  const name = artistNameKey(own.name)
  const named = artists.filter((artist) => artistNameKey(artist.name) === name)
  const group = groupArtists(named).find((entries) => entries.includes(own)) ?? [own]
  return [own, ...group.filter((entry) => entry !== own)]
}
