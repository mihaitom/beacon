import { resolve } from 'path'
import { pathToFileURL } from 'url'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

/** The Remote Control's tabs (connect/static/remote/js/views/), driven with
 * real DOM - they have no test runner of their own. Coming back to a tab
 * used to start from "Loading" every time, until the desktop had answered
 * again through connect. */

const REMOTE = resolve(__dirname, '../../../../connect/static/remote/js')
const load = (file: string) => import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, file)).href)

type Render = (root: HTMLElement, params?: unknown, query?: URLSearchParams) => (() => void) | void

/** Answers the remote's requests by path; one left pending stands for a
 * desktop that has not answered yet. */
let answers: Record<string, unknown>
let pending: Set<string>
const fetchMock = vi.fn(async (url: string) => {
  const path = url.split('?')[0]!
  if (pending.has(path)) return new Promise<Response>(() => {})
  return new Response(JSON.stringify(answers[path] ?? {}), { status: 200 })
})

let renderRadio: Render
let renderHome: Render
let renderLibrary: Render
let renderPlaylists: Render

beforeAll(async () => {
  vi.stubGlobal('fetch', fetchMock)
  // The library asks which row is at the top to remember the place; jsdom
  // lays nothing out.
  document.elementFromPoint = () => null
  ;({ renderRadio } = await load('views/radio.js'))
  ;({ renderHome } = await load('views/home.js'))
  ;({ renderLibrary } = await load('views/library.js'))
  ;({ renderPlaylists } = await load('views/playlists.js'))
})

beforeEach(() => {
  pending = new Set()
  answers = {
    '/remote/radio-stations': { items: [{ id: 'r1', name: 'Harbour FM', favicon_url: null }] },
    '/remote/home': {
      recent: [],
      top_songs: [],
      newest: [],
      rediscover: [],
      discover: [{ id: 'al1', name: 'Low Water', artist: 'The Tide', cover_art_url: null }],
    },
    '/remote/songs': {
      items: [{ id: 's1', title: 'Harbor Lights', artist: 'The Tide', cover_art_url: null }],
      total: 1,
      sections: [],
      filters: {},
      filter_fields: [],
      sort_options: [],
      sort: { key: 'title', direction: 'asc' },
    },
    '/remote/library-folders': { folders: [], active: [] },
    '/remote/playlists': {
      username: 'me',
      items: [
        {
          id: 'p1',
          name: 'Road Trip',
          owner: 'me',
          song_count: 3,
          duration: 600,
          smart: false,
          cover_art_url: null,
        },
      ],
    },
  }
})

afterEach(() => {
  document.body.innerHTML = ''
})

/** Opens a tab, waits for the desktop's answer to show, and leaves again. */
async function visit(render: Render, shown: string): Promise<void> {
  const root = document.createElement('div')
  document.body.appendChild(root)
  const cleanup = render(root)
  await vi.waitFor(() => expect(root.textContent).toContain(shown))
  cleanup?.()
  root.remove()
}

/** Opens a tab while the desktop is still to answer. */
function open(render: Render): HTMLElement {
  const root = document.createElement('div')
  document.body.appendChild(root)
  render(root)
  return root
}

describe("the Remote Control's tabs, come back to", () => {
  it('shows the radio stations at once', async () => {
    await visit(renderRadio, 'Harbour FM')
    pending.add('/remote/radio-stations')
    expect(open(renderRadio).textContent).toContain('Harbour FM')
  })

  it('shows Home at once', async () => {
    await visit(renderHome, 'Low Water')
    pending.add('/remote/home')
    expect(open(renderHome).textContent).toContain('Low Water')
  })

  it('shows the library at once', async () => {
    const library: Render = (root) => renderLibrary(root, {}, new URLSearchParams())
    await visit(library, 'Harbor Lights')
    pending.add('/remote/songs')
    expect(open(library).textContent).toContain('Harbor Lights')
  })

  it('shows the playlists at once', async () => {
    await visit(renderPlaylists, 'Road Trip')
    pending.add('/remote/playlists')
    expect(open(renderPlaylists).textContent).toContain('Road Trip')
  })

  it('replaces what it showed once the desktop answers differently', async () => {
    await visit(renderRadio, 'Harbour FM')
    answers['/remote/radio-stations'] = {
      items: [{ id: 'r2', name: 'Night Shift', favicon_url: null }],
    }
    const root = open(renderRadio)
    await vi.waitFor(() => expect(root.textContent).toContain('Night Shift'))
    expect(root.textContent).not.toContain('Harbour FM')
  })
})
