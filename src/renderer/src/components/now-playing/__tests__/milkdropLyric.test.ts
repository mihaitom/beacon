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
    expect(at(5)).toBeNull()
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

  it('follows the timing the listener corrected', () => {
    useLyricsStore().offset = 5
    expect(at(12)).toBeNull()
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

  it('comes back throughout a song without lyrics to show', () => {
    useMilkdropStore().set({ lyrics: false })
    expect(title(46)).toBe('Cross Me')
    useMilkdropStore().set({ lyrics: true })
    useLyricsStore().synced = false
    expect(title(46)).toBe('Cross Me')
    expect(title(46, true)).toBeNull()
  })
})
