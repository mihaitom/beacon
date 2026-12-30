import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { resolve } from 'path'
import { pathToFileURL } from 'url'

/** The Remote Control is plain JS outside the renderer's tsconfig, so it is
 * imported by URL rather than as a module TypeScript has to have types for —
 * the same route remoteI18n.test.ts takes to its locale files. */
const REMOTE = resolve(__dirname, '../../../../connect/static/remote')

const SONG = {
  id: 's1',
  title: 'A song',
  artist: 'Someone',
  artist_id: 'ar1',
  album: 'An album',
  album_id: 'al1',
  cover_art_url: null,
  cover_art_id: null,
  duration: 200,
  starred: false,
}

/** The Remote Control's Now Playing is plain JS with no tests of its own in
 * connect/. This is the smoke test that catches the failures that leave a
 * screen dead rather than merely wrong: a missing element while the view
 * wires itself up used to throw before a single transport button had a
 * listener, so the page rendered and then ignored every tap. */
describe("the Remote Control's Now Playing", () => {
  beforeEach(() => {
    document.body.innerHTML = `
      <header class="app-bar">
        <i class="mdi mdi-lighthouse-on"></i>
        <span class="app-bar__title">Beacon</span>
        <span id="app-bar-actions" class="app-bar__actions"></span>
      </header>
      <main id="view-root"></main>
    `
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  async function mount() {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => ({
        ok: true,
        status: 200,
        json: async () => ({ source: null, backgrounds: [], is_artist: false }),
      })),
    )
    const [{ renderNowPlaying }, { setSnapshot }] = await Promise.all([
      import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, 'js/views/now-playing.js')).href),
      import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, 'js/state.js')).href),
    ])
    const root = document.getElementById('view-root')!
    const cleanup = renderNowPlaying(root)
    setSnapshot({
      playing: false,
      current_song: SONG,
      radio: null,
      queue: [SONG],
      queue_index: 0,
      casting: [],
      volume: 1,
    })
    return { root, cleanup }
  }

  it('says when a picked song fades in, and starts it at once when asked', async () => {
    const { root, cleanup } = await mount()
    const { setSnapshot } = await import(
      /* @vite-ignore */ pathToFileURL(resolve(REMOTE, 'js/state.js')).href
    )
    const row = root.querySelector('#np-fade')!
    expect(row.classList.contains('hidden')).toBe(true)

    const playing = { playing: true, current_song: SONG, radio: null, queue: [SONG], casting: [] }
    setSnapshot({ ...playing, fading_in: { title: 'Picked', starts_in: 11.2 } })
    expect(row.classList.contains('hidden')).toBe(false)
    expect(row.textContent).toContain('Picked')
    expect(row.textContent).toContain('12')
    // The song on its way out cannot be sought in.
    expect(root.querySelector('.waveform--disabled')).not.toBeNull()
    root.querySelector<HTMLButtonElement>('#np-fade-start')!.click()
    const sent = vi.mocked(fetch).mock.calls.map(([, init]) => String(init?.body ?? ''))
    expect(sent.some((body) => body.includes('start-picked-now'))).toBe(true)

    setSnapshot({ ...playing, fading_in: null })
    expect(row.classList.contains('hidden')).toBe(true)
    cleanup?.()
  })

  it('puts its toolbar in the app bar and still wires the transport', async () => {
    const { cleanup } = await mount()

    expect(document.querySelector('#app-bar-actions #np-toolbar')).not.toBeNull()
    document.querySelector<HTMLButtonElement>('#np-play')!.click()
    expect(vi.mocked(fetch)).toHaveBeenCalledWith(
      '/remote/command',
      expect.objectContaining({ method: 'POST' }),
    )

    cleanup()
    expect(document.querySelector('#app-bar-actions #np-toolbar')).toBeNull()
  })

  describe('the song menu', () => {
    const PLAYLISTS = [
      { id: 'p1', name: 'Harbor', other_server: null },
      { id: 'p2', name: 'Lighthouse', other_server: 'Attic' },
    ]

    async function playing(song: object) {
      const { setSnapshot } = await import(
        /* @vite-ignore */ pathToFileURL(resolve(REMOTE, 'js/state.js')).href
      )
      setSnapshot({ playing: true, current_song: song, queue: [song], casting: [], volume: 1 })
    }

    function answerPlaylists(answer: () => Promise<unknown> = async () => ({ items: PLAYLISTS })) {
      vi.mocked(fetch).mockImplementation(
        async (url) =>
          ({
            ok: true,
            status: 200,
            json: String(url).startsWith('/remote/playlist-choices') ? answer : async () => ({}),
          }) as Response,
      )
    }

    const more = () => document.querySelector<HTMLButtonElement>('#np-more')!
    const entry = (label: string) =>
      [...document.querySelectorAll<HTMLButtonElement>('.sheet button')].find((button) =>
        button.textContent!.includes(label),
      )
    const commands = () =>
      vi
        .mocked(fetch)
        .mock.calls.filter(([url]) => url === '/remote/command')
        .map(([, init]) => JSON.parse(String(init!.body)))

    it('adds the song it was opened on, also once the next one plays', async () => {
      const { cleanup } = await mount()
      answerPlaylists()
      more().click()
      await playing({ ...SONG, id: 's2', title: 'The next one' })
      entry('Add to playlist')!.click()
      await vi.waitFor(() => expect(entry('Harbor')).toBeDefined())
      // Another server's cannot hold it, and says so.
      expect(entry('Lighthouse')!.disabled).toBe(true)
      expect(entry('Lighthouse')!.textContent).toContain('Attic')

      entry('Harbor')!.click()

      await vi.waitFor(() => expect(document.querySelector('.sheet')).toBeNull())
      expect(commands()).toEqual([
        { type: 'playlist-add', payload: { playlistId: 'p1', songId: 's1' } },
      ])
      cleanup()
    })

    it('starts a new playlist named after the song', async () => {
      const { cleanup } = await mount()
      answerPlaylists()
      more().click()
      entry('Add to playlist')!.click()
      await vi.waitFor(() => expect(entry('Create new playlist')).toBeDefined())
      entry('Create new playlist')!.click()
      await vi.waitFor(() => expect(document.querySelector('.sheet')).toBeNull())
      expect(commands()).toEqual([
        { type: 'playlist-create', payload: { name: 'A song', songId: 's1' } },
      ])
      cleanup()
    })

    it('stays closed when it was closed before the playlists arrived', async () => {
      const { cleanup } = await mount()
      let arrive: (answer: unknown) => void = () => {}
      answerPlaylists(() => new Promise((resolve) => (arrive = resolve)))
      more().click()
      entry('Add to playlist')!.click()
      await new Promise((resolve) => setTimeout(resolve))
      document.querySelector<HTMLElement>('.sheet-backdrop')!.click()
      arrive({ items: PLAYLISTS })
      await new Promise((resolve) => setTimeout(resolve))
      expect(document.querySelector('.sheet')).toBeNull()
      cleanup()
    })

    it('says so when the playlists cannot be had, and can be tried again', async () => {
      const { cleanup } = await mount()
      answerPlaylists(async () => {
        throw new Error('no answer')
      })
      const failed = vi.fn()
      window.addEventListener('beacon-remote-command-failed', failed)
      more().click()
      entry('Add to playlist')!.click()
      await vi.waitFor(() => expect(failed).toHaveBeenCalled())
      await vi.waitFor(() => expect(entry('Add to playlist')!.disabled).toBe(false))
      window.removeEventListener('beacon-remote-command-failed', failed)
      document.querySelector<HTMLElement>('.sheet-backdrop')!.click()
      cleanup()
    })

    it('is not offered for a song the media server does not have', async () => {
      const { cleanup } = await mount()
      expect(more().classList.contains('hidden')).toBe(false)
      await playing({ ...SONG, id: 'ext:1', in_library: false })
      expect(more().classList.contains('hidden')).toBe(true)
      cleanup()
    })
  })
})
