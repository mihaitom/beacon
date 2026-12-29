import { ConnectApiError, fetchConnect } from './http'

/** The songs of artists put onto the albums they belong on
 * (library/internal/sorting). There is one run at a time, kept by the library
 * until it is discarded or another takes its place. */

export type SortCompilations = 'dissolve' | 'equal' | 'gather'

export interface SortOptions {
  /** '' as the settings of the library say. */
  compilations: '' | SortCompilations
  /** Albums mostly there are taken apart as well. */
  whole: boolean
  /** All songs are placed anew, whatever they are on, for the fullest albums.
   * Absent from a run of an older library. */
  fresh?: boolean
  /** Editions of one album are put together and nothing else, whatever the
   * others say. */
  join?: boolean
  /** The album for songs out on compilations only, '' to leave them there. */
  alone: string
}

/** A track of a release at MusicBrainz. */
export interface SortTarget {
  release: string
  track: string
  title: string
  length: number
  album: string
  albumArtist: string
  date: string
  types: string[]
  various?: boolean
  /** Its tracks, and how many of them the library has already. */
  of: number
  have: number
  /** How many without any song of the run. Absent from an older library. */
  others?: number
  /** Its disc, and how many tracks come before it there, where known. */
  at?: [number | null, number | null] | null
  /** AcoustID hears another version in the file. */
  otherSound?: boolean
}

export type SortWhy =
  | 'moves'
  | 'alone'
  /** Why it stays: */
  | 'whole'
  | 'best'
  | 'there'
  | 'unknown'
  /** MusicBrainz does not have it on its album. */
  | 'unlisted'
  /** Neither its tags nor its sound say what it is. */
  | 'unheard'
  | 'strange'
  | 'gone'
  /** Its tags are others since it was looked up. */
  | 'changed'

/** Whether a song is right where it is, by MusicBrainz. */
export type SortFits = 'listed' | 'other_length' | 'unlisted' | 'no_album' | 'unknown'

export interface SortSong {
  id: string
  /** The id of the artist of the run it is sorted for. */
  for: string
  /** Absent from an older library. */
  library?: number
  title: string
  artist: string
  albumId: string
  album: string
  coverArt: string
  duration: number
  /** What its tags named when it was looked up, '' for none. Stays that when
   * the song is written. */
  release?: string
  /** How many songs its album has that are not in the run. */
  others?: number
  /** Missing until all are looked up. */
  why: SortWhy | ''
  /** Where it goes, or the better album that has it already. */
  to?: SortTarget
  /** An album of its artist's with another version of it. */
  maybe?: SortTarget
  /** Its track on the album it is on, where MusicBrainz has it there. */
  now?: SortTarget
  /** Missing in a result from before this was looked at. */
  fits?: SortFits
  /** Whose song it is, of one that is set aside. */
  by?: { id: string; name: string }
  choice: '' | 'skip' | 'take'
  state: '' | 'queued' | 'written' | 'failed' | 'undone'
  error: string
  detail: string
  /** What wrote it, for taking it back. */
  changeId?: string
}

export interface SortRun {
  id: string
  artists: { id: string; name: string }[]
  /** Of the only one, '' with several. */
  artistId: string
  /** What it is called where there is room for one name. */
  artist: string
  options: SortOptions
  /** What became of the option of that name. */
  compilations: '' | SortCompilations
  state: 'looking' | 'stopped' | 'ready' | 'writing' | 'undoing'
  looked: number
  total: number
  done: number
  doing: number
  /** For an answer of MusicBrainz' that did not come. */
  waiting: boolean
  /** A library's folder is out of reach. Not told by an older library. */
  unreachable?: boolean
  /** Files with a second name are written too. */
  hardlinks?: boolean
  rev: string
  /** False when `songs` are only those changed since the state asked about. */
  full: boolean
  songs: SortSong[]
}

const PATH = '/own-library/sorting'

async function post(what: string, since?: string, body?: object): Promise<SortRun | null> {
  const query = since ? `?since=${encodeURIComponent(since)}` : ''
  const answer = await fetchConnect<{ run: SortRun | null }>(`${PATH}/${what}${query}`, {
    method: 'POST',
    ...(body ? { body } : {}),
  })
  return answer.run
}

/** Undefined for a library from before there was sorting. */
export async function getSortRun(since?: string): Promise<SortRun | null | undefined> {
  try {
    const query = since ? `?since=${encodeURIComponent(since)}` : ''
    return (await fetchConnect<{ run: SortRun | null }>(`${PATH}${query}`)).run
  } catch (error) {
    if (error instanceof ConnectApiError && error.status === 404) return undefined
    throw error
  }
}

export const startSort = (artists: string[], options: SortOptions) =>
  post('start', undefined, { artists, options })
export const setSortOptions = (options: SortOptions, since?: string) =>
  post('options', since, options)
export const chooseSort = (songs: string[], choice: SortSong['choice'], since?: string) =>
  post('choose', since, { songs, choice })
export const stopSort = (since?: string) => post('stop', since)
export const resumeSort = (since?: string) => post('resume', since)
export const writeSort = (hardlinks: boolean, since?: string) => post('write', since, { hardlinks })
export const undoSort = (since?: string) => post('undo', since)
export async function discardSort(): Promise<void> {
  await fetchConnect(PATH, { method: 'DELETE' })
}
