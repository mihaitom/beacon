// Two devices that looked a song up by themselves can hold different sheets,
// timed differently (#121): the account decides which one all of them show.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { makeSong } from './fixtures'
import * as connectLyrics from '@/services/connect/lyrics'
import { fetchConnect } from '@/services/connect/http'
import { readStoredOffset, writeStoredOffset } from '@/services/lyrics/lyricsOffsets'
import { FILE_SOURCE, clearLyricsCache, useLyricsStore } from '../lyrics'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'
import { useLyricsProvidersStore } from '../lyricsProviders'
import type { AccountSheet } from '@/services/lyrics/lyricsSheets'

vi.mock('@/services/connect/http', () => ({ fetchConnect: vi.fn() }))
vi.mock('@/services/connect/lyrics', () => ({
  autoLyrics: vi.fn(),
  getLyricsByRemoteId: vi.fn(),
  searchLyrics: vi.fn(),
}))

const song = makeSong('a')
const sheetText = (id: string) => `[00:01.00]sheet ${id}`

let account: AccountSheet | null
let accountOffset: number | null
let reports: AccountSheet[]
let connectDown: boolean

function found(id: string): void {
  vi.mocked(connectLyrics.autoLyrics).mockResolvedValue({
    id,
    source: 'NetEase',
    name: song.title,
    artist: song.artist,
    lyrics: sheetText(id),
  })
}

function fileHas(text: string | null): void {
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
    getLyricsBySongId: async () =>
      text ? [{ lang: 'xxx', synced: true, line: [{ start: 1000, value: text }] }] : [],
    getSongDetails: async () => ({}),
  } as unknown as ReturnType<ReturnType<typeof useLibraryStore>['client']>)
}

async function play() {
  const lyrics = useLyricsStore()
  await lyrics.ensureLoaded(song)
  await flushPromises()
  return lyrics
}

describe("lyrics store — the account's sheet", () => {
  beforeEach(async () => {
    setActivePinia(createPinia())
    localStorage.clear()
    await clearLyricsCache()
    useAuthStore().serverType = 'subsonic'
    account = null
    accountOffset = null
    reports = []
    connectDown = false
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(connectLyrics.autoLyrics).mockReset()
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockReset()
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockImplementation(async (_s, id) => sheetText(id))
    vi.mocked(fetchConnect).mockImplementation((async (
      _path: string,
      options?: { method?: string; body?: AccountSheet },
    ) => {
      if (connectDown) throw new Error('down')
      if (options?.method === 'PUT') {
        const { source, id, picked } = options.body!
        reports.push({ source, id, picked })
        if (!account || picked) account = { source, id, picked }
      }
      return { sheet: account, offset: accountOffset }
    }) as never)
    fileHas(null)
  })

  it('shows the sheet another device found instead of looking for one', async () => {
    account = { source: 'lrclib.net', id: 'theirs', picked: false }
    const lyrics = await play()
    expect(lyrics.remoteId).toBe('theirs')
    expect(lyrics.lines[0]?.text).toBe('sheet theirs')
    expect(connectLyrics.autoLyrics).not.toHaveBeenCalled()
  })

  it('reports the first one found', async () => {
    found('mine')
    await play()
    expect(reports).toEqual([{ source: 'NetEase', id: 'mine', picked: false }])
  })

  it('moves a device over that already remembers another sheet', async () => {
    found('mine')
    await play()
    account = { source: 'lrclib.net', id: 'theirs', picked: false }
    const lyrics = await play()
    expect(lyrics.remoteId).toBe('theirs')
    expect(lyrics.lines[0]?.text).toBe('sheet theirs')
  })

  it('keeps the lyrics of the file, unless another sheet was picked by hand', async () => {
    fileHas('from the file')
    account = { source: 'lrclib.net', id: 'theirs', picked: false }
    expect((await play()).source).toBe(FILE_SOURCE)
    expect((await play()).source).toBe(FILE_SOURCE)
    account = { source: 'lrclib.net', id: 'theirs', picked: true }
    expect((await play()).remoteId).toBe('theirs')
  })

  it('shares a pick', async () => {
    found('mine')
    const lyrics = await play()
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    await flushPromises()
    expect(account).toEqual({ source: 'lrclib.net', id: 'better', picked: true })
  })

  it.each([true, false])('takes the correction along with the sheet (known: %s)', async (known) => {
    found('mine')
    if (known) await play()
    account = { source: 'lrclib.net', id: 'theirs', picked: true }
    accountOffset = 1.5
    const lyrics = await play()
    expect([lyrics.remoteId, lyrics.offset]).toEqual(['theirs', 1.5])
  })

  it('leaves the correction of the last lyrics behind, and finds it again', async () => {
    found('mine')
    const lyrics = await play()
    lyrics.setOffset(1.5)
    await lyrics.selectCandidate(song, 'NetEase', 'mine')
    expect(lyrics.offset).toBe(1.5)
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    expect([lyrics.offset, readStoredOffset('a')]).toEqual([0, 0])
    await lyrics.selectCandidate(song, 'NetEase', 'mine')
    expect([lyrics.offset, readStoredOffset('a')]).toEqual([1.5, 1.5])
  })

  it('keeps the correction when the picked lyrics cannot be had', async () => {
    found('mine')
    const lyrics = await play()
    writeStoredOffset('a', 1.5)
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockRejectedValue(new Error('down'))
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    expect(readStoredOffset('a')).toBe(1.5)
  })

  it('does not lose a pick made while connect was away', async () => {
    found('mine')
    const lyrics = await play()
    connectDown = true
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    await flushPromises()
    connectDown = false
    await play()
    expect(lyrics.remoteId).toBe('better')
    expect(account?.id).toBe('better')
    // Sent: from here on a later pick elsewhere counts again.
    account = { source: 'NetEase', id: 'later', picked: true }
    await play()
    expect(lyrics.remoteId).toBe('later')
  })

  it('does not ask a provider that is switched off for the sheet', async () => {
    useLyricsProvidersStore().setEnabled(['NetEase'])
    account = { source: 'lrclib.net', id: 'theirs', picked: false }
    found('mine')
    const lyrics = await play()
    expect(lyrics.remoteId).toBe('mine')
    expect(connectLyrics.getLyricsByRemoteId).not.toHaveBeenCalled()
  })

  it('still finds lyrics with the account unreachable', async () => {
    connectDown = true
    found('mine')
    expect((await play()).remoteId).toBe('mine')
  })
})
