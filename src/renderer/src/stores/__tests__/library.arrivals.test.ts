// How lists come into the library store without having everything that
// counts over the catalogue count again for nothing: linked lists gathered
// and put in together, a refresh that brings what the cache had left out,
// and nothing put for a server that has nothing.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { toRaw } from 'vue'
import { settled } from './fixtures'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import { useLinkedServersStore } from '../linkedServers'
import { arrive } from '../library/arrivals'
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

const album = (id: string, name = id) => ({ id, name, artist: 'A', artistId: 'ar' }) as Album

let count = 0
let KEY = ''
const own = (id: string) => `srv:${KEY}:${id}`

/** A cached list, old enough to be asked for again. */
function cachedStale(field: 'albums', server: string, items: unknown[]): void {
  cache.set(fieldKey(field, server), { items, fetchedAt: 0, schema: 99 })
}

/** The main server with one library, "Music" (1) holding m1, and a linked
 * server answering `linked` for its albums. */
function setUp(linked: Album[]): void {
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
  const answers: Record<string, Record<string, unknown>> = {
    '': { getAlbumList2: vi.fn().mockResolvedValue([album('m1')]) },
    [KEY]: { getAlbumList2: vi.fn().mockResolvedValue(linked) },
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
}

/** How often a server's albums were put in with something in them. */
function putsOf(put: { mock: { calls: unknown[][] } }, server: string): number {
  return put.mock.calls.filter(
    ([field, key, items]) => field === 'albums' && key === server && (items as []).length,
  ).length
}

beforeEach(() => {
  KEY = `arrivals${count++}`
  setActivePinia(createPinia())
  localStorage.clear()
  cache.clear()
  vi.restoreAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(console, 'warn').mockImplementation(() => {})
})

describe('lists arriving one after another', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('are put in together once none has come for a moment', async () => {
    const put = vi.fn()
    const first = arrive(() => put('a'))
    await vi.advanceTimersByTimeAsync(50)
    void arrive(() => put('b'))
    await vi.advanceTimersByTimeAsync(99)
    expect(put).not.toHaveBeenCalled()

    await vi.advanceTimersByTimeAsync(1)
    expect(put.mock.calls).toEqual([['a'], ['b']])
    await expect(first).resolves.toBeUndefined()
  })

  it('do not wait on a steady trickle for ever', async () => {
    const put = vi.fn()
    for (let i = 0; i < 6; i++) {
      void arrive(() => put(i))
      await vi.advanceTimersByTimeAsync(80)
    }
    // 400 ms after the first, the five in by then went in together.
    expect(put).toHaveBeenCalledTimes(5)
  })

  it('go in even when one of them fails', async () => {
    const put = vi.fn()
    const done = arrive(() => {
      throw new Error('broken')
    })
    void arrive(() => put('b'))
    await vi.advanceTimersByTimeAsync(100)
    await done
    expect(put).toHaveBeenCalledWith('b')
  })
})

describe('putting in', () => {
  it('leaves the list as it is when a server with nothing in it brings nothing', () => {
    const library = useLibraryStore()
    library.albums = [album('m1')]
    const before = toRaw(library.albums)

    library.put('albums', 'srv:elsewhere', [])

    expect(toRaw(library.albums)).toBe(before)
  })

  it('still takes away what a server had', () => {
    setUp([])
    const library = useLibraryStore()
    library.albums = [album('m1'), album(own('l1'))]

    library.put('albums', KEY, [])

    expect(library.albums.map(({ id }) => id)).toEqual(['m1'])
  })
})

describe('a refresh', () => {
  it.each([
    ['a linked server', () => KEY],
    ['the main server', () => ''],
  ])('of %s that brings what the cache had puts nothing in again', async (_, server) => {
    const items = [album(server() ? own('l1') : 'm1')]
    setUp(server() ? items : [])
    cachedStale('albums', server(), structuredClone(items))
    const library = useLibraryStore()
    const put = vi.spyOn(library, 'put')

    await library.fetchAlbums()
    await settled()

    expect(putsOf(put, server())).toBe(1)
  })

  it('that brings something new puts it in', async () => {
    setUp([album(own('l1'), 'Renamed')])
    cachedStale('albums', KEY, [album(own('l1'))])
    const library = useLibraryStore()
    const put = vi.spyOn(library, 'put')

    await library.fetchAlbums()
    await settled()

    expect(putsOf(put, KEY)).toBe(2)
    expect(library.albums.find(({ id }) => id === own('l1'))?.name).toBe('Renamed')
  })
})

describe('holding the whole catalogue', () => {
  it('puts a list that is on its way from the cache in once', async () => {
    useAuthStore().authenticated = true
    setUp([album(own('l1'))])
    const library = useLibraryStore()
    useLibraryFoldersStore().setFolders([
      { id: '1', name: 'Music' },
      { id: '2', name: 'Import' },
    ])
    library.folderMembership = [
      { id: '1', albumIds: ['m1'], artistIds: [] },
      { id: '2', albumIds: [], artistIds: [] },
    ]
    await library.fetchAlbums()
    await settled()
    useLibraryFoldersStore().adopt(['1'])
    await library.applyResidency()
    await settled()
    // Switched off, its catalogue left memory and is in the cache.
    expect(library.albums.map(({ id }) => id)).toEqual(['m1'])
    const put = vi.spyOn(library, 'put')

    const { ready, release } = library.holdCatalogue()
    await ready

    expect(library.albums.map(({ id }) => id)).toEqual(['m1', own('l1')])
    await settled()
    expect(putsOf(put, KEY)).toBe(1)
    release()
  })
})
