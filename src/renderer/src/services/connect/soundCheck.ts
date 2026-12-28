import { ConnectApiError, fetchConnect } from './http'

/** Whether the songs of Beacon's own library sound like what their tags say
 * (library/internal/soundcheck). */

/** The counts are of songs. */
export interface SoundCheckStatus {
  running: boolean
  /** For AcoustID or the music folder to be back. */
  waiting: boolean
  /** Stopped, as AcoustID has to be connected first. */
  keyNeeded: boolean
  /** Why it ended before it was through: `failed`, where the log says more, or
   * `no_fingerprints` with an ffmpeg that cannot make any. */
  failure: '' | 'failed' | 'no_fingerprints'
  songs: number
  /** Those whose result still holds: new and retagged ones have none. */
  checked: number
  /** Without those whose tags somebody said are right. */
  other: number
  unknown: number
  unreadable: number
}

/** The other file with a song's tags, which sounds different. */
export interface SoundRival {
  id: string
  path: string
  /** The tags are that file's. Otherwise nobody can say whose they are. */
  sure: boolean
  /** The two sound nearly the same, and may be one song after all. */
  alike: boolean
}

/** A song that sounds like another one than its tags say. */
export interface OtherSong {
  id: string
  title: string
  artist: string
  albumId: string
  album: string
  path: string
  duration: number
  heardTitle: string
  heardArtist: string
  /** Its album's. */
  coverArt?: string
  /** What chooseForSound() was given last. */
  choice?: unknown
  /** Absent for one that sounds like another song. */
  rival?: SoundRival
}

const PATH = '/own-library/sound-check'

function post(what: string, body?: object): Promise<SoundCheckStatus> {
  return fetchConnect(`${PATH}/${what}`, { method: 'POST', ...(body ? { body } : {}) })
}

/** Undefined for a library from before there was a check. */
export async function getSoundCheck(): Promise<SoundCheckStatus | undefined> {
  try {
    return await fetchConnect<SoundCheckStatus>(PATH)
  } catch (error) {
    if (error instanceof ConnectApiError && error.status === 404) return undefined
    throw error
  }
}

/** The first thousand, the songs of an album together. */
export async function listOtherSongs(): Promise<OtherSong[]> {
  return (await fetchConnect<{ songs: OtherSong[] }>(`${PATH}/songs`)).songs
}

/** `again`: also the songs that have a result. */
export const startSoundCheck = (again = false) => post('start', { again })
export const stopSoundCheck = () => post('stop')
/** Keeps what is to be done with a song until it is written, null for nothing. */
export async function chooseForSound(song: string, choice: object | null): Promise<void> {
  await fetchConnect(`${PATH}/choose`, { method: 'POST', body: { song, choice } })
}
/** The tags are right, whatever AcoustID says; or not after all. */
export const acceptSound = (songs: string[], accepted: boolean) =>
  post('accept', { songs, accepted })
