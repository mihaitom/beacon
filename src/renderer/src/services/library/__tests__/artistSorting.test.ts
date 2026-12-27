import { describe, expect, it } from 'vitest'
import type { SortSong, SortTarget } from '@/services/connect/artistSort'
import { sortAlbumCounts } from '../artistSorting'

const to = (release: string): SortTarget => ({
  release,
  track: 't',
  title: '',
  length: 0,
  album: '',
  albumArtist: '',
  date: '',
  types: [],
  of: 0,
  have: 0,
})
const on = (release: string, more: Partial<SortSong> = {}): SortSong => ({
  id: '',
  title: '',
  artist: '',
  albumId: release,
  album: '',
  coverArt: '',
  duration: 0,
  release,
  why: 'best',
  choice: '',
  state: '',
  error: '',
  detail: '',
  ...more,
})
const moving = (from: string, release: string, more: Partial<SortSong> = {}) =>
  on(from, { why: 'moves', to: to(release), ...more })

describe('sortAlbumCounts', () => {
  it('counts the albums the songs are on now and will be on', () => {
    const songs = [on('best-of'), moving('a', 'best-of'), moving('b', 'best-of'), on('c')]
    expect(sortAlbumCounts(songs)).toEqual({ before: 4, after: 2 })
  })

  it('goes by what was decided', () => {
    const maybe = { why: 'best' as const, maybe: to('best-of') }
    const songs = [
      on('best-of'),
      moving('a', 'best-of', { choice: 'skip' }),
      on('b', { ...maybe, choice: 'take' }),
      on('c', maybe),
    ]
    expect(sortAlbumCounts(songs)).toEqual({ before: 4, after: 3 })
  })

  it('says the same once it is written, without songs that are gone', () => {
    // Its album in the library is the new one by then.
    const written = moving('a', 'best-of', { state: 'written', albumId: 'best-of' })
    expect(sortAlbumCounts([on('best-of'), written])).toEqual({ before: 2, after: 1 })
    expect(sortAlbumCounts([on('best-of'), written, on('x', { why: 'gone' })])?.before).toBe(2)
  })

  it('counts songs without a release by their album, and those set aside as one', () => {
    const aside = { why: 'alone' as const, by: { id: 'p', name: 'Patsy' } }
    const songs = [
      on('', { albumId: 'one' }),
      on('', { albumId: 'two' }),
      on('s1', aside),
      on('s2', aside),
    ]
    expect(sortAlbumCounts(songs)).toEqual({ before: 4, after: 3 })
  })

  it('has nothing to say where nothing moves', () => {
    expect(sortAlbumCounts([on('a'), on('b')])).toBeNull()
  })
})
