import { describe, expect, it } from 'vitest'
import type { SortSong, SortTarget } from '@/services/connect/artistSort'
import {
  sortAlbumCounts as counted,
  sortAlbumFates,
  sortArtistSum,
  sortedArtists,
  sortBecomes,
  sortFateText,
  sortFilling,
  sortLookUpTime,
  sortReasons,
} from '../artistSorting'

const sortAlbumCounts = (songs: SortSong[], alone = '') => counted(sortAlbumFates(songs, alone))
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
  for: '',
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
    expect(sortAlbumCounts(songs)).toMatchObject({ before: 4, after: 2 })
  })

  it('goes by what was decided', () => {
    const maybe = { why: 'best' as const, maybe: to('best-of') }
    const songs = [
      on('best-of'),
      moving('a', 'best-of', { choice: 'skip' }),
      on('b', { ...maybe, choice: 'take' }),
      on('c', maybe),
    ]
    expect(sortAlbumCounts(songs)).toMatchObject({ before: 4, after: 3 })
  })

  it('says the same once it is written, without songs that are gone', () => {
    // Its album in the library is the new one by then.
    const written = moving('a', 'best-of', { state: 'written', albumId: 'best-of' })
    expect(sortAlbumCounts([on('best-of'), written])).toMatchObject({ before: 2, after: 1 })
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
    expect(sortAlbumCounts(songs)).toMatchObject({ before: 4, after: 3 })
  })

  it('names the albums that go and those that are new', () => {
    const fuller = (release: string, album: string) => ({ ...to(release), album })
    const songs = [
      on('kept', { album: 'Kept' }),
      moving('a', 'new', { album: 'A', to: fuller('new', 'New') }),
      moving('b', 'kept', { album: 'B', to: fuller('kept', 'Kept') }),
      on('b', { album: 'B' }),
      on('s', { album: 'S', why: 'alone' }),
    ]
    const { gone, added } = sortAlbumCounts(songs, 'Singles')!
    expect(gone).toEqual(['A', 'S'])
    expect(added).toEqual(['New', 'Singles'])
  })

  it('has nothing to say where nothing moves', () => {
    expect(sortAlbumCounts([on('a'), on('b')])).toBeNull()
  })
})

it('says which track a song becomes, with the disc where there are several', () => {
  const said = (_: string, values: Record<string, unknown> = {}) => String(values.track)
  expect(sortBecomes({ ...to('a'), at: [1, 2] }, said)).toBe('3')
  expect(sortBecomes({ ...to('a'), at: [2, 0] }, said)).toBe('2-1')
  expect(sortBecomes(to('a'), said)).toBe('')
})

describe('sortAlbumFates', () => {
  const said = (key: string, values: Record<string, unknown> = {}) =>
    [key.split('.').slice(2).join('.'), ...Object.values(values)].join(' ')
  const fill = (release: string, others: number, of: number) => ({ ...to(release), others, of })

  it('counts the songs of others on an album songs go to', () => {
    // A single of one song, onto an album somebody else has a song on.
    const songs = [moving('single', 'album', { album: 'Potion', to: fill('album', 1, 14) })]
    const fates = sortAlbumFates(songs)
    expect(sortFilling(fates.get('album')!, said, String)).toBe('filling 1 14 2')
    expect(sortFateText(fates.get('single')!, said, String)).toBe('fate.gone')
    expect(counted(fates)).toMatchObject({ before: 2, after: 1, gone: ['Potion'], added: [] })
  })

  it('does not take an album for gone that others still have songs on', () => {
    const songs = [moving('sampler', 'album', { album: 'Hits', others: 18 })]
    const fates = sortAlbumFates(songs)
    expect(sortFateText(fates.get('sampler')!, said, String)).toBe('fate.torn 18 19')
    expect(counted(fates)).toMatchObject({ before: 1, after: 2, gone: [], torn: ['Hits'] })
  })

  it('goes by what was decided', () => {
    const more = { to: fill('album', 0, 10) }
    const songs = [
      moving('old', 'album', { ...more, choice: 'skip' }),
      moving('old', 'album', more),
    ]
    const text = () => sortFateText(sortAlbumFates(songs).get('old')!, said, String)
    expect(text()).toBe('fate.torn 1 2')
    songs[0]!.choice = ''
    expect(text()).toBe('fate.gone')
    songs.forEach((song) => (song.choice = 'skip'))
    expect(text()).toBe('fate.stays')
    expect(sortFilling(sortAlbumFates(songs).get('album')!, said, String)).toBe('tracks 0 10 0')
  })
})

describe('a run of several artists', () => {
  const t = (key: string, _values?: object, n?: number) => (n === undefined ? key : `${key} ${n}`)
  const artists = [
    { id: 'm', name: 'Moby' },
    { id: 'a', name: 'ATB' },
    { id: 'z', name: 'Zero 7' },
  ]

  it('has the songs of each by name, without those nothing moves for', () => {
    const songs = [
      moving('x', 'r1', { for: 'm' }),
      moving('y', 'r2', { for: 'a' }),
      moving('x', 'r3', { for: 'm' }),
    ]
    const sorted = sortedArtists(artists, songs)
    expect(sorted.map(({ name, songs: own }) => [name, own.length])).toEqual([
      ['ATB', 1],
      ['Moby', 2],
    ])
    expect(sorted[1]!.albums.map(({ key }) => key).sort()).toEqual(['r1', 'r3'])
  })

  it('says how many songs move and which albums go, but not those left', () => {
    const songs = [
      moving('gone', 'r', { for: 'a' }),
      moving('torn', 'r', { for: 'a', others: 3 }),
      moving('kept', 'r', { for: 'a', choice: 'skip' }),
    ]
    const sum = () =>
      sortArtistSum(sortedArtists(artists, songs)[0]!, sortAlbumFates(songs), t, String)
    expect(sum()).toBe('tools.sort.artists.moves 2 · tools.sort.artists.joined 1')
    for (const song of songs) song.choice = 'skip'
    expect(sum()).toBe('tools.sort.nothing')
  })

  it('says why an artist is named', () => {
    const artist = { id: 'a', name: 'A', coverArt: '', albums: 9, single: 2, songs: 20 }
    const why = (doubles: number, scattered: boolean) =>
      sortReasons({ ...artist, doubles, scattered }, t, String)
    expect(why(1, false)).toEqual(['tools.sort.artists.twice 1'])
    expect(why(0, true)).toEqual(['tools.steps.artists.spread 9'])
    expect(why(2, true)).toHaveLength(2)
    // One found by name, whom nothing is wrong with.
    expect(why(0, false)).toHaveLength(1)
  })

  it('says in minutes or hours how long it takes at most', () => {
    expect(sortLookUpTime(3, 'en')).toBe('1 minute')
    expect(sortLookUpTime(3520, 'de')).toBe('2 Stunden')
  })
})
