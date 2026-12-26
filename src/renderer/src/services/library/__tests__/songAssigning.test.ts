// Songs that are from no album together: each gets the tags of its own, and
// nothing is left of the wrong ones.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { ConnectApiError } from '@/services/connect/http'
import {
  fetchReleaseCover,
  loadRelease,
  type ReleaseMatch,
  type SongOption,
  type TagChange,
  type TagFields,
  type TagFile,
  type TagSaveRequest,
} from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import { assignSongs, choiceKept, NotWritten, TrackGone, type SongChoice } from '../songAssigning'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  loadRelease: vi.fn(),
  fetchReleaseCover: vi.fn(),
}))

const COVER = { id: 'cov', thumbnail: '', source: 'archive' as const }
const DONE = { id: 'c', state: 'done' } as TagChange

function fileOf(id: string): TagFile {
  const fields: TagFields = {
    title: ['Wrong'],
    album: ['Forever'],
    label: ['Old label'],
    comment: ['Mine'],
  }
  return {
    id,
    revision: `rev-${id}`,
    path: `F/${id}.mp3`,
    duration: 200,
    fields,
    locked: '',
  } as TagFile
}

const song = (release: string, track: string): SongChoice => ({
  kind: 'song',
  option: { release, track } as SongOption,
})

let save: ReturnType<typeof vi.fn>
let refresh: ReturnType<typeof vi.fn>

const requests = () => save.mock.calls.map(([request]) => request as TagSaveRequest)

function assign(choices: Record<string, SongChoice>, onProgress?: (done: number) => void) {
  const files = Object.keys(choices).map(fileOf)
  const sounds = { a: { id: 'x', sure: true, songs: [] } }
  return assignSongs({ files, choices, sounds, name: 'Forever', hardlinks: false }, onProgress)
}

beforeEach(() => {
  setActivePinia(createPinia())
  save = vi.fn().mockResolvedValue(DONE)
  refresh = vi.fn()
  Object.assign(useTaggingStore(), { save, refresh })
  vi.spyOn(console, 'error').mockImplementation(() => {})
  vi.spyOn(console, 'warn').mockImplementation(() => {})
  vi.mocked(fetchReleaseCover).mockReset().mockResolvedValue(COVER)
  vi.mocked(loadRelease)
    .mockReset()
    .mockImplementation(async ({ release, files, chosen = {} }) => {
      // As connect pairs: each track once, and only one the release has.
      const given = new Set<string>()
      const pairs = Object.fromEntries(
        files.map(({ id }) => {
          const { [id]: track } = chosen
          const free = !!track && track !== 'gone' && !given.has(track)
          if (free) given.add(track)
          return [id, { track: free ? track : null }]
        }),
      )
      const fields = Object.fromEntries(
        files.map(({ id }) => [id, pairs[id]!.track ? { title: [`Right ${id}`] } : {}]),
      )
      return {
        release: { id: release, title: `Album ${release}` },
        pairs,
        fields,
      } as unknown as ReleaseMatch
    })
})

describe('assignSongs', () => {
  it('leaves nothing of the wrong album but the comment', async () => {
    const { written } = await assign({ a: song('r1', 't7') })
    expect(loadRelease).toHaveBeenCalledWith(
      expect.objectContaining({
        release: 'r1',
        chosen: { a: 't7' },
        sounds: { a: expect.anything() },
      }),
    )
    expect(requests()).toMatchObject([{ name: 'Album r1', cover: 'cov', coverMode: 'replace' }])
    expect(requests()[0]!.changes[0]!.fields).toEqual({ title: ['Right a'], album: [], label: [] })
    expect(written).toEqual(['a'])
  })

  it('writes the songs of one album together, and touches no undecided one', async () => {
    const progress = vi.fn()
    await assign(
      {
        a: song('r1', 't1'),
        b: { kind: 'open' },
        c: song('r2', 't1'),
        d: song('r1', 't2'),
        e: { kind: 'keep' },
      },
      progress,
    )
    const songs = requests().map(({ changes }) => changes.map(({ id }) => id))
    expect(songs).toEqual([['a', 'd'], ['c']])
    expect(progress.mock.calls.map(([done]) => done)).toEqual([2, 3])
    // The rest of the app hears of it once.
    expect(refresh).toHaveBeenCalledOnce()
  })

  it('gives two copies of a song the same tags', async () => {
    const { written } = await assign({ a: song('r1', 't1'), b: song('r1', 't1') })
    expect(requests().flatMap(({ changes }) => changes.map(({ fields }) => fields.title))).toEqual([
      ['Right a'],
      ['Right b'],
    ])
    expect(written).toEqual(['a', 'b'])
  })

  it('leaves a song alone whose track the release has no more', async () => {
    const { written, failed } = await assign({ a: song('r1', 'gone'), b: song('r1', 't1') })
    expect(requests().flatMap(({ changes }) => changes.map(({ id }) => id))).toEqual(['b'])
    expect(written).toEqual(['b'])
    expect(failed).toEqual({ a: expect.any(TrackGone) })
  })

  it('has what no field is about removed too', async () => {
    await assign({ a: song('r1', 't1') })
    expect(requests()[0]!.changes[0]!.whole).toBe(true)
  })

  it('takes a song that is right already for done', async () => {
    save.mockRejectedValue(new ConnectApiError('x', { detail: 'nothing' }))
    expect(await assign({ a: song('r1', 't1') })).toEqual({ written: ['a'], failed: {} })
  })

  it('empties the tags of a song nobody knows, with the wrong cover', async () => {
    await assign({ a: { kind: 'clear' } })
    expect(loadRelease).not.toHaveBeenCalled()
    expect(requests()).toMatchObject([{ cover: '', coverMode: 'remove' }])
    expect(requests()[0]!.changes[0]!.fields).toEqual({ title: [], album: [], label: [] })
  })

  it('takes the wrong cover out where there is no right one', async () => {
    vi.mocked(fetchReleaseCover).mockRejectedValue(new Error('away'))
    await assign({ a: song('r1', 't1') })
    expect(requests()).toMatchObject([{ cover: '', coverMode: 'remove' }])
  })

  it('goes on after one that fails, and says which', async () => {
    const refused = new ConnectApiError('x', { detail: 'changed' })
    save
      .mockRejectedValueOnce(refused)
      .mockResolvedValueOnce({ id: 'c', state: 'failed', error: 'field' })
    const { written, failed } = await assign({
      a: song('r1', 't'),
      b: song('r2', 't'),
      c: song('r3', 't'),
    })
    expect(written).toEqual(['c'])
    expect(failed.a).toBe(refused)
    expect(failed.b).toBeInstanceOf(NotWritten)
  })

  it('waits for the library to be through with the last one', async () => {
    vi.useFakeTimers()
    try {
      save.mockRejectedValueOnce(new ConnectApiError('x', { detail: 'busy' }))
      const assigned = assign({ a: song('r1', 't') })
      await vi.runAllTimersAsync()
      expect((await assigned).written).toEqual(['a'])
      expect(save).toHaveBeenCalledTimes(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it('waits out a long scan, says so, and can be stopped meanwhile', async () => {
    vi.useFakeTimers()
    try {
      const busy = new ConnectApiError('x', { detail: 'busy' })
      const until = Date.now() + 10 * 60_000
      const whileScanning = async () => {
        if (Date.now() < until) throw busy
        return DONE
      }
      save.mockImplementation(whileScanning)
      const held = vi.fn()
      const choices = { a: song('r1', 't'), b: song('r2', 't') }
      const request = { files: ['a', 'b'].map(fileOf), choices, sounds: {}, name: '' }
      const go = (goOn: () => boolean) =>
        assignSongs({ ...request, hardlinks: false }, () => {}, goOn, held)
      const through = go(() => true)
      await vi.runAllTimersAsync()
      expect(await through).toEqual({ written: ['a', 'b'], failed: {} })
      expect(held).toHaveBeenCalledWith(true)
      expect(held).toHaveBeenLastCalledWith(false)

      save.mockReset().mockRejectedValue(busy)
      let more = true
      const stopped = go(() => more)
      await vi.advanceTimersByTimeAsync(60_000)
      more = false
      await vi.advanceTimersByTimeAsync(2_000)
      expect(await stopped).toEqual({ written: [], failed: {} })

      // One that never ends costs one album its try, not each of them.
      const never = go(() => true)
      await vi.runAllTimersAsync()
      expect(await never).toEqual({ written: [], failed: { a: busy } })
    } finally {
      vi.useRealTimers()
    }
  })

  it('writes no further album once it is told to stop', async () => {
    const files = ['a', 'b'].map(fileOf)
    const choices = { a: song('r1', 't1'), b: song('r2', 't2') }
    let more = true
    await assignSongs(
      { files, choices, sounds: {}, name: '', hardlinks: false },
      () => (more = false),
      () => more,
    )
    expect(vi.mocked(loadRelease).mock.calls.map(([{ release }]) => release)).toEqual(['r1'])
  })
})

describe('choiceKept', () => {
  it('puts an album no longer found beside the others of its song', () => {
    const of = (release: string) =>
      ({ release, track: 't', artist: 'A', title: 'Song', album: release }) as SongOption
    const heard = { song: 'A - Song', entries: 7, fits: true, options: [of('r1'), of('r2')] }
    const kept = choiceKept({ kind: 'song', option: of('r9') }, { clear: true, songs: [heard] })!
    expect(kept.choice).toMatchObject({ kind: 'song', option: { release: 'r9' } })
    expect(kept.named).toMatchObject({ song: 'A - Song', entries: 7 })
    expect(kept.named!.options.map(({ release }) => release)).toEqual(['r1', 'r2', 'r9'])
  })
})
