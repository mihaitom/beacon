import { resolve } from 'path'
import { pathToFileURL } from 'url'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

/** The Remote Control's queue (connect/static/remote/js/views/queue.js),
 * which works out itself what can be done with a row. */

const REMOTE = resolve(__dirname, '../../../../connect/static/remote/js')
const load = (file: string) => import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, file)).href)

let setSnapshot: (snapshot: Record<string, unknown>) => void
let renderQueue: (root: HTMLElement) => () => void
let root: HTMLElement
let leave: () => void

const songs = ['a', 'b', 'c', 'd', 'e'].map((id) => ({ id, title: id, artist: '' }))

beforeAll(async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response('{}', { status: 200 })),
  )
  ;({ setSnapshot } = await load('state.js'))
  ;({ renderQueue } = await load('views/queue.js'))
})

beforeEach(() => {
  setSnapshot({ queue: songs, queue_index: 0, queue_position: undefined, queue_locked_indexes: [] })
  root = document.createElement('div')
  document.body.append(root)
  leave = renderQueue(root)
})

afterEach(() => {
  leave()
  document.body.innerHTML = ''
})

const rows = () => [...root.querySelectorAll<HTMLElement>('.row')]
const removable = () =>
  rows().map((row) => !row.querySelector<HTMLButtonElement>('.row-action')!.disabled)

/** Which of a row's own entries can be used: play, next, end, remove. */
function offered(index: number): boolean[] {
  rows()[index]!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
  const buttons = [...document.querySelectorAll<HTMLButtonElement>('.sheet button')]
  const entries = ['play', 'skip-next-outline', 'arrow-collapse-down', 'playlist-remove'].map(
    (icon) => buttons.find((button) => button.querySelector(`.mdi-${icon}`))!,
  )
  const usable = entries.map((button) => !button.disabled)
  document.querySelectorAll('.sheet, .sheet-backdrop').forEach((el) => el.remove())
  return usable
}

describe("the Remote Control's queue", () => {
  it('takes its place from the song playing, for an app that only says that', () => {
    expect(removable()).toEqual([false, true, true, true, true])
    expect(offered(1)).toEqual([true, false, true, true])
  })

  it('while a picked song waits to fade in, keeps to the place the queue has', () => {
    setSnapshot({ queue_position: 2 })
    expect(rows().map((row) => row.classList.contains('playing'))).toEqual([
      true,
      false,
      false,
      false,
      false,
    ])
    expect(removable()).toEqual([true, true, false, true, true])
    // The one picked starts at once; it cannot be moved or removed.
    expect(offered(2)).toEqual([true, false, false, false])
    expect(offered(1)).toEqual([true, true, true, true])
    expect(offered(3)).toEqual([true, false, true, true])
  })

  it('offers nothing in front of a next song that is where the queue starts over', () => {
    setSnapshot({ queue_index: 4, queue_position: 4, queue_locked_indexes: [0] })
    expect(offered(1)).toEqual([true, false, false, true])
    expect(offered(2)).toEqual([true, true, false, true])
  })
})
