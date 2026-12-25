import type { HeardSound, ReleaseMatch, TagFile, TrackFit } from '@/services/connect/tagging'

/** Whether the files are the edition they lie beside: what the page an
 * album is matched on says, and what it takes to be written at first. */

export type Verdict =
  /** Every file is one of its songs. */
  | 'all'
  | 'partly'
  /** Most are not, but they are too few to say it is another album. */
  | 'doubtful'
  | 'wrong'

/** So many files have to speak against an edition (as _FEWEST_OFF in
 * connect/core/tag_match.py): one or two are a radio edit. */
const FEWEST_AGAINST = 3

export function fitOf(match: ReleaseMatch, file: string): TrackFit {
  const pair = match.pairs[file]
  return pair?.fit ?? (pair?.track ? 'fits' : 'none')
}

/** Belongs on the edition: a second file of a song does too. */
export function belongs(fit: TrackFit): boolean {
  return fit === 'fits' || fit === 'double'
}

export function verdictOf(fits: number, files: number): Verdict {
  if (fits >= files) return 'all'
  if (fits * 2 >= files) return 'partly'
  return files - fits >= FEWEST_AGAINST ? 'wrong' : 'doubtful'
}

/** The songs an edition is not written into unless somebody says so: those
 * heard to be another one, and of what is another album all that do not fit.
 * On the right album a song of another length is only another cut. */
export function leftOutAtFirst(match: ReleaseMatch, files: readonly TagFile[]): string[] {
  const fits = files.map(({ id }) => ({ id, fit: fitOf(match, id) }))
  const verdict = verdictOf(fits.filter(({ fit }) => belongs(fit)).length, files.length)
  return fits
    .filter(({ fit }) => (verdict === 'wrong' ? fit !== 'fits' : fit === 'other'))
    .map(({ id }) => id)
}

/** The song AcoustID hears, "Artist - Title"; '' where it knows no name.
 * It lists remixes and strays with it, whose titles are longer. */
export function heardAs(sound: HeardSound | undefined): string {
  const [song] = (sound?.songs ?? [])
    .filter(({ title }) => title)
    .sort((a, b) => a.title.length - b.title.length)
  if (!song) return ''
  const artists = song.artists.map(({ name }) => name).filter(Boolean)
  return [artists.join(', '), song.title].filter(Boolean).join(' - ')
}
