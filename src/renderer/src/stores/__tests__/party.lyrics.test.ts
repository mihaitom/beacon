// Guests read the lyrics as the host's window has them, word times included.
import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { pushPartyLyrics } from '@/services/party/http'
import { makeSong } from './fixtures'
import { useLyricsStore } from '../lyrics'
import { usePartyStore } from '../party'
import { usePlaybackStore } from '../playback'

// Without the original: loading it here brings in the party store, which then
// gets the real functions.
vi.mock('@/services/party/http', () => ({
  pushPartyLyrics: vi.fn().mockRejectedValue(new Error('nobody there')),
}))

beforeEach(() => setActivePinia(createPinia()))

it('sends the lyrics again once their words are timed', () => {
  usePlaybackStore().setQueue([makeSong('a')], 0)
  const lyrics = useLyricsStore()
  lyrics.$patch({ songId: 'a', synced: true, lines: [{ time: 1, text: 'oh no' }] })
  const party = usePartyStore()
  party.shareLyrics()
  party.shareLyrics()
  expect(pushPartyLyrics).toHaveBeenCalledTimes(1)
  const words = [
    { from: 0, time: 1 },
    { from: 3, time: 2 },
  ]
  lyrics.lines = [{ time: 1, text: 'oh no', words }]
  party.shareLyrics()
  expect(vi.mocked(pushPartyLyrics).mock.lastCall![0].lines[0]!.words).toEqual(words)
})

it('tells guests of lyrics only once connect has them', async () => {
  usePlaybackStore().setQueue([makeSong('a')], 0)
  const lyrics = useLyricsStore()
  lyrics.$patch({ songId: 'a', synced: true, lines: [{ time: 1, text: 'oh no' }] })
  const party = usePartyStore()
  party.shareLyrics()
  await flushPromises()
  expect(party.sharedLyricsKey()).toBeNull()

  let arrived: () => void = () => {}
  vi.mocked(pushPartyLyrics).mockReturnValueOnce(
    new Promise((resolve) => (arrived = () => resolve(undefined as never))),
  )
  party.shareLyrics()
  expect(party.sharedLyricsKey()).toBeNull()
  arrived()
  await flushPromises()
  const key = party.sharedLyricsKey()
  expect(key).toBe(party.lyricsKey())

  // The old ones stay until the next are there.
  lyrics.offset = 1
  party.shareLyrics()
  await flushPromises()
  expect(party.sharedLyricsKey()).toBe(key)
  usePlaybackStore().setQueue([makeSong('b')], 0)
  expect(party.sharedLyricsKey()).toBeNull()
})

it('tells guests that the lyrics were turned off', () => {
  vi.mocked(pushPartyLyrics).mockClear()
  usePlaybackStore().setQueue([makeSong('a')], 0)
  const lyrics = useLyricsStore()
  const party = usePartyStore()
  lyrics.$patch({ songId: 'a', source: null, lines: [] })
  party.shareLyrics()
  expect(pushPartyLyrics).not.toHaveBeenCalled()
  lyrics.$patch({ source: 'none', remoteId: 'none' })
  party.shareLyrics()
  expect(vi.mocked(pushPartyLyrics).mock.lastCall![0].lines).toEqual([])
})
