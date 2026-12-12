// Further media servers linked to the account: what they add to the library,
// and what must not happen when one is away (docs/plans/multi-server.md).
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { usePlaybackStore } from '../playback'
import { queueHasSongsFromElsewhere } from '@/services/playback/serverQueueSync'
import {
  getLinkedServers,
  postLinkedServer,
  type LinkedServer,
  type LinkedServersAnswer,
} from '@/services/connect/linkedServers'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album, Artist, Playlist } from '@/types/library'
import { makeSong } from './fixtures'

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

vi.mock('@/services/connect/linkedServers', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/linkedServers')>()),
  getLinkedServers: vi.fn(),
  postLinkedServer: vi.fn(),
}))

const album = (id: string) => ({ id, name: id, artist: 'A', artistId: 'ar' }) as Album
const ids = (items: { id: string }[]) => items.map(({ id }) => id)

// One key per test: the library store remembers across stores what it has
// loaded from a linked server.
let count = 0
let KEY = ''
const own = (id: string) => `srv:${KEY}:${id}`

function server(overrides: Partial<LinkedServer> = {}): LinkedServer {
  return {
    key: KEY,
    name: 'Attic',
    server_type: 'jellyfin',
    url: 'https://attic.example',
    username: 'sam',
    is_admin: true,
    software: null,
    has_access: false,
    state: 'ok',
    ...overrides,
  }
}

function adopt(...servers: LinkedServer[]): void {
  useLinkedServersStore().adopt({ allowed: true, account_confirmed: true, servers, offered: [] })
}

/** What each server answers, by its key. */
function answers(byServer: Record<string, Record<string, unknown>>): void {
  vi.spyOn(useLibraryStore(), 'client').mockImplementation(
    (key = '') =>
      ({
        getMusicFolders: vi.fn().mockResolvedValue([]),
        listMusicFolders: vi.fn().mockResolvedValue([]),
        getAlbumList2: vi.fn().mockResolvedValue([]),
        ...byServer[key],
      }) as unknown as SubsonicClient,
  )
}

beforeEach(() => {
  KEY = `test${count++}`
  setActivePinia(createPinia())
  localStorage.clear()
  cache.clear()
  vi.restoreAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(console, 'warn').mockImplementation(() => {})
})

describe('the catalogue of a linked server', () => {
  it('joins the main one, and leaves with the server', async () => {
    adopt(server())
    answers({
      '': { getAlbumList2: vi.fn().mockResolvedValue([album('1')]) },
      [KEY]: { getAlbumList2: vi.fn().mockResolvedValue([album(own('1'))]) },
    })
    const library = useLibraryStore()

    await library.fetchAlbums()
    await flushPromises()
    expect(ids(library.albums)).toEqual(['1', own('1')])

    adopt()
    await flushPromises()
    expect(ids(library.albums)).toEqual(['1'])
    expect([...cache.keys()].filter((key) => key.includes(KEY))).toEqual([])
  })

  it.each([
    ['lists nothing', () => Promise.resolve([])],
    ['fails', () => Promise.reject(new Error('gone'))],
  ])('stays as it was when the server %s on a reload', async (_, reply) => {
    vi.useFakeTimers()
    try {
      adopt(server())
      const getAlbumList2 = vi.fn().mockResolvedValue([album(own('1'))])
      answers({ [KEY]: { getAlbumList2 } })
      const library = useLibraryStore()
      await library.fetchAlbums()
      await vi.runAllTimersAsync()
      expect(ids(library.albums)).toEqual([own('1')])
      const asked = getAlbumList2.mock.calls.length

      getAlbumList2.mockImplementation(reply)
      const reload = library.reloadServer(KEY)
      await vi.runAllTimersAsync()
      await reload

      expect(getAlbumList2.mock.calls.length).toBeGreaterThan(asked)
      expect(ids(library.albums)).toEqual([own('1')])
      const stored = [...cache].find(([key]) => key.includes(KEY) && key.includes('albums'))
      expect(stored?.[1].items).toHaveLength(1)
    } finally {
      vi.useRealTimers()
    }
  })

  it('does not keep Home waiting for a server that hangs', async () => {
    vi.useFakeTimers()
    try {
      adopt(server())
      answers({
        '': { getAlbumList2: vi.fn().mockResolvedValue([album('1')]) },
        [KEY]: { getAlbumList2: vi.fn(() => new Promise(() => {})) },
      })
      const list = useLibraryStore().mergedAlbumList('newest', 10)
      await vi.advanceTimersByTimeAsync(10_000)
      expect(ids(await list)).toEqual(['1'])
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('the library selection', () => {
  it('lists a server with one library as that server', () => {
    adopt(server())
    const folders = useLibraryFoldersStore()
    folders.setFolders([{ id: '1', name: 'Music' }])
    expect(folders.choosable).toBe(true)
    expect(folders.folders.map(({ id }) => id)).toEqual(['1', own('*')])
    expect(folders.folders[1]!.name).toBe('Attic')
  })

  it('stays on a linked server that is off, instead of showing everything', () => {
    adopt(server({ state: 'unreachable' }))
    const folders = useLibraryFoldersStore()
    folders.setFolders([{ id: '1', name: 'Music' }])
    folders.adopt([own('*')])
    const library = useLibraryStore()
    library.albums = [album('1'), album(own('1'))]

    expect(folders.sources).toEqual([{ server: KEY, folders: [] }])
    expect(ids(library.visibleAlbums)).toEqual([own('1')])
  })

  it('still means the server once it has split its library in two', () => {
    adopt(server())
    const folders = useLibraryFoldersStore()
    folders.setFolders([{ id: '1', name: 'Music' }])
    folders.adopt([own('*')])
    folders.setLinkedFolders(KEY, [
      { id: own('a'), name: 'A' },
      { id: own('b'), name: 'B' },
    ])
    expect(folders.active).toEqual([own('a'), own('b')])
    expect(folders.sources).toEqual([{ server: KEY, folders: [] }])
  })
})

describe('what an item can do', () => {
  it("follows its own server, and is not the installation's", () => {
    const auth = useAuthStore()
    auth.serverType = 'subsonic'
    auth.isAdmin = false
    adopt(server())
    const servers = useLinkedServersStore()
    expect(servers.capabilitiesOf('1').personalRating).toBe(true)
    expect(servers.capabilitiesOf(own('1')).personalRating).toBe(false)
    expect(servers.capabilitiesOf(own('1')).libraryScan).toBe(true)
    expect(auth.capabilities.libraryScan).toBe(false)
  })

  it("counts a linked server by what it says it is, Beacon's library keeping no favorites yet", () => {
    const auth = useAuthStore()
    auth.serverType = 'subsonic'
    auth.health = { session_server_software: 'beacon' } as typeof auth.health
    const servers = useLinkedServersStore()
    adopt(server({ server_type: 'subsonic', software: 'beacon' }))
    expect(servers.anyServerHas('favorites')).toBe(false)
    adopt(server({ server_type: 'subsonic', software: 'navidrome' }))
    expect(servers.anyServerHas('favorites')).toBe(true)
  })
})

it('ignores a list that arrives after another account has signed in', async () => {
  useAuthStore().$patch({
    authenticated: true,
    serverUrl: 'https://music.example',
    username: 'alice',
  })
  let answer: (list: LinkedServersAnswer) => void = () => {}
  vi.mocked(getLinkedServers).mockReturnValue(new Promise((resolve) => (answer = resolve)))
  const loading = useLinkedServersStore().load()
  useAuthStore().username = 'bob'
  answer({ allowed: true, account_confirmed: true, servers: [server()], offered: [] })
  await loading
  expect(useLinkedServersStore().servers).toEqual([])
})

describe('playlists and the queue', () => {
  it('offers only the playlists of the songs’ server', () => {
    adopt(server())
    const library = useLibraryStore()
    const playlist = (id: string, owner: string) => ({ id, name: id, owner }) as Playlist
    useAuthStore().username = 'me'
    library.playlists = [playlist('p', 'me'), playlist(own('p'), 'sam')]

    const open = (key: string | null) =>
      library
        .playlistChoices(key)
        .filter(({ note }) => !note)
        .map((choice) => choice.playlist.id)
    expect(open('')).toEqual(['p'])
    expect(open(KEY)).toEqual([own('p')])
    expect(open(null)).toEqual([])
  })

  it('knows a queue the main server cannot hold', () => {
    const playback = usePlaybackStore()
    playback.queue = [makeSong('1')]
    expect(queueHasSongsFromElsewhere()).toBe(false)
    playback.queue = [makeSong('1'), makeSong(own('1'))]
    expect(queueHasSongsFromElsewhere()).toBe(true)
    playback.queue = [makeSong('1'), makeSong('ext:abc')]
    expect(queueHasSongsFromElsewhere()).toBe(true)
  })
})

describe('an artist on both servers', () => {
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
  const detail = (id: string) =>
    artist(id, 'Low', { albums: [album(id.replace(/ar$/, 'al'))] }) as Artist

  function setUp(overrides: Record<string, unknown> = {}, linked = server()) {
    adopt(linked)
    const client = {
      getArtist: vi.fn(async (id: string) => detail(id)),
      getStarred2: vi.fn().mockResolvedValue({ artists: [], albums: [], songs: [] }),
      star: vi.fn().mockResolvedValue(undefined),
      unstar: vi.fn().mockResolvedValue(undefined),
      setRating: vi.fn().mockResolvedValue(undefined),
      ...overrides,
    }
    answers({ '': client, [KEY]: client })
    const library = useLibraryStore()
    vi.spyOn(library, 'fetchArtists').mockResolvedValue()
    library.artists = [artist('ar', 'Low'), artist('z', 'Zoo'), artist(own('ar'), 'Low')]
    library.artists.push(artist(own('c'), 'Can'))
    return { library, client }
  }

  it('is listed once, among the others by name', () => {
    const { library } = setUp()
    expect(ids(library.visibleArtists)).toEqual([own('c'), 'ar', 'z'])
  })

  it('has the albums of both, whichever of the two was opened', async () => {
    const { library } = setUp()
    const page = await library.fetchArtist(own('ar'))
    expect(page.id).toBe(own('ar'))
    expect(ids(page.albums)).toEqual([own('al'), 'al'])
  })

  it('shows what is known of a server that does not answer', async () => {
    const getArtist = vi.fn(async (id: string) => {
      if (id !== 'ar') throw new Error('gone')
      return detail(id)
    })
    const { library } = setUp({ getArtist })
    library.albums = [{ ...album(own('al')), artistId: own('ar') }]
    expect(ids((await library.fetchArtist('ar')).albums)).toEqual(['al', own('al')])
  })

  it('stays out of it where the server is switched off', async () => {
    const { library, client } = setUp()
    useLibraryFoldersStore().leaveOut(KEY)
    expect(ids((await library.fetchArtist('ar')).albums)).toEqual(['al'])
    expect(client.getArtist).not.toHaveBeenCalledWith(own('ar'))
  })

  it('has the songs of both, but not those of a namesake', async () => {
    const { library } = setUp()
    library.allSongs = [
      makeSong('1', { artist: 'Low' }),
      makeSong(own('1'), { artist: 'Low' }),
      makeSong(own('2'), { artist: 'Can' }),
    ]
    vi.spyOn(library, 'fetchAllSongs').mockResolvedValue()
    const low = artist('ar', 'Low')
    expect(ids(await library.fetchAllSongsForArtist(low))).toEqual(['1', own('1')])

    library.artists = [
      artist('ar', 'Low', { musicBrainzId: 'a' }),
      artist(own('ar'), 'Low', { musicBrainzId: 'b' }),
    ]
    expect(ids(await library.fetchAllSongsForArtist(low))).toEqual(['1'])
  })

  it('is counted over both servers, a namesake apart', () => {
    const { library } = setUp()
    library.allSongsLoaded = true
    library.allSongs = [
      makeSong('1', { artist: 'Low', playCount: 2 }),
      makeSong(own('1'), { artist: 'Low', playCount: 5 }),
    ]
    const plays = () => library.visibleArtists.map((entry) => library.artistStatsOf(entry))
    expect(plays()[1]).toMatchObject({ songCount: 2, playCount: 7 })

    library.artists = [
      artist('ar', 'Low', { musicBrainzId: 'a' }),
      artist(own('ar'), 'Low', { musicBrainzId: 'b' }),
    ]
    expect(plays().map((stats) => stats?.playCount)).toEqual([2, 5])
  })

  it('is a favourite on both', async () => {
    const { library, client } = setUp()
    await library.toggleFavorite('artist', library.visibleArtists[1]!)
    expect(client.star.mock.calls).toEqual([[{ artistId: 'ar' }], [{ artistId: own('ar') }]])
    expect(library.artists.filter(({ starred }) => starred).map(({ id }) => id)).toEqual([
      'ar',
      own('ar'),
    ])
    await library.toggleFavorite('artist', library.visibleArtists[1]!)
    expect(client.unstar).toHaveBeenCalledTimes(2)
    expect(library.visibleArtists[1]!.starred).toBe(false)
  })

  it('is only marked where it worked, and fails when it did nowhere', async () => {
    const star = vi.fn(async ({ artistId }: { artistId: string }) => {
      if (artistId !== 'ar') throw new Error('gone')
    })
    const { library } = setUp({ star })
    await library.toggleFavorite('artist', library.visibleArtists[1]!)
    expect(library.artists.map(({ starred }) => starred)).toEqual([true, false, false, false])

    star.mockRejectedValue(new Error('gone'))
    library.artists[0]!.starred = false
    await expect(library.toggleFavorite('artist', library.visibleArtists[1]!)).rejects.toThrow(
      'gone',
    )
  })

  it('is rated only where there are stars', async () => {
    const { library, client } = setUp()
    await library.rate(library.visibleArtists[1]!, 4)
    expect(client.setRating.mock.calls).toEqual([['ar', 4]])

    const navidromes = setUp({}, server({ server_type: 'subsonic' }))
    await navidromes.library.rate(navidromes.library.visibleArtists[1]!, 4)
    expect(navidromes.client.setRating.mock.calls).toEqual([
      ['ar', 4],
      [own('ar'), 4],
    ])
  })

  it('is one favourite too', () => {
    const { library } = setUp()
    library.starred.artists = [artist('ar', 'Low'), artist(own('ar'), 'Low')]
    expect(ids(library.starredArtists)).toEqual(['ar'])
  })
})

describe('adding a server', () => {
  const answer = (servers: LinkedServer[]) => ({
    allowed: true,
    account_confirmed: true,
    servers,
    offered: [],
    key: KEY,
  })
  const request = { server_type: 'jellyfin' as const, url: 'https://attic.example' }

  it('tells a new one, or one offered by the paired server, from a new login', async () => {
    answers({})
    vi.mocked(postLinkedServer).mockImplementation(async () => answer([server()]))
    const store = useLinkedServersStore()
    expect(await store.link({ ...request, replaces: KEY })).toBe(KEY)
    expect(await store.link({ ...request, replaces: KEY })).toBeNull()
  })

  it('can leave it out of what is shown, and only it', () => {
    adopt(server())
    const folders = useLibraryFoldersStore()
    folders.setFolders([
      { id: '1', name: 'Music' },
      { id: '2', name: 'Kids' },
    ])
    folders.leaveOut(KEY)
    expect(folders.active).toEqual(['1', '2'])
    folders.select(['2', own('*')])
    folders.leaveOut(KEY)
    expect(folders.active).toEqual(['2'])
  })

  it('counts the albums that are there already, once both lists are in', async () => {
    adopt(server())
    answers({
      '': { getAlbumList2: vi.fn().mockResolvedValue([{ ...album('1'), name: 'One' }]) },
      [KEY]: {
        getAlbumList2: vi
          .fn()
          .mockResolvedValue([{ ...album(own('7')), name: 'One' }, album(own('8'))]),
      },
    })
    expect(await useLibraryStore().overlapWith(KEY)).toEqual({ known: 1, total: 2 })
  })
})
