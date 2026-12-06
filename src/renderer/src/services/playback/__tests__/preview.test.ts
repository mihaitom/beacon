import { describe, expect, it, vi } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import * as deezer from '@/services/connect/deezer'
import { artistPreviewSongs, deezerPreviewSong, pickPreviewSongs, PREVIEW_SONGS } from '../preview'

vi.mock('@/services/connect/deezer', () => ({ getDeezerTracks: vi.fn() }))

const songs = (...durations: number[]) =>
  durations.map((d, i) => makeSong(`s${i}`, { duration: d }))

describe('pickPreviewSongs', () => {
  it('takes one from each sixth of the list, in its order', () => {
    const album = songs(...Array<number>(11).fill(200))
    // The sixths of eleven: 0 | 1-2 | 3-4 | 5-6 | 7-8 | 9-10.
    expect(pickPreviewSongs(album, 6, () => 0)).toEqual([0, 1, 3, 5, 7, 9])
    expect(pickPreviewSongs(album, 6, () => 0.999)).toEqual([0, 2, 4, 6, 8, 10])
  })

  it('is another pick the next time', () => {
    const album = songs(...Array<number>(30).fill(200))
    const picks = new Set(Array.from({ length: 20 }, () => pickPreviewSongs(album).join(',')))
    expect(picks.size).toBeGreaterThan(1)
  })

  it('takes them all when there are no more than six', () => {
    expect(pickPreviewSongs(songs(200, 200, 200))).toEqual([0, 1, 2])
  })

  it('leaves out interludes, unless there is nothing else', () => {
    expect(pickPreviewSongs(songs(30, 200, 20, 200))).toEqual([1, 3])
    expect(pickPreviewSongs(songs(30, 20))).toEqual([0, 1])
    // A length the server does not know is no reason to leave a song out.
    expect(pickPreviewSongs(songs(0, 30))).toEqual([0])
  })

  it("does not take a Deezer preview's 30 seconds for an interlude", () => {
    const missing = deezerPreviewSong(7, { title: 'Bonus', artist: 'Artist' })
    expect(pickPreviewSongs([...songs(20, 200), missing])).toEqual([1, 2])
  })
})

describe('artistPreviewSongs', () => {
  const track = (deezerId: number, title: string) => ({
    deezerId,
    title,
    artist: 'Band',
    album: 'Record',
    mbid: '',
    coverArtUrl: '',
    duration: 0,
  })

  it("asks Deezer for the artist's top tracks and keeps the ones with a preview", async () => {
    vi.mocked(deezer.getDeezerTracks).mockResolvedValue([track(1, 'One'), track(0, 'None')])

    const songs = await artistPreviewSongs('Band')

    expect(deezer.getDeezerTracks).toHaveBeenCalledWith({
      op: 'artist',
      artist: 'Band',
      limit: PREVIEW_SONGS,
    })
    expect(songs.map((song) => song.title)).toEqual(['One'])
    expect(songs[0]!.id).toBe(deezerPreviewSong(1, track(1, 'One')).id)
  })
})
