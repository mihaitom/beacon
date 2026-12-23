// The tag calls: a change's own `error` field is no refusal, a running
// change is followed to its end, and refusals are put into words.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import {
  CHANGE_POLL_MS,
  describeTagError,
  fetchReleaseCover,
  followTagChange,
  getTagChange,
  listenToSongs,
  listTagChanges,
  matchReleases,
  readTags,
  undoTagChange,
} from '../tagging'
import { ConnectApiError } from '../http'

const RELEASE = { id: 'r', releaseGroup: 'g', artist: 'Band', title: 'Album' }

const fetchMock = vi.fn()

function answer(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status })
}

function change(state: string, more: object = {}) {
  return { id: 'c', name: 'Album', kind: 'save', state, done: 1, total: 2, error: '', ...more }
}

const t = (key: string, named: Record<string, unknown>) => `${key} ${JSON.stringify(named)}`

beforeEach(() => {
  setActivePinia(createPinia())
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('listening', () => {
  const songs = Array.from({ length: 100 }, (_, i) => `s${i}`)

  it('asks for a long album in parts, and has all of it in the end', async () => {
    fetchMock.mockImplementation(async (_: string, init: RequestInit) => {
      const { songs } = JSON.parse(init.body as string) as { songs: string[] }
      return answer({ recordings: Object.fromEntries(songs.map((id) => [id, [id]])) })
    })
    expect(Object.keys(await listenToSongs(songs))).toEqual(songs)
    expect(fetchMock.mock.calls.length).toBeGreaterThan(1)
  })

  it('does not go on once nobody waits for it', async () => {
    fetchMock.mockImplementation(async () => answer({ recordings: {} }))
    await listenToSongs(songs, () => !fetchMock.mock.calls.length)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})

describe('reading', () => {
  it('gives a file whose tags could not be read no fields rather than null', async () => {
    fetchMock.mockResolvedValue(answer({ files: [{ id: 'a', fields: null }] }))
    expect(await readTags({ songs: ['a'] })).toEqual([{ id: 'a', fields: {} }])
  })

  it('takes a change with an empty error for an answer, not a refusal', async () => {
    fetchMock.mockResolvedValue(answer(change('done')))
    expect(await getTagChange('c')).toMatchObject({ state: 'done' })
  })

  it('hands on why a change failed', async () => {
    fetchMock.mockResolvedValue(answer(change('failed', { error: 'field' })))
    expect(await getTagChange('c')).toMatchObject({ state: 'failed', error: 'field' })
  })

  it('still rejects for a change that is not there', async () => {
    fetchMock.mockResolvedValue(answer({ detail: 'not_found' }, 404))
    await expect(getTagChange('c')).rejects.toBeInstanceOf(ConnectApiError)
  })

  it('asks for a page of the changes, or those of one album', async () => {
    fetchMock.mockImplementation(async () => answer({ total: 0, keptDays: 30, changes: [] }))
    await listTagChanges({ offset: 50, limit: 25, album: 'a b' })
    expect(fetchMock.mock.calls[0]![0]).toMatch(/changes\?offset=50&limit=25&album=a\+b$/)
    await listTagChanges({ offset: 0 })
    expect(fetchMock.mock.calls[1]![0]).toMatch(/changes$/)
  })
})

describe('followTagChange', () => {
  beforeEach(() => void vi.useFakeTimers())

  it('reports every step and ends with the change', async () => {
    fetchMock
      .mockResolvedValueOnce(answer(change('running')))
      .mockResolvedValueOnce(answer(change('done', { done: 2 })))
    const onProgress = vi.fn()
    const followed = followTagChange('c', { onProgress })
    await vi.advanceTimersByTimeAsync(CHANGE_POLL_MS)
    expect(await followed).toMatchObject({ state: 'done' })
    expect(onProgress.mock.calls.map(([c]) => c.done)).toEqual([1, 2])
  })

  it('stops asking once nobody wants to know', async () => {
    fetchMock.mockImplementation(async () => answer(change('running')))
    const stop = new AbortController()
    const followed = followTagChange('c', { signal: stop.signal })
    await vi.advanceTimersByTimeAsync(0)
    stop.abort()
    expect(await followed).toBeNull()
    await vi.advanceTimersByTimeAsync(10 * CHANGE_POLL_MS)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('gets over a hiccup, but not over an answer that never comes', async () => {
    fetchMock
      .mockRejectedValueOnce(new TypeError('offline'))
      .mockRejectedValueOnce(new TypeError('offline'))
      .mockResolvedValueOnce(answer(change('done')))
    const recovered = followTagChange('c')
    await vi.advanceTimersByTimeAsync(3 * CHANGE_POLL_MS)
    expect(await recovered).toMatchObject({ state: 'done' })

    fetchMock.mockRejectedValue(new TypeError('offline'))
    const lost = expect(followTagChange('c')).rejects.toThrow()
    await vi.advanceTimersByTimeAsync(5 * CHANGE_POLL_MS)
    await lost
  })

  it('gives up at once on a change the library does not know', async () => {
    fetchMock.mockImplementation(async () => answer({ detail: 'not_found' }, 404))
    await expect(followTagChange('c')).rejects.toThrow()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})

describe('asking elsewhere', () => {
  it('is null for a release without a cover, and rejects for the rest', async () => {
    fetchMock.mockResolvedValueOnce(answer({ detail: 'no_cover' }, 404))
    expect(await fetchReleaseCover(RELEASE)).toBeNull()
    fetchMock.mockResolvedValueOnce(answer({ detail: 'cover_unreachable' }, 502))
    await expect(fetchReleaseCover(RELEASE)).rejects.toThrow()
  })

  it('sends what a shop is searched by along with the release', async () => {
    vi.spyOn(navigator, 'language', 'get').mockReturnValue('de-AT')
    fetchMock.mockResolvedValue(answer({ id: 'c', thumbnail: 'data:', source: 'deezer' }))
    expect(await fetchReleaseCover(RELEASE)).toMatchObject({ source: 'deezer' })
    expect(JSON.parse(fetchMock.mock.calls[0]![1].body)).toEqual({
      release: 'r',
      releaseGroup: 'g',
      artist: 'Band',
      album: 'Album',
      country: 'at',
    })
  })

  it('unwraps the candidates', async () => {
    fetchMock.mockResolvedValue(answer({ candidates: [{ id: 'r' }] }))
    expect(await matchReleases({ files: [] })).toEqual([{ id: 'r' }])
  })

  it('names what was confirmed with an undo', async () => {
    fetchMock.mockResolvedValue(answer({ id: 'u', state: 'running' }))
    await undoTagChange('a/b', ['split'])
    const [url, init] = fetchMock.mock.calls[0]!
    expect(url).toMatch(/changes\/a%2Fb\/undo\?call=/)
    expect(JSON.parse(init.body)).toEqual({ confirm: ['split'] })
  })
})

describe('describeTagError', () => {
  it('names the file, the field and the reason', () => {
    const reason = 'One/w.wma\ngenre\nmore than one value'
    const error = new ConnectApiError('x', { detail: 'field', reason })
    expect(describeTagError(error, (key) => key)).toBe(
      'tagging.refused.field (w.wma: genre: more than one value)',
    )
    const changed = new ConnectApiError('x', { detail: 'changed', reason: 'One/w.wma\n\n' })
    expect(describeTagError(changed, (key) => key)).toBe('tagging.refused.changed (w.wma)')
  })

  it('words a refusal it knows', () => {
    const error = new ConnectApiError('x', { detail: 'changed' })
    expect(describeTagError(error, t)).toContain('tagging.refused.changed')
  })

  it('passes on the reason of one it does not', () => {
    const error = new ConnectApiError('x', { detail: 'odd', reason: 'disk full' })
    expect(describeTagError(error, t)).toBe('tagging.failed {"error":"disk full"}')
    expect(describeTagError(new Error('boom'), t)).toBe('tagging.failed {"error":"boom"}')
  })
})
