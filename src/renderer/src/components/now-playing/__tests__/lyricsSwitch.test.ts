// The lyrics button: a panel to open and close, and with Milkdrop on, its
// picture as a place for them too.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useLyricsStore } from '@/stores/lyrics'
import { useMilkdropStore } from '@/stores/milkdrop'
import type { Song } from '@/types/library'
import { rememberLyricsHint } from '@/services/milkdrop/lyricsHint'
import {
  hintAtLyrics,
  lyricsPlace,
  moveLyricsIntoPicture,
  moveLyricsOutOfPicture,
  switchLyrics,
} from '../hostSource'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue(undefined),
}))

function player({ milkdropActive = true, radio = false } = {}) {
  const api = {
    currentSong: radio ? null : ({ id: 's1' } as Song),
    milkdropActive,
    showLyrics: false,
    setLyricsOpen: (open: boolean) => {
      api.showLyrics = open
    },
  }
  const press = () => {
    switchLyrics(api)
    return lyricsPlace(api)
  }
  return { api, press }
}

describe('the lyrics button', () => {
  beforeEach(() => {
    localStorage.clear()
    setActivePinia(createPinia())
    useLyricsStore().$patch({ songId: 's1', synced: true, loading: false })
  })

  it('steps from off to the picture, the panel and back', () => {
    const { api, press } = player()
    expect(lyricsPlace(api)).toBe('off')
    expect([press(), press(), press(), press()]).toEqual(['picture', 'panel', 'off', 'picture'])
  })

  it('skips the picture for lyrics without times, and keeps it for the next song', () => {
    const { api, press } = player()
    press()
    useLyricsStore().synced = false
    expect(lyricsPlace(api)).toBe('off')
    expect([press(), press()]).toEqual(['panel', 'off'])
    useLyricsStore().synced = true
    expect(lyricsPlace(api)).toBe('picture')
  })

  it('offers the picture while the lyrics are still loading', () => {
    useLyricsStore().$patch({ synced: false, loading: true })
    expect(player().press()).toBe('picture')
  })

  it.each([{ milkdropActive: false }, { radio: true }])(
    'only opens and closes the panel without Milkdrop or a song (%o)',
    (without) => {
      useMilkdropStore().set({ lyrics: true })
      const { api, press } = player(without)
      expect(press()).toBeNull()
      expect(api.showLyrics).toBe(true)
      press()
      expect(api.showLyrics).toBe(false)
      expect(useMilkdropStore().settings.lyrics).toBe(true)
    },
  )

  it('moves open lyrics into the picture when Milkdrop comes on', () => {
    const { api } = player()
    api.showLyrics = true
    moveLyricsIntoPicture(api)
    expect(lyricsPlace(api)).toBe('picture')
  })

  it('leaves the panel open for lyrics without times, and closed lyrics off', () => {
    const { api } = player()
    moveLyricsIntoPicture(api)
    expect(lyricsPlace(api)).toBe('off')
    useLyricsStore().synced = false
    api.showLyrics = true
    moveLyricsIntoPicture(api)
    expect(lyricsPlace(api)).toBe('panel')
  })

  it('opens the panel for lyrics in the picture when Milkdrop goes off', () => {
    const { api } = player()
    useMilkdropStore().set({ lyrics: true })
    moveLyricsOutOfPicture(api)
    expect(api.showLyrics).toBe(true)
    expect(useMilkdropStore().settings.lyrics).toBe(true)
  })

  it('opens none that were not on screen', () => {
    const { api } = player()
    moveLyricsOutOfPicture(api)
    expect(api.showLyrics).toBe(false)
  })

  it('is hinted at a single time, and only where pressing it would help', () => {
    const { api, press } = player()
    expect(hintAtLyrics(api)).toBe(true)
    expect(hintAtLyrics(player({ milkdropActive: false }).api)).toBe(false)
    useLyricsStore().synced = false
    expect(hintAtLyrics(api)).toBe(false)
    useLyricsStore().synced = true
    press()
    expect(hintAtLyrics(api)).toBe(false)
    press()
    expect(hintAtLyrics(api)).toBe(true)
    rememberLyricsHint()
    expect(hintAtLyrics(api)).toBe(false)
  })
})
