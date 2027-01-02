// Two devices that looked a song up by themselves can hold different sheets,
// timed differently (#121): the account decides which one all of them show.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { makeSong } from './fixtures'
import * as connectLyrics from '@/services/connect/lyrics'
import { fetchConnect } from '@/services/connect/http'
import {
  accountOffsetTaker,
  readStoredOffset,
  sendOffsetsNow,
  resetLyricsOffsetsForTests,
  writeStoredOffset,
} from '@/services/lyrics/lyricsOffsets'
import { readLyrics } from '@/services/lyrics/lyricsStore'
import { emitter } from '@/emitter'
import { FILE_SOURCE, clearLyricsCache, useLyricsStore } from '../lyrics'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'
import { useLyricsProvidersStore } from '../lyricsProviders'
import type { AccountSheet, SheetRef } from '@/services/lyrics/lyricsSheets'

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
let accountOffsetSheet: SheetRef | null
let reports: AccountSheet[]
let shared: { sheet: SheetRef | null; offsets: (SheetRef & { seconds: number })[] } | null
let connectDown: boolean
interface SentOffsets {
  offsets: Record<string, number>
  sheets: Record<string, SheetRef>
}
/** Each with the sheet the account had at the time: connect turns away one
 * made for another than the picked. */
let sentOffsets: [string | null, number | undefined, SheetRef | undefined][]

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

const cachedEntry = async () =>
  (await readLyrics<Parameters<ReturnType<typeof useLyricsStore>['recheckFileLyrics']>[1]>('a'))!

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
    resetLyricsOffsetsForTests()
    await clearLyricsCache()
    useAuthStore().serverType = 'subsonic'
    account = null
    accountOffset = null
    accountOffsetSheet = null
    reports = []
    shared = null
    sentOffsets = []
    connectDown = false
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(connectLyrics.autoLyrics).mockReset()
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockReset()
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockImplementation(async (_s, id) => sheetText(id))
    vi.mocked(fetchConnect).mockImplementation((async (
      path: string,
      options?: { method?: string; body?: AccountSheet & { instead_of?: SheetRef } },
    ) => {
      if (connectDown) throw new Error('down')
      if (path === '/lyrics-offsets') {
        const { offsets, sheets } = options!.body as unknown as SentOffsets
        sentOffsets.push([account?.id ?? null, offsets.a, sheets.a])
        return {}
      }
      if (options?.method === 'PUT') {
        const { source, id, picked, instead_of } = options.body!
        reports.push({ source, id, picked })
        const givesWay = !account?.picked || instead_of?.source === account.source
        if (!account || picked || (instead_of && givesWay)) account = { source, id, picked }
      }
      return { sheet: account, offset: accountOffset, offset_sheet: accountOffsetSheet, shared }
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
    expect(lyrics.offset).toBe(0)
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

  it('does not show a correction with other lyrics than it was made for', async () => {
    fileHas('from the file')
    account = { source: 'lrclib.net', id: 'theirs', picked: false }
    accountOffset = 2
    accountOffsetSheet = { source: 'lrclib.net', id: 'theirs' }
    const lyrics = await play()
    expect([lyrics.source, lyrics.offset]).toEqual([FILE_SOURCE, 0])
    expect(readStoredOffset('a')).toBe(2)
  })

  it('does not show the correction of a sheet that could not be had', async () => {
    fileHas('from the file')
    account = { source: 'lrclib.net', id: 'theirs', picked: true }
    accountOffset = 2
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockRejectedValue(new Error('down'))
    const lyrics = await play()
    expect([lyrics.source, lyrics.offset]).toEqual([FILE_SOURCE, 0])
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockResolvedValue(sheetText('theirs'))
    await play()
    expect([lyrics.source, lyrics.offset]).toEqual(['lrclib.net', 2])
  })

  it('keeps a correction for its sheet once the file has lyrics of its own', async () => {
    found('mine')
    const lyrics = await play()
    writeStoredOffset('a', 2)
    lyrics.refreshOffset()
    expect(lyrics.offset).toBe(2)
    fileHas('from the file')
    await lyrics.recheckFileLyrics(song, await cachedEntry())
    expect([lyrics.source, lyrics.offset]).toEqual([FILE_SOURCE, 0])
    expect(readStoredOffset('a', { source: 'NetEase', id: 'mine' })).toBe(2)
  })

  it('saves a correction with the lyrics it was made on', async () => {
    fileHas('from the file')
    const lyrics = await play()
    lyrics.setOffset(0.5)
    expect(readStoredOffset('a', { source: FILE_SOURCE, id: '' })).toBe(0.5)
    expect(readStoredOffset('a', { source: 'NetEase', id: 'mine' })).toBe(0)
  })

  it.each([
    ['is gone', null],
    ['names only who wrote the song', '[00:00.00]Written by Somebody'],
  ])('leaves everything as it is when the picked sheet %s', async (_, sheet) => {
    found('mine')
    const lyrics = await play()
    reports = []
    const said = vi.fn()
    emitter.on('toast', said)
    vi.mocked(connectLyrics.getLyricsByRemoteId).mockResolvedValue(sheet)
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    await flushPromises()
    emitter.off('toast', said)
    expect(lyrics.lines[0]?.text).toBe('sheet mine')
    expect([lyrics.error, lyrics.loading]).toEqual([false, false])
    expect(await cachedEntry()).toMatchObject({ remoteId: 'mine' })
    expect(reports).toEqual([])
    expect(said).toHaveBeenCalledOnce()
  })

  it('sends corrections while the account still takes them, before and after a pick', async () => {
    found('mine')
    const lyrics = await play()
    lyrics.setOffset(1.5)
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    lyrics.setOffset(0.5)
    await flushPromises()
    await sendOffsetsNow()
    expect(sentOffsets).toEqual([
      ['mine', 1.5, { source: 'NetEase', id: 'mine' }],
      ['better', 0.5, { source: 'lrclib.net', id: 'better' }],
    ])
  })

  it.each([0.5, 0])('holds a correction (%s) back until its pick got through', async (seconds) => {
    found('mine')
    const lyrics = await play()
    await sendOffsetsNow()
    connectDown = true
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    await flushPromises()
    lyrics.setOffset(0.3)
    lyrics.setOffset(seconds)
    connectDown = false
    await sendOffsetsNow()
    expect(sentOffsets).toEqual([])
    // Nor does the account's older word take it away.
    accountOffsetTaker('a')(9, { source: 'NetEase', id: 'mine' })
    expect(lyrics.offset).toBe(seconds)

    await play()
    await sendOffsetsNow()
    expect(sentOffsets).toEqual([['better', seconds, { source: 'lrclib.net', id: 'better' }]])
    accountOffsetTaker('a')(9, { source: 'lrclib.net', id: 'better' })
    expect(readStoredOffset('a')).toBe(9)
  })

  it('does not let a look at the file take back a pick made meanwhile', async () => {
    found('mine')
    const lyrics = await play()
    let answer: (lyrics: never[]) => void = () => {}
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      getLyricsBySongId: () => new Promise((resolve) => (answer = resolve)),
      getSongDetails: async () => ({}),
    } as unknown as ReturnType<ReturnType<typeof useLibraryStore>['client']>)
    const looking = lyrics.recheckFileLyrics(song, await cachedEntry())
    await lyrics.selectCandidate(song, 'lrclib.net', 'better')
    answer([])
    await looking
    expect(await cachedEntry()).toMatchObject({ remoteId: 'better', picked: true })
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

  const none = { source: 'none', id: 'none', picked: true }

  it('turns the lyrics off for good, those of the file too', async () => {
    fileHas('from the file')
    const lyrics = await play()
    lyrics.turnOff(song)
    await flushPromises()
    expect(lyrics.lines).toEqual([])
    expect(account).toEqual(none)
    await play()
    expect(lyrics.turnedOff).toBe(true)
  })

  it('shows none where another device turned them off', async () => {
    account = none
    fileHas('from the file')
    found('mine')
    const lyrics = await play()
    expect(lyrics.turnedOff).toBe(true)
    expect(lyrics.loading).toBe(false)
    expect(connectLyrics.autoLyrics).not.toHaveBeenCalled()
  })

  it('looks the song up again once they are wanted back', async () => {
    found('mine')
    const lyrics = await play()
    lyrics.turnOff(song)
    await flushPromises()
    await lyrics.turnOnAgain(song)
    await flushPromises()
    expect(lyrics.remoteId).toBe('mine')
    expect(lyrics.loading).toBe(false)
    expect(reports).toContainEqual({ ...none, picked: false })
  })

  it('leaves them off while the account cannot be told', async () => {
    const lyrics = await play()
    lyrics.turnOff(song)
    await flushPromises()
    connectDown = true
    await lyrics.turnOnAgain(song)
    expect(lyrics.turnedOff).toBe(true)
    expect(lyrics.loading).toBe(false)
  })

  it('follows another device that took it back', async () => {
    const lyrics = await play()
    lyrics.turnOff(song)
    await flushPromises()
    reports = []
    account = { ...none, picked: false }
    fileHas('from the file')
    await play()
    expect(lyrics.source).toBe(FILE_SOURCE)
    expect(reports).not.toContainEqual(none)
  })

  const theirs = { source: 'lrclib.net', id: 'theirs' }
  const picksOfOthers = () => ({ sheet: theirs, offsets: [{ ...theirs, seconds: 0.5 }] })

  it('shows what others picked with their timing, and claims neither', async () => {
    found('mine')
    shared = picksOfOthers()
    const lyrics = await play()
    expect([lyrics.remoteId, lyrics.offset, lyrics.shared]).toEqual(['theirs', 0.5, true])
    await play()
    expect(reports).toEqual([])
    expect(sentOffsets).toEqual([])
  })

  it('moves over from what was found here, and along when they change their mind', async () => {
    found('mine')
    const lyrics = await play()
    shared = picksOfOthers()
    await play()
    expect(lyrics.remoteId).toBe('theirs')
    shared = { sheet: { ...theirs, id: 'another' }, offsets: [] }
    await play()
    expect([lyrics.remoteId, lyrics.offset]).toEqual(['another', 0])
    // Nobody to ask: what is shown stays.
    shared = null
    await play()
    expect(lyrics.remoteId).toBe('another')
    account = null
    await play()
    expect(reports).toEqual([{ source: 'NetEase', id: 'mine', picked: false }])
  })

  it('keeps the lyrics in the file, moved as others did', async () => {
    fileHas('from the file')
    shared = { ...picksOfOthers(), offsets: [{ source: 'file', id: '', seconds: 0.3 }] }
    const lyrics = await play()
    expect([lyrics.source, lyrics.offset, lyrics.shared]).toEqual([FILE_SOURCE, 0.3, false])
  })

  it('leaves a pick of its own and a correction of its own alone', async () => {
    found('mine')
    const lyrics = await play()
    lyrics.setOffset(0.2)
    shared = picksOfOthers()
    await play()
    expect(lyrics.remoteId).toBe('mine')
    await lyrics.selectCandidate(song, 'NetEase', 'picked')
    await play()
    expect(lyrics.remoteId).toBe('picked')
  })

  it.each([0.7, 0])('makes them its own pick once corrected to %s', async (seconds) => {
    shared = picksOfOthers()
    const lyrics = await play()
    lyrics.setOffset(seconds)
    await flushPromises()
    expect(reports).toEqual([{ ...theirs, picked: true }])
    expect([lyrics.offset, lyrics.shared]).toEqual([seconds, false])
    await sendOffsetsNow()
    expect(sentOffsets.at(-1)).toEqual(['theirs', seconds, theirs])
    // The others' is still on offer, and no longer wanted.
    shared = { ...picksOfOthers(), offsets: [] }
    await play()
    expect([lyrics.remoteId, lyrics.offset]).toEqual(['theirs', seconds])
  })
})
