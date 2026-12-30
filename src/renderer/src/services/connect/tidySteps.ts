import { ConnectApiError, fetchConnect } from './http'
import type { OtherSong } from './soundCheck'
import type { AlbumGap } from './tagging'

/** The steps for tidying up a collection (docs/plans/tagging-steps.md): what
 * each has found, and what is left as it is. */

export const TIDY_STEPS = ['sound', 'tags', 'artists', 'duplicates', 'names'] as const
export type TidyStepKey = (typeof TIDY_STEPS)[number]

export interface TidyNumbers {
  /** Put right since a step found it. */
  right: number
  fine: number
  /** What needs somebody. */
  open: number
  /** Left as it is by an administrator. */
  left: number
  /** Lack what a search found nobody to have: albums, of a newer library. */
  nothingMore?: number
  /** Those of `open`, and of what is unheard, that came with new music. */
  fresh: number
}

/** An artist whose songs lie on many albums, `single` of them with one song,
 * or who has `doubles`, albums that are there twice. */
export interface TidyArtist {
  id: string
  name: string
  coverArt: string
  albums: number
  single: number
  doubles: number
  /** Whether so many albums are a reason to sort them. */
  scattered: boolean
  songs: number
}

export interface TidySteps {
  /** When all steps were through, in Unix seconds, 0 for never. */
  through: number
  /** Albums that came since and that a step has something to do for;
   * `freshTagged` leaves out those that only have to be listened to. */
  fresh: number
  freshTagged: number
  skipped: TidyStepKey[]
  /** `versions` have the tags of another file too, with nothing better known
   * for them; a library from before they were told apart has none. */
  sound: TidyNumbers & { unheard: number; versions?: number; finds: OtherSong[] }
  tags: TidyNumbers & { finds: AlbumGap[] }
  artists: TidyNumbers & { finds: TidyArtist[] }
  duplicates: TidyNumbers & { searched: boolean }
  names: TidyNumbers & {
    /** False until the library has compared them once. */
    known: boolean
    counting: boolean
    /** Why they cannot be, a refusal of the tag editor's. */
    failure: string
    /** `stays` are files that have another place but cannot go there. */
    libraries: { id: number; name: string; files: number; stays: number; pattern: string }[]
    stays: number
    /** Of `stays`, for want of a value in their tags; a library from before
     * they were told apart does not say. */
    lacking?: number
    /** Libraries that could not be looked at, with a refusal each. */
    missed: { name: string; failure: string }[]
  }
}

export interface TidyLeft {
  id: string
  name: string
  artist: string
  coverArt: string
  /** That of a song. */
  albumId?: string
}

const PATH = '/own-library/tagging/steps'

/** Undefined for a library from before there were steps. */
export async function getTidySteps(): Promise<TidySteps | undefined> {
  try {
    return await fetchConnect<TidySteps>(PATH)
  } catch (error) {
    if (error instanceof ConnectApiError && error.status === 404) return undefined
    throw error
  }
}

export function skipTidyStep(step: TidyStepKey, skip: boolean): Promise<TidySteps> {
  return fetchConnect(PATH, { method: 'POST', body: { step, skip } })
}

/** From now on only music that comes later is new. */
export function setTidyThrough(): Promise<TidySteps> {
  return fetchConnect(PATH, { method: 'POST', body: { through: true } })
}

/** Leaves an album, an artist, a song or a group of duplicates as it is, or
 * brings it back by its id in listTidyLeft(). */
export function leaveTidy(step: TidyStepKey, id: string, leave: boolean): Promise<TidySteps> {
  return fetchConnect(`${PATH}/leave`, { method: 'POST', body: { step, id, leave } })
}

/** Leaves everything the step has found as it is. */
export function leaveAllTidy(step: TidyStepKey): Promise<TidySteps> {
  return fetchConnect(`${PATH}/leave`, { method: 'POST', body: { step, all: true, leave: true } })
}

export async function listTidyLeft(step: TidyStepKey): Promise<TidyLeft[]> {
  return (await fetchConnect<{ left: TidyLeft[] }>(`${PATH}/${step}/left`)).left
}

/** The songs in `sound.versions`. */
export async function listTidyVersions(): Promise<TidyLeft[]> {
  return (await fetchConnect<{ songs: TidyLeft[] }>(`${PATH}/versions`)).songs
}

/** Any artist by name, the most scattered first. */
export async function findTidyArtists(words: string): Promise<TidyArtist[]> {
  const { artists } = await fetchConnect<{ artists: TidyArtist[] }>(
    `${PATH}/artists?q=${encodeURIComponent(words)}`,
  )
  return artists
}

/** All artists there is something to sort for, the most scattered first. */
export async function openTidyArtists(): Promise<TidyArtist[]> {
  return (await fetchConnect<{ artists: TidyArtist[] }>(`${PATH}/artists?open=true`)).artists
}
