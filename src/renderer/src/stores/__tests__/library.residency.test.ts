// What the library store keeps in memory: only the libraries that are shown
// (stores/library/residency.ts). The cache stays whole, so a library switched
// back on is read from it instead of asked of the server again.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { fieldKey } from '@/services/library/libraryCache'
import type { LinkedServer } from '@/services/connect/linkedServers'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { Album } from '@/types/library'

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
const ids = (items: readonly { id: string }[]) => items.map(({ id }) => id).sort()

// One key per test: the library store remembers across stores what it has
// loaded from a linked server.
let count = 0
let KEY = ''
const own = (id: string) => `srv:${KEY}:${id}`

/** The main server with two libraries, "Music" (1) holding album m1 and
 * "Import" (2) holding m2, and a linked server with one library holding
 * l1. Every library shown. */
function setUp(): {
  linkedAlbums: ReturnType<typeof vi.fn>
  linkedFolders: ReturnType<typeof vi.fn>
} {
  const server: LinkedServer = {
    key: KEY,
    name: 'Attic',
    server_type: 'jellyfin',
    url: 'https://attic.example',
    username: 'sam',
    is_admin: true,
    software: null,
    has_access: false,
    moved_in: 0,
    state: 'ok',
  }
  useLinkedServersStore().adopt({
    allowed: true,
    account_confirmed: true,
    servers: [server],
    offered: [],
  })
  const linkedAlbums = vi.fn().mockResolvedValue([album(own('l1'))])
  const linkedFolders = vi.fn().mockResolvedValue([{ id: own('1'), name: 'Attic' }])
  const answers: Record<string, Record<string, unknown>> = {
    '': { getAlbumList2: vi.fn().mockResolvedValue([album('m1'), album('m2')]) },
    [KEY]: { getAlbumList2: linkedAlbums, listMusicFolders: linkedFolders },
  }
  vi.spyOn(useLibraryStore(), 'client').mockImplementation(
    (key = '') =>
      ({
        getMusicFolders: vi.fn().mockResolvedValue([]),
        listMusicFolders: vi.fn().mockResolvedValue([]),
        getAlbumList2: vi.fn().mockResolvedValue([]),
        ...answers[key],
      }) as unknown as SubsonicClient,
  )
  useLibraryFoldersStore().setFolders([
    { id: '1', name: 'Music' },
    { id: '2', name: 'Import' },
  ])
  useLibraryStore().folderMembership = [
    { id: '1', albumIds: ['m1'], artistIds: [] },
    { id: '2', albumIds: ['m2'], artistIds: [] },
  ]
  return { linkedAlbums, linkedFolders }
}

async function show(ids: string[]): Promise<void> {
  useLibraryFoldersStore().adopt(ids)
  await useLibraryStore().applyResidency()
  await flushPromises()
}

const cached = (field: 'albums', server = '') => cache.get(fieldKey(field, server))?.items ?? []

beforeEach(() => {
  KEY = `residency${count++}`
  setActivePinia(createPinia())
  localStorage.clear()
  cache.clear()
  vi.restoreAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(console, 'warn').mockImplementation(() => {})
})

describe('the catalogue in memory', () => {
  it('holds only the libraries shown, and the cache all of them', async () => {
    setUp()
    const library = useLibraryStore()
    await library.fetchAlbums()
    await flushPromises()
    expect(ids(library.albums)).toEqual(['m1', 'm2', own('l1')].sort())

    await show(['1'])

    expect(ids(library.albums)).toEqual(['m1'])
    expect(ids(cached('albums') as Album[])).toEqual(['m1', 'm2'])
    expect(ids(cached('albums', KEY) as Album[])).toEqual([own('l1')])
  })

  it('brings a library back from the cache, without asking the server', async () => {
    const { linkedAlbums } = setUp()
    const library = useLibraryStore()
    await library.fetchAlbums()
    await flushPromises()
    await show(['1'])
    const asked = linkedAlbums.mock.calls.length

    await show([])

    expect(ids(library.albums)).toEqual(['m1', 'm2', own('l1')].sort())
    expect(linkedAlbums.mock.calls.length).toBe(asked)
  })

  it('does not ask a server none of whose libraries is shown', async () => {
    const { linkedAlbums } = setUp()
    useLibraryFoldersStore().adopt(['1'])
    const library = useLibraryStore()

    await library.fetchAlbums()
    await flushPromises()

    expect(linkedAlbums).not.toHaveBeenCalled()
    expect(ids(library.albums)).toEqual(['m1'])
  })

  it('keeps a partly shown server whole until its library map is in', async () => {
    setUp()
    useLibraryStore().folderMembership = []
    useLibraryFoldersStore().adopt(['1'])
    const library = useLibraryStore()

    await library.fetchAlbums()
    await flushPromises()

    expect(ids(library.albums)).toEqual(['m1', 'm2'])
  })

  it('holds every library for as long as something counts across them', async () => {
    setUp()
    const library = useLibraryStore()
    await library.fetchAlbums()
    await flushPromises()
    await show(['1'])

    const { ready, release } = library.holdCatalogue()
    await ready
    expect(ids(library.albums)).toEqual(['m1', 'm2', own('l1')].sort())

    release()
    await flushPromises()
    expect(ids(library.albums)).toEqual(['m1'])
  })

  it('counts the overlap of a server that is switched off', async () => {
    setUp()
    useLibraryFoldersStore().adopt(['1'])
    const library = useLibraryStore()
    vi.spyOn(library, 'client').mockImplementation(
      (key = '') =>
        ({
          getMusicFolders: vi.fn().mockResolvedValue([]),
          listMusicFolders: vi.fn().mockResolvedValue([]),
          getAlbumList2: vi
            .fn()
            .mockResolvedValue(
              key ? [{ ...album(own('7')), name: 'One' }] : [{ ...album('m1'), name: 'One' }],
            ),
        }) as unknown as SubsonicClient,
    )

    expect(await library.overlapWith(KEY)).toEqual({ known: 1, total: 1 })
    await flushPromises()
    expect(ids(library.albums)).toEqual(['m1'])
  })

  it('renews the cache of a server switched off on a reload, without holding it', async () => {
    const { linkedAlbums } = setUp()
    const library = useLibraryStore()
    await library.fetchAlbums()
    await flushPromises()
    await show(['1'])
    linkedAlbums.mockResolvedValue([album(own('l1')), album(own('l2'))])

    await library.reloadServer(KEY)
    await flushPromises()

    expect(ids(cached('albums', KEY) as Album[])).toEqual([own('l1'), own('l2')])
    expect(ids(library.albums)).toEqual(['m1'])
  })
})

describe('writing a change back to the cache', () => {
  it('leaves the cache of a server only partly in memory, or not at all, whole', async () => {
    setUp()
    const library = useLibraryStore()
    await library.fetchAlbums()
    await flushPromises()
    await show(['1'])

    // An album on both servers names both when it is starred.
    await library.savePart('albums', '')
    await library.savePart('albums', KEY)

    expect(ids(cached('albums') as Album[])).toEqual(['m1', 'm2'])
    expect(ids(cached('albums', KEY) as Album[])).toEqual([own('l1')])
  })

  it('writes a server that is all in memory', async () => {
    setUp()
    const library = useLibraryStore()
    await library.fetchAlbums()
    await flushPromises()
    library.albums = library.albums.filter((entry) => entry.id !== 'm2')

    await library.savePart('albums', '')

    expect(ids(cached('albums') as Album[])).toEqual(['m1'])
  })
})

describe("a linked server's list of libraries", () => {
  // Signed in, or what is shown changing asks no server at all.
  beforeEach(() => {
    useAuthStore().authenticated = true
  })

  it('is asked once, however often what is shown changes', async () => {
    const { linkedFolders } = setUp()
    const library = useLibraryStore()
    await Promise.all([library.fetchMusicFolders(), library.fetchMusicFolders()])
    await show(['1'])
    await show([])
    await show(['2'])

    expect(linkedFolders).toHaveBeenCalledTimes(1)
    expect(useLibraryFoldersStore().linked[KEY]).toEqual([{ id: own('1'), name: 'Attic' }])
  })

  it('is asked again after it failed', async () => {
    const { linkedFolders } = setUp()
    linkedFolders.mockRejectedValueOnce(new Error('offline'))
    const library = useLibraryStore()
    await library.fetchMusicFolders()
    await flushPromises()
    await show([])

    expect(linkedFolders).toHaveBeenCalledTimes(2)
  })

  it('is asked again when the server is reloaded', async () => {
    const { linkedFolders } = setUp()
    const library = useLibraryStore()
    await library.fetchMusicFolders()
    await flushPromises()
    await library.reloadServer(KEY)

    expect(linkedFolders).toHaveBeenCalledTimes(2)
  })
})
