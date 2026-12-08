// What a radio and Autoplay draw on with more than one media server.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { similarSongs } from '../playback/similar'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { useRecommendationsStore } from '../recommendations'
import { getSimilarArtists } from '@/services/connect/recommendations'
import type { LinkedServer } from '@/services/connect/linkedServers'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Song } from '@/types/library'
import { makeSong } from './fixtures'

vi.mock('@/services/connect/recommendations', () => ({ getSimilarArtists: vi.fn() }))

const song = (id: string, artist: string) => makeSong(id, { artist, title: `Title ${id}` })
const seed = song('seed', 'Low')
const ids = (songs: Song[]) => songs.map(({ id }) => id)

function setUp(similar: Song[] | Error, plexPassRequired = false) {
  const getSimilarSongs2 = vi.fn(async () => {
    if (similar instanceof Error) throw similar
    return { songs: similar, plexPassRequired }
  })
  const library = useLibraryStore()
  vi.spyOn(library, 'client').mockReturnValue({ getSimilarSongs2 } as unknown as SubsonicClient)
  library.allSongs = [
    seed,
    song('1', 'Can'),
    song('srv:aaaa:1', 'Can'),
    song('srv:aaaa:2', 'Neu!'),
    song('srv:aaaa:3', 'Abba'),
  ]
  library.allSongs.push({ ...seed, id: 'srv:aaaa:seed' })
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  vi.restoreAllMocks()
  vi.clearAllMocks()
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  vi.mocked(getSimilarArtists).mockResolvedValue([{ name: 'Neu!', mbid: '', score: 1 }])
  useLinkedServersStore().servers = [
    { key: 'aaaa', name: 'Attic', server_type: 'jellyfin' } as LinkedServer,
  ]
})

describe('similarSongs', () => {
  it('asks nobody else with one server', async () => {
    useLinkedServersStore().servers = []
    setUp([song('1', 'Can')])
    expect(ids((await similarSongs(seed, [seed])).songs)).toEqual(['1'])
    expect(getSimilarArtists).not.toHaveBeenCalled()
  })

  it('adds the same and similar artists of the other server, never the seed again', async () => {
    setUp([song('1', 'Can')])
    const { songs } = await similarSongs(seed, [seed])
    expect(ids(songs)).toEqual(['1', 'srv:aaaa:2', 'srv:aaaa:1'])
  })

  it('goes by the server’s own answer with the lookup switched off', async () => {
    useRecommendationsStore().enabled = false
    setUp([song('1', 'Can')])
    expect(ids((await similarSongs(seed, [seed])).songs)).toEqual(['1', 'srv:aaaa:1'])
    expect(getSimilarArtists).not.toHaveBeenCalled()
  })

  it('does not wait long for the lookup', async () => {
    vi.useFakeTimers()
    try {
      vi.mocked(getSimilarArtists).mockReturnValue(new Promise(() => {}))
      setUp([song('1', 'Can')])
      const asked = similarSongs(seed, [seed])
      await vi.advanceTimersByTimeAsync(3000)
      expect(ids((await asked).songs)).toEqual(['1', 'srv:aaaa:1'])
    } finally {
      vi.useRealTimers()
    }
  })

  it('leaves out a server that is switched off', async () => {
    setUp([song('1', 'Can')])
    useLibraryFoldersStore().leaveOut('aaaa')
    expect(ids((await similarSongs(seed, [seed])).songs)).toEqual(['1'])
  })

  it('plays on from elsewhere when the seed’s server cannot say', async () => {
    setUp([], true)
    const answer = await similarSongs(seed, [seed])
    expect(ids(answer.songs)).toEqual(['srv:aaaa:2'])
    expect(answer.plexPassRequired).toBe(false)
    setUp(new Error('gone'))
    expect(ids((await similarSongs(seed, [seed])).songs)).toEqual(['srv:aaaa:2'])
  })

  it('says why there is nothing at all', async () => {
    vi.mocked(getSimilarArtists).mockResolvedValue([])
    setUp([], true)
    expect((await similarSongs(seed, [seed])).plexPassRequired).toBe(true)
    setUp(new Error('gone'))
    await expect(similarSongs(seed, [seed])).rejects.toThrow('gone')
  })
})
