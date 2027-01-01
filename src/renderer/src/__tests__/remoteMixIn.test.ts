import { resolve } from 'path'
import { pathToFileURL } from 'url'
import { beforeAll, describe, expect, it, vi } from 'vitest'

/** The Remote Control's entries for mixing a song in
 * (connect/static/remote/js/song-actions.js), which decides on its own which
 * of the queue's songs can be. */

const REMOTE = resolve(__dirname, '../../../../connect/static/remote/js')
const load = (file: string) => import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, file)).href)

interface Action {
  disabled: boolean
  onSelect: () => Promise<unknown>
}
let setSnapshot: (snapshot: Record<string, unknown>) => void
let mixInActions: (target: { songId?: string; index?: number }) => Action[]
const fetchMock = vi.fn(async () => new Response('{}', { status: 200 }))

beforeAll(async () => {
  vi.stubGlobal('fetch', fetchMock)
  ;({ setSnapshot } = await load('state.js'))
  ;({ mixInActions } = await load('song-actions.js'))
})

const ways = (wait: string, ready: boolean) => [
  { kind: 'crossfade', wait, ready },
  { kind: 'beatmix', wait: 'beatmix', ready },
]
const offered = (target: { songId?: string; index?: number }) =>
  mixInActions(target).map((action) => !action.disabled)

describe("the Remote Control's mix-in entries", () => {
  it('are not there from an app that says nothing of them', () => {
    setSnapshot({ queue: [], queue_index: 0 })
    expect(mixInActions({ songId: 'x' })).toEqual([])
  })

  it('send the song, or its place, and which way', async () => {
    setSnapshot({ queue_index: 0, mix_in: ways('lead', true) })
    await mixInActions({ index: 2 })[1]!.onSelect()
    const [, init] = fetchMock.mock.calls.at(-1) as unknown as [string, RequestInit]
    expect(JSON.parse(String(init.body))).toMatchObject({
      type: 'mix-in',
      payload: { index: 2, kind: 'beatmix' },
    })
    expect(offered({ index: 0 })).toEqual([false, false])
  })

  it('once the next song is settled, are only for what the app would take', () => {
    setSnapshot({ queue_index: 0, queue_locked_indexes: [1], mix_in: ways('lead', false) })
    expect(offered({ songId: 'x' })).toEqual([false, false])
    expect(offered({ index: 1 })).toEqual([true, true])
    expect(offered({ index: 2 })).toEqual([false, false])
    setSnapshot({ queue_index: 0, queue_locked_indexes: [1], mix_in: ways('now', false) })
    expect(offered({ index: 2 })).toEqual([true, false])
    setSnapshot({ queue_index: 1, mix_in: ways('now', false), fading_in: { title: 'x' } })
    expect(offered({ index: 2 })).toEqual([false, false])
  })
})
