import type { MissingHeld } from '@/services/connect/ownLibrary'

type Translate = (key: string, named: Record<string, unknown>, plural: number) => string

/** What the accounts keep about a song, or songs, in one line: what goes
 * with it when it goes. Empty when nothing does. */
export function describeHeld(held: MissingHeld, t: Translate): string {
  return (['favourites', 'ratings', 'plays', 'playlists'] as const)
    .filter((key) => held[key] > 0)
    .map((key) => t(`tools.held.${key}`, { n: held[key] }, held[key]))
    .join(' · ')
}
