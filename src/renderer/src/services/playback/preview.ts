/** Which songs of an album or playlist a preview plays - see
 * docs/plans/preview-with-transitions.md. connect picks which part of each
 * one (connect/core/preview.py). */

import { getArtistPreviews } from '@/services/connect/previews'
import type { Song } from '@/types/library'

export const PREVIEW_SONGS = 6
// Interludes and skits say little about the rest of the album.
const MIN_SECONDS = 45

/** Indices into `songs`: `count` of them, one at random from each of
 * `count` equal stretches of the list, in its own order - so a preview
 * covers an album from start to end, and the next one plays other songs of
 * it. Songs shorter than MIN_SECONDS only when nothing else is left; a song
 * of unknown length counts as long enough, and so does a 30-second
 * preview, whose length is the clip's, not the song's. */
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

/** A 30-second preview stands in a preview as a song whose id names where
 * it is from ("deezer:42", "itunes:de:42"); connect reads that and fetches
 * its audio there (connect/core/previews.py). */
/** So does a song that waits in the own library's import folder
 * (services/library/listening.ts). */
const PREVIEW_ID = /^(deezer|itunes|import):/
const ITUNES_ID = /^itunes:([a-z]{2}):(\d+)$/
// Whatever the song's length.
const EXTERNAL_PREVIEW_SECONDS = 30

/** Whether a song is such a preview rather than one of the library's -
 * nothing the media server knows, so nothing to star, rate or add. */
export function isExternalSong(song: Pick<Song, 'id'> | null | undefined): boolean {
  return !!song && PREVIEW_ID.test(song.id)
}

/** The song's page in the iTunes Store when its preview is Apple's, which
 * asks for that link beside it. */
export function itunesStoreUrl(song: Pick<Song, 'id'> | null | undefined): string | null {
  const match = song?.id.match(ITUNES_ID)
  return match ? `https://music.apple.com/${match[1]}/song/${match[2]}?app=itunes` : null
}

/** A track from outside the library as a song a preview can play: its
 * 30-second preview. */
export function previewSong(
  previewId: string,
  track: { title: string; artist: string; album?: string },
): Song {
  return {
    id: previewId,
    title: track.title,
    artist: track.artist,
    artistId: '',
    album: track.album ?? '',
    albumId: '',
    duration: EXTERNAL_PREVIEW_SECONDS,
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

/** An artist's top songs as songs a preview can play - empty when there are
 * none with a preview. Looked up by name, so it works for an artist outside
 * the library too; `titles` as for getArtistPreviews(). */
export async function artistPreviewSongs(
  artist: string,
  titles: readonly string[] = [],
): Promise<Song[]> {
  const tracks = await getArtistPreviews(artist, PREVIEW_SONGS, titles)
  return tracks
    .filter((track) => track.previewId)
    .map((track) => previewSong(track.previewId, track))
}
