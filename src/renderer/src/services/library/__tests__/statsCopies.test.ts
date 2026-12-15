import { describe, expect, it } from 'vitest'
import { makeSong } from '@/stores/__tests__/fixtures'
import { countOnce, joinCopies, sumOnce } from '../statsCopies'

const same = (id: string, over = {}) => makeSong(id, { title: 'Same', ...over })
const plays = (joined: ReturnType<typeof joinCopies>) =>
  joined.songs.map((song) => [song.id, song.playCount])

describe('joinCopies', () => {
  it('leaves one server as it is, songs kept twice included', () => {
    const songs = [same('a', { playCount: 1 }), same('b', { playCount: 2 })]
    const joined = joinCopies(songs, {})
    expect(joined.songs).toEqual(songs)
    expect(joined.countedAs.size).toBe(0)
  })

  it('joins across servers under the main one, whatever order they come in', () => {
    const joined = joinCopies(
      [
        same('srv:x:1', { playCount: 2, rating: 4 }),
        same('srv:y:1', { playCount: 3, artist: 'TEST ARTIST', duration: 182 }),
        same('a', { playCount: 5 }),
      ],
      {},
    )
    expect(plays(joined)).toEqual([['a', 10]])
    expect(joined.songs[0]!.rating).toBe(4)
    expect(countOnce(['a', 'srv:x:1', 'srv:y:1', 'else'], joined)).toBe(2)
    expect(sumOnce({ a: 1, 'srv:x:1': 2, else: 4 }, joined)).toEqual({ a: 3, else: 4 })
  })

  it('joins the copies on two linked servers when the main one lacks the song', () => {
    const joined = joinCopies([same('srv:x:1', { playCount: 2 }), same('srv:y:1')], {})
    expect(plays(joined)).toEqual([['srv:x:1', 2]])
  })

  it('keeps apart what is not the same recording', () => {
    const joined = joinCopies(
      [
        same('a'),
        same('srv:x:length', { duration: 300 }),
        same('srv:x:album', { album: 'Live' }),
        same('srv:x:artist', { artist: 'Cover Band' }),
      ],
      {},
    )
    expect(joined.songs).toHaveLength(4)
  })

  it('pairs an album kept in two formats one to one, by its track', () => {
    const joined = joinCopies(
      [
        same('a1', { trackNumber: 1 }),
        same('a2', { trackNumber: 2 }),
        same('srv:x:2', { trackNumber: 2 }),
        same('srv:x:1', { trackNumber: 1 }),
        same('srv:x:3', { trackNumber: 3 }),
      ],
      {},
    )
    expect(Object.fromEntries(joined.countedAs)).toEqual({ 'srv:x:2': 'a2', 'srv:x:1': 'a1' })
    expect(joined.songs.map((song) => song.id)).toEqual(['a1', 'a2', 'srv:x:3'])
  })

  it('takes off what the own library took over, never below nothing', () => {
    const songs = [
      same('a', { playCount: 10 }),
      same('srv:x:1', { playCount: 12 }),
      makeSong('srv:x:with:colon', { playCount: 1 }),
    ]
    const joined = joinCopies(songs, { x: { '1': 10, 'with:colon': 4 } })
    expect(plays(joined)).toEqual([
      ['a', 12],
      ['srv:x:with:colon', 0],
    ])
    // The library's own songs stay untouched.
    expect(songs[1]!.playCount).toBe(12)
  })
})
