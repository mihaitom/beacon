import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { SubsonicClient } from '../client'

/** Several libraries on one server (#108). Navidrome reads musicFolderId as
 * a list and fails the whole request over an id the user cannot see, so the
 * parameter is sent only when asked for, once per library. */
describe('SubsonicClient and music folders', () => {
  let body: Record<string, unknown>
  let ok: boolean
  const fetchMock = vi.fn()

  beforeEach(() => {
    body = {}
    ok = true
    fetchMock.mockReset()
    fetchMock.mockImplementation(async () => ({
      ok: true,
      json: async () => ({
        'subsonic-response': ok
          ? { status: 'ok', ...body }
          : { status: 'failed', error: { code: 0, message: 'unknown' } },
      }),
    }))
    vi.stubGlobal('fetch', fetchMock)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  const client = new SubsonicClient('http://connect:8080', 'u=bob&t=abc&s=xyz', 'connect-token')

  function sentFolders(): string[] {
    const url = new URL(fetchMock.mock.calls.at(-1)?.[0] as string)
    return url.searchParams.getAll('musicFolderId')
  }

  it('reads the libraries, with numeric ids as strings', async () => {
    body = { musicFolders: { musicFolder: [{ id: 1, name: 'Official' }, { id: 'b' }] } }
    await expect(client.getMusicFolders()).resolves.toEqual([
      { id: '1', name: 'Official' },
      { id: 'b', name: 'b' },
    ])
  })

  it('counts a server that does not answer as having one library', async () => {
    ok = false
    await expect(client.getMusicFolders()).resolves.toEqual([])
  })

  it("scans one library as Navidrome's target, the whole library", async () => {
    body = { scanStatus: { scanning: true } }
    await client.startScan(false, '3')
    const url = new URL(fetchMock.mock.calls.at(-1)?.[0] as string)
    expect(url.searchParams.getAll('target')).toEqual(['3:'])

    await client.startScan()
    expect(new URL(fetchMock.mock.calls.at(-1)?.[0] as string).searchParams.has('target')).toBe(
      false,
    )
  })

  it('sends one musicFolderId per selected library', async () => {
    body = { albumList2: {} }
    await client.getAlbumList2('random', 10, 0, ['1', '3'])
    expect(sentFolders()).toEqual(['1', '3'])

    body = { searchResult3: {} }
    await client.search3('x', 1, 1, 1, 0, ['2'])
    expect(sentFolders()).toEqual(['2'])
  })

  it('sends none for all libraries', async () => {
    body = { starred2: {} }
    await client.getStarred2()
    expect(sentFolders()).toEqual([])

    body = { artists: {} }
    await client.getArtists([])
    expect(sentFolders()).toEqual([])
  })
})
