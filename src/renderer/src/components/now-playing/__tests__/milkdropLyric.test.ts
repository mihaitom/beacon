// Which line Milkdrop gets to draw, and when it gets none.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLyricsStore } from '@/stores/lyrics'
import { useMilkdropStore } from '@/stores/milkdrop'
import type { Song } from '@/types/library'
import { milkdropLyric } from '../hostSource'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue(undefined),
}))

const song = { id: 's1' } as Song
const at = (localPosition: number, showLyrics = false, currentSong: Song | null = song) =>
  milkdropLyric({ currentSong, showLyrics, localPosition })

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

  it('says when the next line comes, but not where the singing ends', () => {
    expect(at(12)?.next).toEqual({ text: 'la', in: 8, after: 10 })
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
