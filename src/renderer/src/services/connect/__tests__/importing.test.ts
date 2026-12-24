import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '@/i18n'
import { ConnectApiError } from '../http'
import {
  describeImportError,
  describeImportRefusal,
  getImportAlbum,
  getImportFolder,
  importErrorKey,
  importGroup,
  ImportRefused,
  joinImports,
  songsToTake,
  takeIn,
  type ImportAlbum,
  type ImportTake,
} from '../importing'

const t = i18n.global.t as (key: string, named?: Record<string, unknown>) => string
const fetchMock = vi.fn()

function answer(body: unknown, status = 200): void {
  fetchMock.mockResolvedValue(new Response(JSON.stringify(body), { status }))
}

beforeEach(() => {
  setActivePinia(createPinia())
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => vi.unstubAllGlobals())

describe('the import folder', () => {
  it('is off for a library that does not know importing', async () => {
    answer({ detail: 'Not Found' }, 404)
    expect(await getImportFolder()).toMatchObject({ state: 'off', albums: [], taken: [] })
  })

  it('is not taken for off when it only could not be asked', async () => {
    answer({}, 503)
    await expect(getImportFolder()).rejects.toThrow()
  })
})

describe('an album', () => {
  it('gives a file that could not be read no fields rather than null', async () => {
    answer({ album: {}, files: [{ id: 'a', fields: null }], beside: [] })
    expect((await getImportAlbum('x')).files).toEqual([{ id: 'a', fields: {} }])
  })

  it('that failed is no refusal of the whole answer', async () => {
    answer({ state: 'ok', albums: [{ id: 'a', error: 'no_space' }], taken: [] })
    expect((await getImportFolder()).albums).toHaveLength(1)
  })
})

describe('taking in', () => {
  it('is split, as the library takes only so many at once', async () => {
    fetchMock.mockImplementation(async (_url: string, { body }: { body: string }) => {
      const { albums } = JSON.parse(body)
      const refused = [{ id: albums[0].id, error: 'busy', detail: '' }]
      return new Response(JSON.stringify({ queued: albums.length - 1, refused }))
    })
    const albums = Array.from({ length: 1200 }, (_, i) => ({ id: `${i}` }) as ImportTake)
    const refused = await takeIn(albums)
    const sent = fetchMock.mock.calls.flatMap(([, { body }]) => JSON.parse(body).albums)
    expect(sent).toEqual(albums)
    expect(fetchMock.mock.calls.length).toBeGreaterThan(1)
    expect(refused).toHaveLength(fetchMock.mock.calls.length)
  })
})

describe('songsToTake', () => {
  const album = { songs: 10, unreadable: 1, there: { 2: 4, 3: 10 } } as unknown as ImportAlbum

  it('leaves out what the library has and what cannot be read', () => {
    expect(songsToTake(album, 1)).toBe(9)
    expect(songsToTake(album, 2)).toBe(5)
    expect(songsToTake(album, 3)).toBe(0)
  })
})

describe('importGroup', () => {
  const part = {
    songs: 10,
    unreadable: 0,
    untagged: 0,
    there: {},
    better: {},
    state: 'ready',
    match: { clear: true },
    akin: [{ id: 'b', name: 'B', folder: 'B' }],
  } as unknown as ImportAlbum

  it('has a look at one that may be only a part', () => {
    expect(importGroup(part, 1)).toBe('together')
    expect(importGroup({ ...part, folders: ['A', 'B'] }, 1)).toBe('new')
    expect(importGroup({ ...part, akin: undefined }, 1)).toBe('new')
  })

  it('has no look at one with nothing to add', () => {
    expect(importGroup({ ...part, there: { 1: 10 } }, 1)).toBe('there')
  })
})

it('joins albums and answers the new one', async () => {
  answer({ id: 'new' })
  expect(await joinImports(['a', 'b'])).toBe('new')
  expect(JSON.parse(fetchMock.mock.calls[0]![1].body)).toEqual({ albums: ['a', 'b'] })
})

describe('refusals', () => {
  it('speak of the import folder where the tag editor speaks of the library', () => {
    expect(describeImportRefusal('not_found', '', t)).toBe(t('importing.refused.not_found'))
    expect(describeImportRefusal('denied', '', t)).toBe(t('tagging.refused.denied'))
  })

  it('are the same from one album and from the whole request', () => {
    const one = new ImportRefused('no_space')
    const all = new ConnectApiError('no_space', { detail: 'no_space' }, 409)
    expect(importErrorKey(one)).toBe('no_space')
    expect(importErrorKey(all)).toBe('no_space')
    expect(describeImportError(one, t)).toBe(t('importing.refused.no_space'))
    expect(describeImportError(all, t)).toBe(t('importing.refused.no_space'))
  })

  it('keep the reason of what has no words of its own', () => {
    expect(describeImportError(new ImportRefused('odd', 'disk on fire'), t)).toContain(
      'disk on fire',
    )
  })
})
