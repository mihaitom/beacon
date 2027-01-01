import { resolve } from 'path'
import { pathToFileURL } from 'url'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

/** What the Remote Control offers for a song, in its queue and on its pages
 * (connect/static/remote/js/), driven with real DOM. */

const REMOTE = resolve(__dirname, '../../../../connect/static/remote/js')
const load = (file: string) => import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, file)).href)

interface RemoteSong {
  id: string
  title: string
  [key: string]: unknown
}

const song = (id: string, more: object = {}): RemoteSong => ({
  id,
  title: `Song ${id}`,
  artist: 'Someone',
  artist_id: 'ar1',
  album_id: 'al1',
  cover_art_url: '/remote/cover-art?id=1',
  in_library: true,
  ...more,
})

const SNAPSHOT = {
  playing: true,
  current_song: song('a'),
  radio: null,
  queue: [song('a'), song('b'), song('c'), song('d')],
  queue_index: 0,
  queue_locked_indexes: [],
  repeat: 'off',
  casting: [],
  audiomuse: true,
  song_radio_supported: true,
  favorites_supported: true,
  server_queue: null as object | null,
}

let answers: Record<string, unknown>
let failing: Set<string>
const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
  const path = url.split('?')[0]!
  const type = init?.body ? JSON.parse(String(init.body)).type : null
  const status = failing.has(type ?? path) ? 502 : 200
  return new Response(JSON.stringify(answers[path] ?? {}), { status })
})
const commands = () =>
  fetchMock.mock.calls
    .filter(([url]) => url === '/remote/command')
    .map(([, init]) => JSON.parse(String(init!.body)))

type Render = (root: HTMLElement, params?: unknown) => (() => void) | void
let setSnapshot: (snapshot: object) => void
let renderQueue: Render
let renderPlaylistDetail: Render
let renderHome: Render
let currentSongActions: (song: object) => { label: string }[]
let cleanup: (() => void) | void

beforeAll(async () => {
  vi.stubGlobal('fetch', fetchMock)
  ;({ setSnapshot } = await load('state.js'))
  ;({ renderQueue } = await load('views/queue.js'))
  ;({ renderPlaylistDetail } = await load('views/playlists.js'))
  ;({ renderHome } = await load('views/home.js'))
  ;({ currentSongActions } = await load('song-actions.js'))
})

beforeEach(() => {
  answers = {}
  failing = new Set()
  fetchMock.mockClear()
  setSnapshot(SNAPSHOT)
})

afterEach(() => {
  cleanup?.()
  document.body.innerHTML = ''
})

function open(render: Render, params?: unknown): HTMLElement {
  const root = document.createElement('div')
  document.body.appendChild(root)
  cleanup = render(root, params)
  return root
}

const button = (text: string) =>
  [...document.querySelectorAll<HTMLButtonElement>('button')].find((el) =>
    el.textContent!.includes(text),
  )!
const labels = (s: object) => currentSongActions(s).map(({ label }) => label)

describe('the actions for a song', () => {
  it('offer Discovery Radio and the path only with AudioMuse-AI', () => {
    expect(labels(song('b'))).toEqual(
      expect.arrayContaining(['Discovery Radio', 'Path to this song']),
    )
    setSnapshot({ ...SNAPSHOT, audiomuse: false })
    expect(labels(song('b'))).not.toContain('Discovery Radio')
    expect(labels(song('b'))).not.toContain('Path to this song')
  })

  it('offer no path to the song playing, from a station, or to another server', () => {
    expect(labels(song('a'))).not.toContain('Path to this song')
    expect(labels(song('srv:attic:b'))).not.toContain('Path to this song')
    setSnapshot({ ...SNAPSHOT, radio: { name: 'Harbour FM' } })
    expect(labels(song('b'))).not.toContain('Path to this song')
  })

  it('offer nothing the media server would have to know the song for', () => {
    expect(labels(song('ext:1', { in_library: false, artist_id: null, album_id: null }))).toEqual([
      'Show image',
    ])
  })
})

describe('the queue', () => {
  const rows = () => [...document.querySelectorAll<HTMLElement>('.row')]

  it('keeps the current and the locked song in place', () => {
    setSnapshot({ ...SNAPSHOT, queue_locked_indexes: [1] })
    open(renderQueue)
    const fixed = rows().map((row) => row.querySelector<HTMLButtonElement>('.row-action')!.disabled)
    expect(fixed).toEqual([true, true, false, false])
    // Right behind the locked one: moving it "next" would change nothing.
    rows()[2]!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }))
    expect(button('Play after the next song').disabled).toBe(true)
    expect(button('Move to end').disabled).toBe(false)
  })

  it('keeps both in place where a very short song is next', () => {
    setSnapshot({ ...SNAPSHOT, queue_locked_indexes: [1, 2] })
    open(renderQueue)
    const fixed = rows().map((row) => row.querySelector<HTMLButtonElement>('.row-action')!.disabled)
    expect(fixed).toEqual([true, true, true, false])
  })

  it('can be cleared once there is more than the current song', () => {
    const root = open(renderQueue)
    const clear = root.querySelector<HTMLButtonElement>('#queue-clear')!
    clear.click()
    expect(commands()).toEqual([{ type: 'queue-clear', payload: {} }])
    setSnapshot({ ...SNAPSHOT, queue: [song('a')] })
    expect(clear.classList.contains('hidden')).toBe(true)
  })

  it('offers the server copy only where there is one to load', async () => {
    const root = open(renderQueue)
    const loadBtn = root.querySelector<HTMLButtonElement>('#queue-load')!
    expect(loadBtn.classList.contains('hidden')).toBe(true)
    setSnapshot({ ...SNAPSHOT, server_queue: { can_save: true, load: 'empty' } })
    expect(loadBtn.classList.contains('hidden')).toBe(false)
    expect(loadBtn.disabled).toBe(true)
    setSnapshot({ ...SNAPSHOT, server_queue: { can_save: true, load: 'ready' } })
    loadBtn.click()
    // One at a time, and usable again after a failure.
    expect(loadBtn.disabled).toBe(true)
    await vi.waitFor(() => expect(loadBtn.disabled).toBe(false))
    expect(commands()).toEqual([{ type: 'server-queue-load', payload: {} }])
  })
})

describe('a playlist', () => {
  const songs = [song('a'), song('b')]
  const show = async (editable: boolean) => {
    answers['/remote/playlists/p1'] = {
      playlist: { id: 'p1', name: 'Harbor', songs_editable: editable },
      songs,
    }
    const root = open(renderPlaylistDetail, { id: 'p1' })
    await vi.waitFor(() => expect(root.querySelectorAll('.row')).toHaveLength(2))
    root.querySelectorAll<HTMLElement>('.row .row-action')[1]!.click()
    return root
  }

  it('gives a song up, and takes it back', async () => {
    const root = await show(true)
    button('Remove from playlist').click()
    await vi.waitFor(() => expect(root.querySelector('.playlist-notice')).not.toBeNull())
    button('Undo').click()
    await vi.waitFor(() => expect(root.querySelector('.playlist-notice')).toBeNull())
    expect(commands()).toEqual([
      { type: 'playlist-remove', payload: { playlistId: 'p1', index: 1, songId: 'b' } },
      { type: 'playlist-restore', payload: { playlistId: 'p1', songIds: ['a', 'b'] } },
    ])
  })

  it('offers no undo for a removal that failed', async () => {
    failing.add('playlist-remove')
    const root = await show(true)
    fetchMock.mockClear()
    button('Remove from playlist').click()
    await vi.waitFor(() =>
      expect(fetchMock.mock.calls.map(([url]) => url)).toContain('/remote/playlists/p1'),
    )
    await vi.waitFor(() => expect(button('Remove from playlist').disabled).toBe(false))
    expect(root.querySelector('.playlist-notice')).toBeNull()
  })

  it('that is not the own offers no removal', async () => {
    await show(false)
    expect(button('Add to playlist')).toBeDefined()
    expect(button('Remove from playlist')).toBeUndefined()
  })
})

describe("Home's mixes", () => {
  it('start one at a time, and the one playing is lit', async () => {
    answers['/remote/home'] = {
      recent: [],
      top_songs: [],
      newest: [],
      rediscover: [],
      discover: [],
    }
    answers['/remote/home/sonic'] = { moods: ['happy', 'unheard-of'], themes: ['city'] }
    const root = open(renderHome)
    await vi.waitFor(() => expect(root.querySelectorAll('.mix-tile')).toHaveLength(2))
    button('Happy').click()
    button('City').click()
    expect(commands()).toEqual([
      { type: 'play-home-mix', payload: { kind: 'mood', item: 'happy' } },
    ])
    setSnapshot({ ...SNAPSHOT, home_mix: 'mood:happy' })
    expect(button('Happy').classList.contains('mix-tile--playing')).toBe(true)
    expect(button('City').classList.contains('mix-tile--playing')).toBe(false)
  })
})
