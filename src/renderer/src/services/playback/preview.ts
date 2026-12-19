/** Which songs of an album or playlist a preview plays - see
 * docs/plans/preview-with-transitions.md. connect picks which part of each
 * one (connect/core/preview.py). */

import { getDeezerTracks } from '@/services/connect/deezer'
import type { Song } from '@/types/library'

export const PREVIEW_SONGS = 6
// Interludes and skits say little about the rest of the album.
const MIN_SECONDS = 45

/** Indices into `songs`: `count` of them, one at random from each of
 * `count` equal stretches of the list, in its own order - so a preview
 * covers an album from start to end, and the next one plays other songs of
 * it. Songs shorter than MIN_SECONDS only when nothing else is left; a song
 * of unknown length counts as long enough, and so does a Deezer preview,
 * whose length is the clip's, not the song's. */
export function pickPreviewSongs(
  songs: readonly Song[],
  count = PREVIEW_SONGS,
  random: () => number = Math.random,
): number[] {
  const all = songs.map((_, i) => i)
  const short = (song: Song) =>
    !isExternalSong(song) && song.duration > 0 && song.duration < MIN_SECONDS
  const long = all.filter((i) => !short(songs[i]!))
  const pool = long.length ? long : all
  if (pool.length <= count) return pool
  return Array.from({ length: count }, (_, k) => {
    const from = Math.floor((k * pool.length) / count)
    const to = Math.floor(((k + 1) * pool.length) / count)
    return pool[from + Math.floor(random() * (to - from))]!
  })
}

/** A Deezer preview stands in a preview as a song with this id prefix -
 * connect reads the prefix and fetches its audio from Deezer
 * (connect/core/deezer.py's PREVIEW_ID_PREFIX). */
const DEEZER_PREVIEW_PREFIX = 'deezer:'
// Deezer's previews are 30 seconds, whatever the song's length.
const DEEZER_PREVIEW_SECONDS = 30

/** Whether a song is a Deezer preview rather than one of the library's -
 * nothing the media server knows, so nothing to star, rate or add. */
export function isExternalSong(song: Pick<Song, 'id'> | null | undefined): boolean {
  return !!song?.id.startsWith(DEEZER_PREVIEW_PREFIX)
}

/** A track from outside the library as a song a preview can play: its
 * 30-second Deezer preview. */
export function deezerPreviewSong(
  deezerId: number,
  track: { title: string; artist: string; album?: string },
): Song {
  return {
    id: `${DEEZER_PREVIEW_PREFIX}${deezerId}`,
    title: track.title,
    artist: track.artist,
    artistId: '',
    album: track.album ?? '',
    albumId: '',
    duration: DEEZER_PREVIEW_SECONDS,
    trackNumber: null,
    discNumber: null,
    year: null,
    genre: null,
    coverArtId: null,
    starred: false,
    rating: 0,
    playCount: 0,
    format: null,
    bitRate: null,
    replayGain: null,
  }
}

/** An artist's top tracks on Deezer, as songs a preview can play - empty
 * when Deezer has none with a preview. Looked up by name, so it works for
 * an artist outside the library too. */
export async function artistPreviewSongs(artist: string): Promise<Song[]> {
  const tracks = await getDeezerTracks({ op: 'artist', artist, limit: PREVIEW_SONGS })
  return tracks
    .filter((track) => track.deezerId)
    .map((track) => deezerPreviewSong(track.deezerId, track))
}
