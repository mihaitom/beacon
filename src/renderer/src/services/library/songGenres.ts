/** The genres of a song or an album, and how two spellings become one. */

interface WithGenres {
  genre: string | null
  genres?: string[]
}

/** What two spellings of a genre share: "Rock" and "rock" are one. */
export function genreKey(name: string): string {
  return name.trim().toLowerCase()
}

/** Every genre, each once. `genre` alone is only the first, and all there is
 * from a plain Subsonic server or a song saved by an older Beacon. */
export function genresOf(item: WithGenres): string[] {
  const names = item.genres?.length ? item.genres : [item.genre ?? '']
  const byKey = new Map<string, string>()
  for (const name of names) {
    const key = genreKey(name)
    if (key && !byKey.has(key)) byKey.set(key, name.trim())
  }
  return [...byKey.values()]
}

/** Counts names regardless of case and calls each by its most common
 * spelling. */
export class SpellingCounter {
  private readonly spellings = new Map<string, Map<string, number>>()

  add(name: string): void {
    const key = genreKey(name)
    const counts = this.spellings.get(key) ?? new Map<string, number>()
    counts.set(name, (counts.get(name) ?? 0) + 1)
    this.spellings.set(key, counts)
  }

  totals(): { key: string; name: string; count: number }[] {
    return [...this.spellings].map(([key, counts]) => {
      // A tie goes to the capital letter, which sorts first.
      const [name] = [...counts].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))[0]!
      return { key, name, count: [...counts.values()].reduce((sum, n) => sum + n, 0) }
    })
  }
}
