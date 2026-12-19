import { describe, expect, it } from 'vitest'
import { entriesOf, mergeArtists } from '../mergeArtists'
import type { Artist } from '@/types/library'

const artist = (id: string, name: string, more: Partial<Artist> = {}): Artist => ({
  id,
  name,
  albumCount: 1,
  coverArtId: null,
  imageUrl: null,
  starred: false,
  rating: 0,
  albums: [],
  ...more,
})

describe('mergeArtists', () => {
  it('makes one of an artist on two servers, led by the first', () => {
    const merged = mergeArtists([
      artist('1', 'Low', { albumCount: 3 }),
      artist('2', 'Can'),
      artist('srv:aaaa:9', ' low', { starred: true, rating: 4, imageUrl: 'photo' }),
    ])
    expect(merged.map(({ id }) => id)).toEqual(['1', '2'])
    expect(merged[0]).toMatchObject({
      name: 'Low',
      albumCount: 4,
      starred: true,
      rating: 4,
      imageUrl: 'photo',
      elsewhere: ['srv:aaaa:9'],
    })
  })

  it('keeps two artists apart that only share a name', () => {
    const byId = mergeArtists([
      artist('1', 'Nirvana', { musicBrainzId: 'us' }),
      artist('srv:aaaa:1', 'Nirvana', { musicBrainzId: 'uk' }),
    ])
    expect(byId).toHaveLength(2)
    // One server lists both, so they are not the same there.
    expect(mergeArtists([artist('1', 'Nirvana'), artist('2', 'Nirvana')])).toHaveLength(2)
  })

  it('gives a namesake to the one whose MusicBrainz id it has', () => {
    const merged = mergeArtists([
      artist('1', 'Nirvana', { musicBrainzId: 'us' }),
      artist('2', 'Nirvana', { musicBrainzId: 'uk' }),
      artist('srv:aaaa:1', 'Nirvana', { musicBrainzId: 'uk' }),
    ])
    expect(merged.map(({ elsewhere }) => elsewhere)).toEqual([undefined, ['srv:aaaa:1']])
  })
})

describe('entriesOf', () => {
  const all = [artist('1', 'Low'), artist('srv:aaaa:1', 'Low'), artist('srv:bbbb:1', 'Low')]

  it('starts with the one asked for, whichever server it is on', () => {
    const entries = entriesOf('srv:bbbb:1', all)
    expect(entries.map(({ id }) => id)).toEqual(['srv:bbbb:1', '1', 'srv:aaaa:1'])
  })

  it('knows nothing of an artist that is not listed', () => {
    expect(entriesOf('7', all)).toEqual([])
  })
})
