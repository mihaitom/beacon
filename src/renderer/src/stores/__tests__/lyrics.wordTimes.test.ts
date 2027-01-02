// Sheets kept from before Beacon asked for word times: lrc.red's are fetched
// once more, others give way to one that has them and fits as well.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { makeSong } from './fixtures'
import { autoLyrics, getLyricsByRemoteId, wordTimedInstead } from '@/services/connect/lyrics'
import { fetchAccountSheet, reportSheet, type AccountSheet } from '@/services/lyrics/lyricsSheets'
import { writeStoredOffset } from '@/services/lyrics/lyricsOffsets'
import { readLyrics, writeLyrics } from '@/services/lyrics/lyricsStore'
import { clearLyricsCache, reloadLyricsCacheForAccount, useLyricsStore } from '../lyrics'
import { useAuthStore } from '../auth'

vi.mock('@/services/connect/http', () => ({ fetchConnect: vi.fn().mockRejectedValue('down') }))
vi.mock('@/services/connect/lyrics', () => ({
  autoLyrics: vi.fn(),
  getLyricsByRemoteId: vi.fn(),
  searchLyrics: vi.fn(),
  wordTimedInstead: vi.fn(),
}))
vi.mock('@/services/lyrics/lyricsSheets', () => ({
  NO_LYRICS: { source: 'none', id: 'none' },
  fetchAccountSheet: vi.fn(),
  reportSheet: vi.fn(),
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

const other = {
  ...kept,
  source: 'lrclib.net',
  remoteId: '7',
  picked: false,
  cachedAt: Date.now() - 60_000,
}
const OLD = { source: 'lrclib.net', id: '7' }
const TIMED = '[00:01.00]<00:01.00>oh <00:01.50>no'
const match = { artist: 'A', name: 'N', source: 'lrc.red', id: 'ISRC1', lyrics: TIMED }

async function play(entry?: object) {
  if (entry) writeLyrics('a', entry)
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
    vi.mocked(getLyricsByRemoteId).mockReset().mockResolvedValue(TIMED)
    vi.mocked(wordTimedInstead).mockReset().mockResolvedValue(match)
    vi.mocked(autoLyrics).mockReset()
    vi.mocked(fetchAccountSheet).mockReset().mockResolvedValue(undefined)
    vi.mocked(reportSheet).mockReset().mockResolvedValue(undefined)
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

  it('are fetched once more where the lines were kept without their ends', async () => {
    const words = [{ from: 0, time: 1 }]
    const lyrics = await play({
      ...kept,
      wordsSettled: true,
      lines: [{ time: 1, text: 'oh no', words }],
    })
    expect(lyrics.lines[0]!.ends).toBe(1.5)
    reloadLyricsCacheForAccount()
    await lyrics.ensureLoaded(song)
    await flushPromises()
    expect(getLyricsByRemoteId).toHaveBeenCalledTimes(1)
  })

  it('leave the lyrics as they are when they cannot be had', async () => {
    vi.mocked(getLyricsByRemoteId).mockRejectedValue(new Error('down'))
    const lyrics = await play(kept)
    expect(lyrics.lines).toEqual(kept.lines)
  })

  it('come with another sheet that fits, in the account as well', async () => {
    let account: AccountSheet = { ...OLD, picked: false }
    vi.mocked(fetchAccountSheet).mockImplementation(async () => account)
    vi.mocked(reportSheet).mockImplementation(async (_, sheet) => (account = sheet))
    const lyrics = await play(other)
    expect(vi.mocked(wordTimedInstead).mock.calls[0]![1]).toEqual(OLD)
    expect([lyrics.source, lyrics.lines[0]!.words?.length]).toEqual(['lrc.red', 2])
    expect(reportSheet).toHaveBeenCalledExactlyOnceWith(
      'a',
      { source: 'lrc.red', id: 'ISRC1', picked: false },
      OLD,
    )
    expect(await readLyrics('a')).toMatchObject({
      remoteId: 'ISRC1',
      cachedAt: other.cachedAt,
    })
  })

  it('come with the same sheet where its source has them by now', async () => {
    vi.mocked(wordTimedInstead).mockResolvedValue({ ...match, ...OLD })
    vi.mocked(fetchAccountSheet).mockResolvedValue({ ...OLD, picked: false })
    const lyrics = await play(other)
    expect([lyrics.source, lyrics.lines[0]!.words?.length]).toEqual(['lrclib.net', 2])
    expect(reportSheet).not.toHaveBeenCalled()
    expect((await readLyrics('a')) as object).toMatchObject({ insteadOf: undefined })
  })

  it('come with another sheet where lrc.red has only lines', async () => {
    vi.mocked(getLyricsByRemoteId).mockResolvedValue('[00:01.00]oh no')
    vi.mocked(wordTimedInstead).mockResolvedValue({ ...match, source: 'NetEase', id: '9' })
    expect((await play({ ...kept, picked: false })).source).toBe('NetEase')
  })

  it.each([
    [0, 2],
    [0.3, undefined],
  ])('of a picked sheet only come with its timing uncorrected (%s)', async (offset, words) => {
    writeStoredOffset('a', offset)
    const lyrics = await play({ ...other, picked: true })
    expect([lyrics.source, lyrics.lines[0]!.words?.length]).toEqual(['lrclib.net', words])
    expect(wordTimedInstead).not.toHaveBeenCalled()
  })

  it('stay when a server that does not know of the change names the old sheet', async () => {
    vi.mocked(fetchAccountSheet).mockResolvedValue({ ...OLD, picked: false })
    const lyrics = await play(other)
    await lyrics.ensureLoaded(song)
    await flushPromises()
    expect(lyrics.source).toBe('lrc.red')
    expect(getLyricsByRemoteId).not.toHaveBeenCalled()
  })

  it('give way to the old sheet picked on another device', async () => {
    const lyrics = await play(other)
    vi.mocked(fetchAccountSheet).mockResolvedValue({ ...OLD, picked: true })
    vi.mocked(getLyricsByRemoteId).mockResolvedValue('[00:01.00]oh no')
    await lyrics.ensureLoaded(song)
    await flushPromises()
    expect(lyrics.source).toBe('lrclib.net')
  })

  it.each([
    ['there are none', () => vi.mocked(wordTimedInstead).mockResolvedValue(null), 1],
    ['nobody could say', () => vi.mocked(wordTimedInstead).mockRejectedValue('down'), 2],
  ])('are asked for as often as needed when %s', async (_, answer, times) => {
    answer()
    const lyrics = await play(other)
    await lyrics.ensureLoaded(song)
    await flushPromises()
    expect(lyrics.lines).toEqual(other.lines)
    expect(wordTimedInstead).toHaveBeenCalledTimes(times)
  })

  it.each([
    ['picked by hand', { ...other, picked: true }, 0],
    ['from the file', { ...other, source: 'file', remoteId: null }, 0],
    ['with a corrected timing', other, 0.3],
  ])('are not looked for beside lyrics %s', async (_, entry, offset) => {
    writeStoredOffset('a', offset)
    await play(entry)
    expect(wordTimedInstead).not.toHaveBeenCalled()
  })

  it('are looked for beside lyrics without any, where those of lines will do', async () => {
    vi.mocked(wordTimedInstead).mockResolvedValue({ ...match, lyrics: '[00:01.00]oh no' })
    const plain = { ...other, synced: false }
    expect((await play(plain)).synced).toBe(true)
  })

  it('of lines alone do not replace those of lines', async () => {
    vi.mocked(wordTimedInstead).mockResolvedValue({ ...match, lyrics: '[00:01.00]oh no' })
    expect((await play(other)).source).toBe('lrclib.net')
  })

  it('are not taken once the timing is corrected meanwhile', async () => {
    vi.mocked(wordTimedInstead).mockImplementation(async () => {
      writeStoredOffset('a', 0.3)
      return match
    })
    expect((await play(other)).source).toBe('lrclib.net')
  })

  it('are looked for with the sheet the account names, on a new device', async () => {
    vi.mocked(fetchAccountSheet).mockResolvedValue({ ...OLD, picked: false })
    vi.mocked(getLyricsByRemoteId).mockResolvedValue('[00:01.00]oh no')
    expect((await play()).source).toBe('lrc.red')
  })

  it('are looked for again after an outage at the first lookup', async () => {
    vi.mocked(autoLyrics).mockResolvedValue({
      ...match,
      ...OLD,
      lyrics: '[00:01.00]oh no',
      wordsUnknown: true,
    })
    const lyrics = await play()
    expect(lyrics.source).toBe('lrclib.net')
    await lyrics.ensureLoaded(song)
    await flushPromises()
    expect(lyrics.source).toBe('lrc.red')
  })
})
