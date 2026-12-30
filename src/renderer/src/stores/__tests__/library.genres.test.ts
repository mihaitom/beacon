import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLibraryStore } from '../library'
import { mapSong } from '@/services/subsonic/mappers'
import { makeSong } from './fixtures'

beforeEach(() => {
  setActivePinia(createPinia())
})

function libraryOf(songs: ReturnType<typeof makeSong>[]) {
  const library = useLibraryStore()
  library.allSongs = songs
  vi.spyOn(library, 'fetchAllSongs').mockResolvedValue(undefined)
  return library
}

describe('genres', () => {
  it('lists every genre of a song as the server sent it, not only the first (#138)', async () => {
    const song = mapSong({
      id: 'a',
      title: 'Les Contes De Fees',
      albumId: 'sorcery',
      genre: 'Electronic',
      genres: [{ name: 'Electronic' }, { name: 'Psytrance' }],
    })
    const library = libraryOf([song])

    expect(library.genres).toEqual([
      { name: 'Electronic', albumCount: 1, songCount: 1 },
      { name: 'Psytrance', albumCount: 1, songCount: 1 },
    ])
    expect((await library.fetchSongsByGenre('Psytrance')).map(({ id }) => id)).toEqual(['a'])
  })

  it('takes two spellings as one genre, under the more common one', async () => {
    const library = libraryOf([
      makeSong('a', { albumId: '1', genre: 'rock' }),
      makeSong('b', { albumId: '2', genre: 'Rock' }),
      makeSong('c', { albumId: '2', genre: 'Rock' }),
    ])

    expect(library.genres).toEqual([{ name: 'Rock', albumCount: 2, songCount: 3 }])
    expect(await library.fetchSongsByGenre('Rock')).toHaveLength(3)
  })

  it('still reads a song that only has the one genre field', () => {
    const song = mapSong({ id: 'a', title: 'A', albumId: '1', genre: 'Pop' })
    expect(libraryOf([song]).genres.map(({ name }) => name)).toEqual(['Pop'])
  })
})
