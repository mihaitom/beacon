// Sheets kept from before Beacon asked for word times: lrc.red's are fetched
// once more, and nothing else about them changes.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { makeSong } from './fixtures'
import { getLyricsByRemoteId } from '@/services/connect/lyrics'
import { readLyrics, writeLyrics } from '@/services/lyrics/lyricsStore'
import { clearLyricsCache, reloadLyricsCacheForAccount, useLyricsStore } from '../lyrics'
import { useAuthStore } from '../auth'

vi.mock('@/services/connect/http', () => ({ fetchConnect: vi.fn().mockRejectedValue('down') }))
vi.mock('@/services/connect/lyrics', () => ({
  autoLyrics: vi.fn(),
  getLyricsByRemoteId: vi.fn(),
  searchLyrics: vi.fn(),
}))

const song = makeSong('a')
const kept = {
  synced: true,
  lines: [{ time: 1, text: 'oh no' }],
  source: 'lrc.red',
  remoteId: 'ISRC1',
  picked: true,
  cachedAt: 5,
}

async function play(entry: object) {
  writeLyrics('a', entry)
  const lyrics = useLyricsStore()
  await lyrics.ensureLoaded(song)
  await flushPromises()
  return lyrics
}

describe('lyrics store - word times', () => {
  beforeEach(async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    setActivePinia(createPinia())
    localStorage.clear()
    await clearLyricsCache()
    useAuthStore().serverType = 'subsonic'
    vi.mocked(getLyricsByRemoteId)
      .mockReset()
      .mockResolvedValue('[00:01.00]<00:01.00>oh <00:01.50>no')
  })

  it('are fetched once for a sheet kept without them, which stays the pick it was', async () => {
    const lyrics = await play(kept)
    expect(lyrics.lines[0]!.words).toHaveLength(2)
    expect(await readLyrics('a')).toMatchObject({
      remoteId: 'ISRC1',
      picked: true,
      // Still due for the look at the file's own lyrics.
      cachedAt: 5,
    })
    reloadLyricsCacheForAccount()
    await lyrics.ensureLoaded(song)
    await flushPromises()
    expect(lyrics.lines[0]!.words).toHaveLength(2)
    expect(getLyricsByRemoteId).toHaveBeenCalledTimes(1)
  })

  it('leave the lyrics as they are when they cannot be had', async () => {
    vi.mocked(getLyricsByRemoteId).mockRejectedValue(new Error('down'))
    const lyrics = await play(kept)
    expect(lyrics.lines).toEqual(kept.lines)
  })

  it('are not asked for where the source has none', async () => {
    await play({ ...kept, source: 'lrclib.net' })
    expect(getLyricsByRemoteId).not.toHaveBeenCalled()
  })
})
