// Which line Milkdrop gets to draw, and when it gets none.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLyricsStore } from '@/stores/lyrics'
import { useMilkdropStore } from '@/stores/milkdrop'
import type { Song } from '@/types/library'
import { milkdropLyric, milkdropTitle } from '../hostSource'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue(undefined),
}))

const song = { id: 's1', title: 'Song' } as Song
const at = (localPosition: number, showLyrics = false, currentSong: Song | null = song) =>
  milkdropLyric({ currentSong, showLyrics, localPosition, milkdropBeatsBetween: () => [] })

describe('milkdropLyric', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    useMilkdropStore().set({ lyrics: true })
    useLyricsStore().$patch({
      songId: 's1',
      synced: true,
      offset: 0,
      lines: [
        { time: 10, text: 'la' },
        { time: 20, text: 'la' },
      ],
    })
  })

  it('gives the line being sung, and tells a repeated one apart', () => {
    expect(at(5)).toMatchObject({ text: '', next: { text: 'la', in: 5, after: 10 } })
    expect(at(12)?.text).toBe('la')
    expect(at(22)?.key).not.toBe(at(12)?.key)
  })

  it('counts the beats from the start of the line, also where the lyrics run late', () => {
    useLyricsStore().offset = 0.5
    const milkdropBeatsBetween = vi.fn(() => [10.5, 11])
    const api = { currentSong: song, showLyrics: false, localPosition: 12, milkdropBeatsBetween }
    const line = milkdropLyric(api)
    expect(line?.into).toBe(1.5)
    expect(line?.beats?.(4)).toEqual([0, 0.5])
    expect(milkdropBeatsBetween).toHaveBeenCalledWith(10.5, 14.5)
  })

  it('says when the next line comes, but not where the singing ends', () => {
    expect(at(12)?.next).toMatchObject({ text: 'la', in: 8, after: 10 })
    expect(at(22)?.next).toBeUndefined()
    useLyricsStore().lines.push({ time: 30, text: '' })
    expect(at(22)?.next).toBeUndefined()
  })

  it('counts the word times from the start of their line', () => {
    const { lines } = useLyricsStore()
    lines[0]!.words = [{ from: 0, time: 10.5 }]
    lines[1]!.words = [{ from: 0, time: 21 }]
    expect(at(12)).toMatchObject({
      words: [{ from: 0, time: 0.5 }],
      next: { words: [{ from: 0, time: 1 }] },
    })
  })

  it('leaves out what is sung in the background of a line', () => {
    const words = (time: number) => [{ from: 0, time }]
    useLyricsStore().lines = [
      { time: 10, text: 'la', words: words(10), ends: 18 },
      { time: 12, text: '(ooh)', words: words(12), ends: 19 },
      { time: 20, text: 'le', words: words(20), ends: 22 },
    ]
    expect(at(13)).toMatchObject({ text: 'la', into: 3, next: { text: 'le', in: 7, after: 10 } })
    expect(at(13)?.words).toHaveLength(1)
  })

  it('has no word times for a line still sung when the next takes its place', () => {
    const { lines } = useLyricsStore()
    lines[0]!.words = [{ from: 0, time: 20.6 }]
    expect(at(12)?.words).toBeUndefined()
    lines[0]!.words = [{ from: 0, time: 20.4 }]
    expect(at(12)?.words).toHaveLength(1)
  })

  it('follows the timing the listener corrected', () => {
    useLyricsStore().offset = 5
    expect(at(12)?.text).toBe('')
    expect(at(16)?.text).toBe('la')
  })

  it('gives none when switched off, with the panel open, unsynced, or for another song', () => {
    expect(at(12, true)).toBeNull()
    expect(at(12, false, { id: 's2' } as Song)).toBeNull()
    useLyricsStore().synced = false
    expect(at(12)).toBeNull()
    useLyricsStore().synced = true
    useMilkdropStore().set({ lyrics: false })
    expect(at(12)).toBeNull()
  })
})

describe('milkdropTitle', () => {
  const named = { id: 's1', title: 'Cross Me', artist: 'Ed Sheeran' } as Song
  const title = (localPosition: number, showLyrics = false) =>
    milkdropTitle({
      currentSong: named,
      showLyrics,
      localPosition,
      milkdropBeatsBetween: () => [],
    })?.text ?? null

  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    useMilkdropStore().set({ lyrics: true })
    useLyricsStore().$patch({
      songId: 's1',
      synced: true,
      offset: 0,
      lines: [
        { time: 0, text: '' },
        { time: 5, text: 'la' },
      ],
    })
  })

  it('shows in the intro, and gives way to the singing', () => {
    expect(title(2)).toBe('Cross Me')
    expect(title(5.5)).toBeNull()
    expect(title(46)).toBeNull()
  })

  it('leaves out an intro too short to read it in', () => {
    useLyricsStore().lines = [{ time: 2, text: 'la' }]
    expect(title(1)).toBeNull()
  })

  it('has the logo in a short intro too, but not in the last seconds of it', () => {
    const intro = (beat: number) =>
      milkdropTitle({
        currentSong: named,
        showLyrics: false,
        localPosition: 2.8,
        milkdropBeatsBetween: () => [beat],
      })
    useLyricsStore().lines = [{ time: 4.2, text: 'la' }]
    expect(intro(0.2)).toMatchObject({ opens: true, room: 4 })
    expect(intro(2.5)?.opens).toBe(false)
  })

  it('comes back only throughout a song that has no lyrics', () => {
    useMilkdropStore().set({ lyrics: false })
    expect(title(2)).toBe('Cross Me')
    expect(title(46)).toBeNull()
    useMilkdropStore().set({ lyrics: true })
    useLyricsStore().synced = false
    expect(title(46)).toBeNull()
    useLyricsStore().lines = [{ time: 0, text: '(Instrumental)' }]
    expect(title(46)).toBe('Cross Me')
    useLyricsStore().lines = []
    expect(title(46)).toBe('Cross Me')
    expect(title(46, true)).toBeNull()
  })

  it('needs an intro left to read it in after a transition', () => {
    const after = (from: number) =>
      milkdropTitle(
        {
          currentSong: named,
          showLyrics: false,
          localPosition: from,
          milkdropBeatsBetween: () => [],
        },
        from,
        from,
      )
    useLyricsStore().lines = [{ time: 14, text: 'la' }]
    expect(after(8)).toMatchObject({ into: 0, room: 6, opens: true })
    expect(after(11)).toBeNull()
  })

  describe('at the end of the song', () => {
    const long = { ...named, duration: 200 } as Song
    const last = (localPosition: number) =>
      milkdropTitle({
        currentSong: long,
        showLyrics: false,
        localPosition,
        milkdropBeatsBetween: () => [],
      })

    it('closes with title and artist, until the song is over', () => {
      expect(last(186)).toBeNull()
      expect(last(190)).toMatchObject({ text: 'Cross Me', by: 'Ed Sheeran', into: 3, ends: 10 })
      expect(last(199.5)?.key).toBe(last(190)?.key)
    })

    it('waits for the singing to be over, and stays away where it goes on too long', () => {
      useLyricsStore().lines = [{ time: 185, text: 'la' }]
      expect(last(190)).toBeNull()
      expect(last(192)?.into).toBe(1)
      useLyricsStore().lines = [{ time: 190, text: 'la' }]
      expect(last(199)).toBeNull()
    })

    it('leaves out the title shortly before, and closes no short song', () => {
      useLyricsStore().lines = []
      expect(last(181)).toBeNull()
      expect(last(136)).toMatchObject({ text: 'Cross Me' })
      expect(last(136)?.ends).toBeUndefined()
    })
  })
})
