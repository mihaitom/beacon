import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album, Artist, Playlist } from '@/types/library'
import { useLinkedServersStore } from '../linkedServers'
import type { LinkedServer } from '@/services/connect/linkedServers'
import { makeSong } from './fixtures'

/** Several libraries on one server (#108, docs/plans/multi-library.md): the
 * catalogue stays whole, and what each library holds narrows browsing. */

const cache = vi.hoisted(
  () => new Map<string, { items: unknown[]; fetchedAt: number; schema?: number }>(),
)

vi.mock('@/services/library/libraryCacheStore', () => ({
  LEGACY_CACHE_KEY: 'beacon.library-cache',
  readLibraryField: vi.fn(async (key: string) => cache.get(key) ?? null),
  writeLibraryField: vi.fn((key: string, items: unknown[], fetchedAt = Date.now(), schema = 1) => {
    cache.set(key, { items: structuredClone(items), fetchedAt, schema })
  }),
  clearLibraryFields: vi.fn((keys: string[]) => {
    for (const key of keys) cache.delete(key)
  }),
}))

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const album = (id: string) => ({ id, name: id, artist: 'A', artistId: 'ar' }) as Album
const artist = (id: string) => ({ id, name: id, albums: [] }) as unknown as Artist

const OFFICIAL = { id: '1', albumIds: ['al-official'], artistIds: ['ar-official'] }
const LIVE = { id: '2', albumIds: ['al-live'], artistIds: ['ar-live'] }

function twoLibraries(selected: string[]): void {
  const folders = useLibraryFoldersStore()
  folders.setFolders([
    { id: '1', name: 'Official' },
    { id: '2', name: 'Live' },
  ])
  folders.adopt(selected)
  useLibraryStore().folderMembership = [OFFICIAL, LIVE]
}

function stubClient(overrides: Record<string, unknown>): Record<string, ReturnType<typeof vi.fn>> {
  const client = {
    getMusicFolders: vi.fn().mockResolvedValue([]),
    getAlbumList2: vi.fn().mockResolvedValue([]),
    getArtists: vi.fn().mockResolvedValue([]),
    getStarred2: vi.fn().mockResolvedValue({ artists: [], albums: [], songs: [] }),
    ...overrides,
  } as Record<string, ReturnType<typeof vi.fn>>
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue(client as unknown as SubsonicClient)
  return client
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  cache.clear()
  vi.restoreAllMocks()
})

describe('the selection that reaches the server', () => {
  it('is empty with a single library, whatever was stored', () => {
    const folders = useLibraryFoldersStore()
    folders.setFolders([{ id: '1', name: 'Music' }])
    folders.adopt(['1'])
    expect(folders.choosable).toBe(false)
    expect(folders.active).toEqual([])
  })

  it('drops a library the server no longer lists, but keeps it stored', () => {
    twoLibraries(['2', 'gone'])
    const folders = useLibraryFoldersStore()
    expect(folders.active).toEqual(['2'])
    expect(folders.selected).toEqual(['2', 'gone'])
  })

  it('is "all" when every library is picked, or none of them is left', () => {
    twoLibraries(['1', '2'])
    expect(useLibraryFoldersStore().active).toEqual([])
    twoLibraries(['gone'])
    expect(useLibraryFoldersStore().active).toEqual([])
  })

  it('pushes the user’s own choice to the account, not an adopted one', async () => {
    const { pushAccountSettings } = await import('@/services/connect/accountSettings')
    const folders = useLibraryFoldersStore()
    folders.adopt(['1'])
    await vi.dynamicImportSettled()
    expect(pushAccountSettings).not.toHaveBeenCalled()
    folders.select(['2', '2'])
    await vi.dynamicImportSettled()
    expect(pushAccountSettings).toHaveBeenCalledWith({ libraryFolders: ['2'] })
  })
})

describe('what browsing shows', () => {
  beforeEach(() => {
    const library = useLibraryStore()
    library.allSongs = [
      makeSong('official', { albumId: 'al-official' }),
      makeSong('live', { albumId: 'al-live' }),
      makeSong('new', { albumId: 'al-scanned-since' }),
    ]
    library.albums = [album('al-official'), album('al-live'), album('al-scanned-since')]
    library.artists = [artist('ar-official'), artist('ar-live')]
  })

  it('narrows songs, albums and artists to the selected library', () => {
    twoLibraries(['2'])
    const library = useLibraryStore()
    expect(library.visibleSongs.map((s) => s.id)).toEqual(['live', 'new'])
    expect(library.visibleAlbums.map((a) => a.id)).toEqual(['al-live', 'al-scanned-since'])
    expect(library.visibleArtists.map((a) => a.id)).toEqual(['ar-live'])
  })

  it('keeps the whole catalogue for lookups by id', () => {
    twoLibraries(['2'])
    expect(useLibraryStore().allSongs).toHaveLength(3)
  })

  it('tells by its scope key when the map makes the selection count', () => {
    const library = useLibraryStore()
    twoLibraries(['2'])
    library.folderMembership = []
    const before = library.scopeKey
    library.folderMembership = [OFFICIAL, LIVE]
    expect(library.scopeKey).not.toBe(before)
  })

  it('shows everything when all libraries are selected', () => {
    twoLibraries([])
    const library = useLibraryStore()
    expect(library.visibleSongs).toHaveLength(3)
    expect(library.albumInScope).toBeNull()
  })

  it('shows everything while it does not know what the libraries hold', () => {
    twoLibraries(['2'])
    useLibraryStore().folderMembership = []
    expect(useLibraryStore().visibleSongs).toHaveLength(3)
  })

  it('counts genres in the selection only', () => {
    twoLibraries(['1'])
    const library = useLibraryStore()
    library.allSongs = [
      makeSong('a', { albumId: 'al-official', genre: 'Rock' }),
      makeSong('b', { albumId: 'al-live', genre: 'Jazz' }),
    ]
    expect(library.genres.map((genre) => genre.name)).toEqual(['Rock'])
  })

  it('names the library of an album only while more than one is shown', () => {
    twoLibraries([])
    const library = useLibraryStore()
    expect(library.albumLibraryName('al-live')).toBe('Live')
    twoLibraries(['2'])
    expect(library.albumLibraryName('al-live')).toBeNull()
  })

  it('keeps an artist page from going blank outside the selection', () => {
    twoLibraries(['1'])
    const library = useLibraryStore()
    expect(library.albumsInScope([album('al-live')]).map((a) => a.id)).toEqual(['al-live'])
    expect(
      library.albumsInScope([album('al-live'), album('al-official')]).map((a) => a.id),
    ).toEqual(['al-official'])
  })
})

describe('asking the server', () => {
  it('learns what each library holds, one library at a time', async () => {
    const client = stubClient({
      getMusicFolders: vi.fn().mockResolvedValue([
        { id: '1', name: 'Official' },
        { id: '2', name: 'Live' },
      ]),
      getAlbumList2: vi.fn(async (_t: string, _s: number, _o: number, folders: string[]) => [
        album(`al-${folders[0]}`),
      ]),
      getArtists: vi.fn(async (folders: string[]) => [artist(`ar-${folders[0]}`)]),
    })

    await useLibraryStore().fetchMusicFolders()

    expect(client.getAlbumList2).toHaveBeenCalledWith('alphabeticalByName', 500, 0, ['1'])
    expect(client.getAlbumList2).toHaveBeenCalledWith('alphabeticalByName', 500, 0, ['2'])
    expect(useLibraryStore().folderMembership).toEqual([
      { id: '1', albumIds: ['al-1'], artistIds: ['ar-1'] },
      { id: '2', albumIds: ['al-2'], artistIds: ['ar-2'] },
    ])
  })

  it('does not ask what a single library holds', async () => {
    const client = stubClient({
      getMusicFolders: vi.fn().mockResolvedValue([{ id: '1', name: 'Music' }]),
    })
    await useLibraryStore().fetchMusicFolders()
    expect(client.getAlbumList2).not.toHaveBeenCalled()
    expect(useLibraryStore().folderMembership).toEqual([])
  })

  it('asks again when the libraries changed since the map was cached', async () => {
    const library = useLibraryStore()
    let folders = [
      { id: '1', name: 'Official' },
      { id: '2', name: 'Live' },
    ]
    const client = stubClient({
      getMusicFolders: vi.fn(async () => folders),
    })
    await library.fetchMusicFolders()
    expect(client.getArtists).toHaveBeenCalledTimes(2)

    await library.fetchMusicFolders()
    expect(client.getArtists).toHaveBeenCalledTimes(2) // fresh cache, same libraries

    folders = [...folders, { id: '3', name: 'Vinyl' }]
    await library.fetchMusicFolders()
    expect(client.getArtists).toHaveBeenCalledTimes(5)
    expect(library.folderMembership.map((entry) => entry.id)).toEqual(['1', '2', '3'])

    // As many as before, but not the same ones.
    folders = [folders[0]!, folders[1]!, { id: '4', name: 'Tapes' }]
    await library.fetchMusicFolders()
    expect(library.folderMembership.map((entry) => entry.id)).toEqual(['1', '2', '4'])
  })

  it('reloads the catalogue when the libraries this user may see changed', async () => {
    const library = useLibraryStore()
    let folders = [{ id: '1', name: 'Official' }]
    stubClient({ getMusicFolders: vi.fn(async () => folders) })
    const reload = vi.spyOn(library, 'reloadAfterScan').mockResolvedValue()

    await library.fetchMusicFolders()
    await library.fetchMusicFolders()
    expect(reload).not.toHaveBeenCalled() // the first start, then the same libraries

    folders = [...folders, { id: '2', name: 'Live' }]
    await library.fetchMusicFolders()
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('does not take a failed or unknown library list for a change', async () => {
    const library = useLibraryStore()
    const getMusicFolders = vi.fn().mockResolvedValue([{ id: '1', name: 'Official' }])
    stubClient({ getMusicFolders })
    const reload = vi.spyOn(library, 'reloadAfterScan').mockResolvedValue()
    await library.fetchMusicFolders()

    getMusicFolders.mockResolvedValue([])
    await library.fetchMusicFolders()
    getMusicFolders.mockResolvedValue([{ id: '1', name: 'Official' }])
    await library.fetchMusicFolders()

    expect(reload).not.toHaveBeenCalled()
  })

  it('narrows the server-sorted Home lists and the favourites to the selection', async () => {
    twoLibraries(['2'])
    const client = stubClient({})
    const library = useLibraryStore()

    await library.fetchRandomAlbums(10)
    await library.fetchNewestAlbums(10)
    await library.fetchStarred()

    expect(client.getAlbumList2).toHaveBeenCalledWith('random', 10, 0, ['2'])
    expect(client.getAlbumList2).toHaveBeenCalledWith('newest', 10, 0, ['2'])
    expect(client.getStarred2).toHaveBeenCalledWith(['2'])
  })

  it('leaves the full catalogue unscoped', async () => {
    twoLibraries(['2'])
    const client = stubClient({})
    await useLibraryStore().fetchAlbums()
    expect(client.getAlbumList2).toHaveBeenCalledWith('alphabeticalByName', 500, 0, [])
  })
})

describe('the playlists shown', () => {
  const mine = { id: 'pl-main', name: 'Main' } as Playlist
  const theirs = { id: 'srv:attic:pl', name: 'Attic' } as Playlist

  function twoServers(selected: string[]): void {
    useLinkedServersStore().servers = [
      { key: 'attic', name: 'Attic', server_type: 'jellyfin', state: 'ok' } as LinkedServer,
    ]
    const folders = useLibraryFoldersStore()
    folders.setFolders([
      { id: '1', name: 'Official' },
      { id: '2', name: 'Live' },
    ])
    folders.adopt(selected)
    useLibraryStore().playlists = [mine, theirs]
  }

  it('are those of the servers whose libraries are picked', () => {
    twoServers(['srv:attic:*'])
    expect(useLibraryStore().visiblePlaylists).toEqual([theirs])
    twoServers(['1'])
    expect(useLibraryStore().visiblePlaylists).toEqual([mine])
  })

  it('are all of them with every library picked', () => {
    twoServers([])
    expect(useLibraryStore().visiblePlaylists).toEqual([mine, theirs])
    twoServers(['1', '2', 'srv:attic:*'])
    expect(useLibraryStore().visiblePlaylists).toEqual([mine, theirs])
  })
})
