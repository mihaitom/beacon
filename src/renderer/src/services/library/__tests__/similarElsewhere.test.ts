import { describe, expect, it } from 'vitest'
import { pickByArtists, recordingKey } from '../similarElsewhere'
import { makeSong } from '@/stores/__tests__/fixtures'

const songs = (artist: string, count: number) =>
  Array.from({ length: count }, (_, i) =>
    makeSong(`${artist}-${i}`, { artist, title: `${artist} ${i}` }),
  )

describe('pickByArtists', () => {
  it('lets the artists take turns, closest first, and none of them fill the list', () => {
    const picked = pickByArtists(
      [...songs('Can', 2), ...songs('Low', 40), ...songs('Abba', 9)],
      new Set(['low', 'can']),
      new Set(),
    )
    expect(picked.slice(0, 4).map(({ artist }) => artist)).toEqual(['Low', 'Can', 'Low', 'Can'])
    expect(picked).toHaveLength(7)
  })

  it('takes a song with several performers for one of them', () => {
    const duet = makeSong('1', { artist: 'Abba feat. Low' })
    expect(pickByArtists([duet], new Set(['low']), new Set())).toEqual([duet])
  })

  it('brings no recording that is there already, nor the same one twice', () => {
    const [first, second] = songs('Low', 2) as [ReturnType<typeof makeSong>, never]
    const taken = new Set([recordingKey(first)])
    expect(pickByArtists([first, second, second], new Set(['low']), taken)).toEqual([second])
    expect(pickByArtists([second], new Set(['low']), taken)).toEqual([])
  })
})
