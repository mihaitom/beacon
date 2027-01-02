// Skipping back and forth faster than lyrics arrive: the song asked for last
// is the one whose lyrics are shown.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { makeSong } from './fixtures'
import { autoLyrics } from '@/services/connect/lyrics'
import { writeLyrics } from '@/services/lyrics/lyricsStore'
import { clearLyricsCache, useLyricsStore } from '../lyrics'

vi.mock('@/services/connect/lyrics', () => ({ autoLyrics: vi.fn() }))
vi.mock('@/services/lyrics/lyricsSheets', () => ({
  NO_LYRICS: { source: 'none', id: 'none' },
  fetchAccountSheet: vi.fn(async () => undefined),
  reportSheet: vi.fn(async () => undefined),
}))

const kept = (id: string) =>
  writeLyrics(id, {
    synced: true,
    lines: [{ time: 1, text: `song ${id}` }],
    source: 'lrclib.net',
    remoteId: id,
    wordsSettled: true,
    cachedAt: Date.now(),
  })

describe('lyrics store - skipping', () => {
  beforeEach(async () => {
    setActivePinia(createPinia())
    localStorage.clear()
    await clearLyricsCache()
  })

  it('back to a song still being looked up shows its lyrics once they are there', async () => {
    kept('b')
    type Found = Awaited<ReturnType<typeof autoLyrics>>
    let answer: (found: Found) => void = () => {}
    vi.mocked(autoLyrics).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const lyrics = useLyricsStore()
    void lyrics.ensureLoaded(makeSong('a'))
    await flushPromises()
    await lyrics.ensureLoaded(makeSong('b'))
    expect(lyrics.lines[0]?.text).toBe('song b')

    await lyrics.ensureLoaded(makeSong('a'))
    expect([lyrics.songId, lyrics.loading, lyrics.lines]).toEqual(['a', true, []])
    answer({ id: '1', source: 'lrclib.net', name: 'A', artist: 'X', lyrics: '[00:01.00]song a' })
    await flushPromises()
    expect([lyrics.loading, lyrics.lines[0]?.text]).toEqual([false, 'song a'])
    expect(autoLyrics).toHaveBeenCalledOnce()
  })

  it('on does not bring up the lyrics of a song skipped meanwhile', async () => {
    kept('a')
    kept('b')
    const lyrics = useLyricsStore()
    await lyrics.ensureLoaded(makeSong('a'))
    void lyrics.ensureLoaded(makeSong('b'))
    void lyrics.ensureLoaded(makeSong('a'))
    await flushPromises()
    expect([lyrics.songId, lyrics.lines[0]?.text]).toEqual(['a', 'song a'])
  })
})
