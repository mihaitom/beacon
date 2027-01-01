// Guests read the lyrics as the host's window has them, word times included.
import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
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
