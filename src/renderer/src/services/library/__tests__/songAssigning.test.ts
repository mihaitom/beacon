// Songs that are from no album together: each gets the tags of its own, and
// nothing is left of the wrong ones.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { ConnectApiError } from '@/services/connect/http'
import {
  fetchReleaseCover,
  loadRelease,
  readTags,
  type ReleaseMatch,
  type SongFile,
  type SongOption,
  type TagChange,
  type TagFields,
  type TagFile,
  type TagSaveRequest,
} from '@/services/connect/tagging'
import { emitter } from '@/emitter'
import { keepOneOf } from '@/services/connect/ownLibrary'
import { useLibraryStore } from '@/stores/library'
import { useTaggingStore } from '@/stores/tagging'
import {
  assignSongs,
  choiceKept,
  linkFiles,
  NotDropped,
  NotWritten,
  TrackGone,
  type SongChoice,
} from '../songAssigning'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  loadRelease: vi.fn(),
  readTags: vi.fn(),
  fetchReleaseCover: vi.fn(),
}))

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  keepOneOf: vi.fn(),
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
    expect(requests()).toMatchObject([
      { name: 'Album r1', cover: 'cov', coverMode: 'replace', decided: true },
    ])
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
    expect(await assign({ a: song('r1', 't1') })).toEqual({
      written: ['a'],
      dropped: [],
      failed: {},
    })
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
      expect(await through).toEqual({ written: ['a', 'b'], dropped: [], failed: {} })
      expect(held).toHaveBeenCalledWith(true)
      expect(held).toHaveBeenLastCalledWith(false)

      save.mockReset().mockRejectedValue(busy)
      let more = true
      const stopped = go(() => more)
      await vi.advanceTimersByTimeAsync(60_000)
      more = false
      await vi.advanceTimersByTimeAsync(2_000)
      expect(await stopped).toEqual({ written: [], dropped: [], failed: {} })

      // One that never ends costs one album its try, not each of them.
      const never = go(() => true)
      await vi.runAllTimersAsync()
      expect(await never).toEqual({ written: [], dropped: [], failed: { a: busy } })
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
    expect(save).toHaveBeenCalledOnce()
  })

  it('loads the next albums while one is written, and a failure of theirs only counts then', async () => {
    const asked = () => vi.mocked(loadRelease).mock.calls.map(([{ release }]) => release)
    const answer = vi.mocked(loadRelease).getMockImplementation()!
    vi.mocked(loadRelease).mockImplementation(async (what) => {
      if (what.release === 'r2') throw new Error('away')
      return answer(what)
    })
    let written: (change: TagChange) => void = () => {}
    save.mockImplementationOnce(() => new Promise((resolve) => (written = resolve)))
    const songs = ['r1', 'r2', 'r3', 'r4', 'r5'].map((r, i) => ['abcde'[i]!, song(r, 't')])
    const over = assign(Object.fromEntries(songs))
    await vi.waitFor(() => expect(save).toHaveBeenCalledOnce())
    expect(asked()).toEqual(['r1', 'r2', 'r3'])
    written(DONE)
    const so = await over
    expect(asked()).toEqual(['r1', 'r2', 'r3', 'r4', 'r5'])
    expect(so.written).toEqual(['a', 'c', 'd', 'e'])
    expect(Object.keys(so.failed)).toEqual(['b'])
  })
})

describe('assignSongs, of several files of a song', () => {
  /** Files as "id" for one with the right tags, "!id" for wrong ones and "?id"
   * for ones nobody has heard. */
  const one = (keep: string, names: string[], option?: SongOption): SongChoice => ({
    kind: 'one',
    keep,
    files: names.map((name) => {
      const tags = name[0] === '!' ? 'wrong' : name[0] === '?' ? 'unsure' : 'right'
      return { id: name.replace(/^[!?]/, ''), tags, worse: false } as SongFile
    }),
    ...(option ? { option } : {}),
  })
  const right = (id: string, more: TagFields = {}): TagFile =>
    ({
      id,
      fields: { title: [`Right ${id}`], album: ['Best'], mb_release: ['m1'], ...more },
    }) as unknown as TagFile
  let steps: string[]

  beforeEach(() => {
    steps = []
    save.mockImplementation(async ({ changes }: TagSaveRequest) => {
      steps.push(`write ${changes.map(({ id }) => id).join()}`)
      return DONE
    })
    vi.mocked(keepOneOf)
      .mockReset()
      .mockImplementation(async (keep, drop) => {
        steps.push(`keep ${keep}, drop ${drop}`)
        return { kept: {} as never, moved: [drop] }
      })
    vi.mocked(readTags)
      .mockReset()
      .mockImplementation(async ({ songs }) =>
        songs!.map((id) => right(id, { comment: ['Theirs'] })),
      )
    vi.spyOn(useLibraryStore(), 'reloadAfterScan').mockResolvedValue(undefined as never)
  })

  it('gives the one kept the tags of the other before that goes', async () => {
    const gone = vi.fn()
    emitter.on('songsDeleted', gone)
    const so = await assign({
      a: one('a', ['!a', 'x']),
      b: one('y', ['!b', 'y']),
      c: one('c', ['!c', 'z']),
    })
    emitter.off('songsDeleted', gone)
    expect(steps).toEqual(['keep y, drop b', 'write a,c', 'keep a, drop x', 'keep c, drop z'])
    expect(requests()[0]!.changes[0]!.fields).toEqual({
      title: ['Right x'],
      album: ['Best'],
      label: [],
      mb_release: ['m1'],
    })
    expect(so).toEqual({ written: ['a', 'c'], dropped: ['b', 'x', 'z'], failed: {} })
    expect(gone).toHaveBeenCalledExactlyOnceWith({ songs: ['b', 'x', 'z'], albums: [] })
  })

  it('deals once with several songs of the list that are the same one', async () => {
    const files = ['!a', '!b', 'x', 'y']
    const progress = vi.fn()
    const so = await assign({ a: one('a', files), b: one('a', files) }, progress)
    expect(steps).toEqual(['write a', 'keep a, drop b', 'keep a, drop x', 'keep a, drop y'])
    expect(so).toEqual({ written: ['a'], dropped: ['b', 'x', 'y'], failed: {} })
    expect(progress).toHaveBeenLastCalledWith(2, expect.anything())
  })

  it('takes the tags from the album chosen where no file has the right ones', async () => {
    const option = { release: 'r1', track: 't7' } as SongOption
    await assign({ a: one('a', ['!a', '!b'], option), c: song('r1', 't8') })
    expect(steps).toEqual(['write c,a', 'keep a, drop b'])
    // One that is not in the list is read first.
    steps.length = 0
    const so = await assign({ a: one('u', ['!a', '?u'], option) })
    expect(steps).toEqual(['write u', 'keep u, drop a'])
    expect(so).toMatchObject({ written: ['u'], dropped: ['a'] })
  })

  it('does nothing while the album is open', async () => {
    expect(await assign({ a: one('a', ['!a', '!b']) })).toMatchObject({ written: [], dropped: [] })
    expect(steps).toEqual([])
  })

  it('never throws away what another song goes for', async () => {
    await assign({ a: one('x', ['!a', 'x']), b: one('b', ['!b', 'x']) })
    expect(steps).toEqual(['keep x, drop a', 'write b'])
  })

  it('throws nothing away where the tags were not written', async () => {
    save.mockRejectedValue(new ConnectApiError('x', { detail: 'read_only' }))
    const { dropped, failed } = await assign({ a: one('a', ['!a', 'x']) })
    expect(keepOneOf).not.toHaveBeenCalled()
    expect(dropped).toEqual([])
    expect(Object.keys(failed)).toEqual(['a'])
  })

  it('writes nothing where the right tags cannot be read', async () => {
    const away = new Error('away')
    const choices = { a: one('a', ['!a', 'x']) }
    vi.mocked(readTags).mockResolvedValueOnce([])
    expect((await assign(choices)).failed.a).toBeInstanceOf(NotDropped)
    vi.mocked(readTags).mockRejectedValueOnce(away)
    expect((await assign(choices)).failed).toEqual({ a: away })
    expect(steps).toEqual([])
  })

  it('says of which the other file is still there, and does the rest', async () => {
    vi.mocked(keepOneOf).mockRejectedValueOnce(new ConnectApiError('x', { detail: 'changed' }))
    const so = await assign({ a: one('a', ['!a', 'x']), b: one('b', ['!b', 'y']) })
    expect(so.failed).toEqual({ a: expect.any(NotDropped) })
    expect(so).toMatchObject({ written: ['b'], dropped: ['y'] })
  })

  it('waits while the library is busy, also with a search for duplicates', async () => {
    vi.useFakeTimers()
    try {
      for (const detail of ['busy', 'running'])
        vi.mocked(keepOneOf).mockRejectedValueOnce(new ConnectApiError('x', { detail }))
      const assigned = assign({ a: one('x', ['!a', 'x']) })
      await vi.runAllTimersAsync()
      expect(await assigned).toEqual({ written: [], dropped: ['a'], failed: {} })
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('choiceKept', () => {
  it('puts an album no longer found beside the others of its song', () => {
    const of = (release: string) =>
      ({ release, track: 't', artist: 'A', title: 'Song', album: release }) as SongOption
    const heard = {
      song: 'A - Song',
      by: 'A',
      entries: 7,
      fits: true,
      options: [of('r1'), of('r2')],
    }
    const kept = choiceKept({ kind: 'song', option: of('r9') }, { clear: true, songs: [heard] })!
    expect(kept.choice).toMatchObject({ kind: 'song', option: { release: 'r9' } })
    expect(kept.named).toMatchObject({ song: 'A - Song', entries: 7 })
    expect(kept.named!.options.map(({ release }) => release)).toEqual(['r1', 'r2', 'r9'])
  })

  it('shows an album searched for by name again for one of several files too', () => {
    const files = [
      { id: 'a', tags: 'wrong' },
      { id: 'b', tags: 'wrong' },
    ] as SongFile[]
    const option = { release: 'r9', track: 't', artist: 'A', title: 'Song' } as SongOption
    const found = { clear: false, songs: [], elsewhere: { files, best: 'a' } }
    const kept = choiceKept({ kind: 'one', keep: 'a', files, option }, found)!
    expect(kept.choice).toMatchObject({ kind: 'one', option: { release: 'r9' } })
    expect(kept.named!.options.map(({ release }) => release)).toEqual(['r9'])
  })
})

describe('linkFiles', () => {
  const of = (...ids: string[]) => ({
    clear: true,
    songs: [],
    elsewhere: { files: ids.map((id) => ({ id })) as SongFile[], best: 'x' },
  })
  const ids = (found: Record<string, { elsewhere?: { files: SongFile[] } }>) =>
    Object.entries(found).map(([id, one]) => `${id}: ${one.elsewhere!.files.map((f) => f.id)}`)

  it('names each file of a song first for itself, also one nothing was found of', () => {
    const found = { a: of('a', 'b', 'x'), b: { clear: true, songs: [] }, d: of('d', 'c', 'x') }
    expect(ids(linkFiles(found, new Set('abcd')))).toEqual(['b: b,a,x', 'c: c,d,x'])
  })

  it('leaves alone what knows as many, and songs that are not in the list', () => {
    const found = { a: of('a', 'b', 'x'), b: of('b', 'a', 'x') }
    expect(linkFiles(found, new Set('ab'))).toEqual({})
  })
})
