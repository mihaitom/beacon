/** How much of a newly linked server's library is there already. */
import { normalize } from '@/services/stringMatch'
import { serverOf } from '@/services/serverIds'
import type { Album } from '@/types/library'

export interface Overlap {
  known: number
  total: number
}

function albumKey(album: Album): string {
  return `${normalize(album.artist)}|${normalize(album.name)}`
}

/** How many of `server`'s albums another server has by artist and title. */
export function overlapOf(server: string, albums: readonly Album[]): Overlap {
  const elsewhere = new Set<string>()
  const own: string[] = []
  for (const album of albums) {
    if (serverOf(album.id) === server) own.push(albumKey(album))
    else elsewhere.add(albumKey(album))
  }
  return { known: own.filter((key) => elsewhere.has(key)).length, total: own.length }
}

/** Worth asking whether the server should show up at all. */
export function mostlyKnown({ known, total }: Overlap): boolean {
  return known * 2 > total
}
