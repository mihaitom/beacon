/** MusicBrainz' primary and secondary release types, in its spelling, and
 * Best-of: a compilation of one artist's songs, told apart by connect. The
 * library takes no others (library/internal/api/tag_preferences.go). */
export const RELEASE_TYPES = [
  'Album',
  'Single',
  'EP',
  'Broadcast',
  'Other',
  'Compilation',
  'Best-of',
  'Soundtrack',
  'Spokenword',
  'Interview',
  'Audiobook',
  'Audio drama',
  'Live',
  'Remix',
  'DJ-mix',
  'Mixtape/Street',
  'Demo',
  'Field recording',
] as const

/** A release type in words, however the server spells it. One the app has
 * no word for is shown as it comes. */
export function releaseTypeName(
  type: string,
  t: (key: string) => string,
  te: (key: string) => boolean,
): string {
  const name = type
    .toLowerCase()
    .replace(/\/.*/, '')
    .replace(/[^a-z]/g, '')
  const key = `library.releaseTypes.${name}`
  return name && te(key) ? t(key) : type.charAt(0).toUpperCase() + type.slice(1)
}
