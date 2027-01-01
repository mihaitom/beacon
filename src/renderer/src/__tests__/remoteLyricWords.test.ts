// The Remote Control's lyrics light up word by word where the sheet has the
// times: driven from here with real DOM, as in remoteNowPlaying.test.ts.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { resolve } from 'path'
import { pathToFileURL } from 'url'

const REMOTE = resolve(__dirname, '../../../../connect/static/remote/js')
const load = (file: string) => import(/* @vite-ignore */ pathToFileURL(resolve(REMOTE, file)).href)

const SONG = { id: 's1', title: 'A song', artist: 'Someone', duration: 200 }
const LINES = [
  {
    time: 10,
    text: 'Hello wonderwall',
    words: [
      { from: 0, time: 10 },
      { from: 6, time: 10.5 },
      { from: 12, time: 11 },
    ],
  },
  { time: 14, text: 'no times' },
  {
    time: 20,
    text: 'la le',
    words: [
      { from: 0, time: 20 },
      { from: 3, time: 24 },
    ],
    ends: 25,
  },
  { time: 22, text: '(oh)', words: [{ from: 0, time: 22 }], ends: 26, backing: true },
]

describe("the Remote Control's lyrics", () => {
  let cleanup: () => void
  let setSnapshot: (snapshot: object) => void

  const at = (position: number, playing = true) =>
    setSnapshot({ playing, position, current_song: SONG, queue: [SONG], casting: [], radio: null })
  const lines = () => [...document.querySelectorAll('.np-lyric')]
  const sung = () =>
    [...document.querySelectorAll('.np-lyric--active .np-lyric__word--sung')]
      .map((word) => word.textContent)
      .join('')

  beforeEach(async () => {
    vi.useFakeTimers()
    Element.prototype.scrollTo ??= () => {}
    document.body.innerHTML = `
      <header><span id="app-bar-actions"></span></header><main id="view-root"></main>`
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => ({
        ok: true,
        status: 200,
        json: async () =>
          url.startsWith('/remote/lyrics') ? { song_id: 's1', synced: true, lines: LINES } : {},
      })),
    )
    const { renderNowPlaying } = await load('views/now-playing.js')
    ;({ setSnapshot } = await load('state.js'))
    cleanup = renderNowPlaying(document.getElementById('view-root')!)
    at(5)
    document.querySelector<HTMLButtonElement>('#np-tool-lyrics')!.click()
    await vi.advanceTimersByTimeAsync(0)
  })

  afterEach(() => {
    cleanup()
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('light up as the song runs on between two snapshots', () => {
    expect(lines()[0]!.textContent).toBe('Hello wonderwall')
    at(10.1)
    expect(sung()).toBe('Hello ')
    vi.advanceTimersByTime(500)
    expect(sung()).toBe('Hello wonder')
    // Behind by a moment: nothing goes dark again.
    at(10.4)
    expect(sung()).toBe('Hello wonder')
    vi.advanceTimersByTime(700)
    expect(sung()).toBe('Hello wonderwall')
  })

  it('go back with a jump, and stand still in a pause', () => {
    at(11.5)
    expect(sung()).toBe('Hello wonderwall')
    at(10, false)
    expect(sung()).toBe('Hello ')
    vi.advanceTimersByTime(3000)
    expect(sung()).toBe('Hello ')
    at(10)
    expect(sung()).toBe('Hello ')
  })

  it('do not run on when the position no longer moves', () => {
    at(8)
    setSnapshot({ playing: true, position: 10 })
    vi.advanceTimersByTime(400)
    for (let i = 0; i < 4; i++) setSnapshot({ playing: true, position: 10 })
    vi.advanceTimersByTime(200)
    expect(sung()).toBe('Hello wonder')
  })

  it('light up in two lines at once where one is sung behind the other', () => {
    const scrolled = vi.spyOn(Element.prototype, 'scrollTo')
    const lit = () =>
      lines()
        .filter((line) => line.classList.contains('np-lyric--active'))
        .map((line) => line.textContent)
    at(21)
    expect(lit()).toEqual(['la le'])
    scrolled.mockClear()
    at(22.5)
    expect(lit()).toEqual(['la le', '(oh)'])
    expect(sung()).toBe('la (oh)')
    at(24.5)
    expect(sung()).toBe('la le(oh)')
    at(27)
    expect(lit()).toEqual(['la le'])
    expect(lines()[3]!.classList.contains('np-lyric--past')).toBe(true)
    expect(scrolled).not.toHaveBeenCalled()
    at(22.5)
    expect(sung()).toBe('la (oh)')
  })

  it('are asked for again when the app shows others for the song', async () => {
    const asked = () =>
      vi.mocked(fetch).mock.calls.filter(([url]) => String(url).startsWith('/remote/lyrics')).length
    const answer = (key: string, text: string) =>
      vi.mocked(fetch).mockImplementation(
        async () =>
          ({
            ok: true,
            status: 200,
            json: async () => ({ song_id: 's1', synced: true, key, lines: [{ time: 1, text }] }),
          }) as Response,
      )
    at(5)
    expect(asked()).toBe(1)
    answer('k2', 'another match')
    setSnapshot({ lyrics_key: 'k1' })
    await vi.advanceTimersByTimeAsync(0)
    expect(lines().map((line) => line.textContent)).toEqual(['another match'])
    setSnapshot({ lyrics_key: 'k1' })
    setSnapshot({ lyrics_key: 'k2' })
    await vi.advanceTimersByTimeAsync(0)
    expect(asked()).toBe(2)

    const button = document.querySelector<HTMLButtonElement>('#np-tool-lyrics')!
    button.click()
    answer('k3', 'a third')
    setSnapshot({ lyrics_key: 'k3' })
    await vi.advanceTimersByTimeAsync(0)
    expect(asked()).toBe(2)
    button.click()
    await vi.advanceTimersByTimeAsync(0)
    expect(lines().map((line) => line.textContent)).toEqual(['a third'])
  })

  describe('the app is still looking for', () => {
    const answerWith = (answer: object) =>
      vi
        .mocked(fetch)
        .mockImplementation(
          async () => ({ ok: true, status: 200, json: async () => answer }) as Response,
        )
    const found = { song_id: 's1', synced: true, key: 'k1', lines: [{ time: 1, text: 'found' }] }
    const button = () => document.querySelector<HTMLButtonElement>('#np-tool-lyrics')!

    beforeEach(async () => {
      answerWith({ song_id: 's1', loading: true, lines: [] })
      setSnapshot({ current_song: { ...SONG, id: 's0' } })
      await vi.advanceTimersByTimeAsync(0)
      setSnapshot({ current_song: SONG, lyrics_key: null })
      // Every retry used up.
      await vi.advanceTimersByTimeAsync(60_000)
      expect(lines()).toHaveLength(0)
      answerWith(found)
    })

    it('come once the app has them, also after the last retry', async () => {
      setSnapshot({ lyrics_key: 'k1' })
      await vi.advanceTimersByTimeAsync(0)
      expect(lines().map((line) => line.textContent)).toEqual(['found'])
    })

    it('are asked for again on opening them', async () => {
      button().click()
      button().click()
      await vi.advanceTimersByTimeAsync(0)
      expect(lines().map((line) => line.textContent)).toEqual(['found'])
    })
  })

  it('go back to the top when the song starts over', () => {
    at(20)
    const scrolled = vi.spyOn(Element.prototype, 'scrollTo')
    scrolled.mockClear()
    at(0)
    expect(scrolled).toHaveBeenCalledWith(expect.objectContaining({ top: 0 }))
    scrolled.mockRestore()
  })

  it('ask for frames only while there are words to come', () => {
    const frames = vi.spyOn(globalThis, 'requestAnimationFrame')
    const asked = (ms: number) => {
      frames.mockClear()
      vi.advanceTimersByTime(ms)
      return frames.mock.calls.length
    }
    at(10.1)
    expect(asked(100)).toBeGreaterThan(2)
    vi.advanceTimersByTime(1000)
    expect(asked(500)).toBe(0)
    at(14.5)
    expect(lines()[1]!.classList.contains('np-lyric--active')).toBe(true)
    expect(asked(500)).toBe(0)
    at(10.1)
    document.querySelector<HTMLButtonElement>('#np-tool-lyrics')!.click()
    expect(asked(500)).toBe(0)
    document.querySelector<HTMLButtonElement>('#np-tool-lyrics')!.click()
    expect(asked(100)).toBeGreaterThan(2)
    cleanup()
    expect(asked(500)).toBe(0)
  })
})
