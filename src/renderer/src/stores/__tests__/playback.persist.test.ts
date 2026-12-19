import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { useAuthStore } from '../auth'
import { useConnectStore } from '../connect'
import { clearPersistedPlayback, usePlaybackStore } from '../playback'
import { getAudioEngine } from '@/services/audioEngine'
import { makeSong, makeStatus } from './fixtures'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/mediaSession', () => ({
  initMediaSession: vi.fn(),
  reassertActionHandlers: vi.fn(),
}))

const PERSIST_KEY = 'beacon.playback'
const SESSION_KEY = 'beacon.playback.session-was-playing'

function persisted(): Record<string, unknown> {
  return JSON.parse(localStorage.getItem(PERSIST_KEY) ?? '{}') as Record<string, unknown>
}

/** What the snapshot looked like when it was written — every field
 * restoreFromStorage() reads back, so a test only has to name the ones it
 * is actually about. */
function snapshot(overrides: Record<string, unknown> = {}): string {
  return JSON.stringify({
    queue: [makeSong('a'), makeSong('b')],
    originalQueue: [makeSong('a'), makeSong('b')],
    currentIndex: 1,
    radioStation: null,
    shuffle: false,
    repeatMode: 'off',
    volume: 0.5,
    localPosition: 42,
    ...overrides,
  })
}

describe('playback persistence', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    vi.restoreAllMocks()
  })

  describe('persistNow', () => {
    it('writes back everything a reload needs to pick up where it left off', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.localPosition = 42
      playback.volume = 0.5
      playback.repeatMode = 'all'
      playback.shuffle = true

      playback.persistNow()

      expect(persisted()).toMatchObject({
        currentIndex: 1,
        localPosition: 42,
        volume: 0.5,
        repeatMode: 'all',
        shuffle: true,
      })
      expect((persisted().queue as { id: string }[]).map((s) => s.id)).toEqual(['a', 'b'])
    })

    it('marks the session as playing only for sound actually coming out of this device', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true

      playback.persistNow()

      // The moment it was still running, not a flag - see RESUME_WINDOW_MS
      // in services/playback/persistence.ts.
      expect(Number(sessionStorage.getItem(SESSION_KEY))).toBeGreaterThan(Date.now() - 5000)
    })

    it('does not mark a session whose sound is coming out of a speaker elsewhere', () => {
      // isPlaying is true while casting too, but this device's own <audio>
      // element is silent — resuming it on a reload would start playing the
      // song a second time, out of the wrong speakers.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true
      useConnectStore().status = makeStatus({ targets: [{ name: 'Kitchen', type: 'sonos' }] })

      playback.persistNow()

      expect(sessionStorage.getItem(SESSION_KEY)).toBe('0')
    })

    it('carries on when storage refuses the write', () => {
      // A full or unavailable localStorage costs resume-on-reload, nothing
      // more — it must not break the playback that is otherwise running.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
        throw new Error('QuotaExceededError')
      })

      expect(() => playback.persistNow()).not.toThrow()
    })
  })

  describe('restoreFromStorage', () => {
    it('puts the last session back into state without starting any playback', () => {
      localStorage.setItem(PERSIST_KEY, snapshot())
      const playback = usePlaybackStore()

      playback.restoreFromStorage()

      expect(playback.queue.map((s) => s.id)).toEqual(['a', 'b'])
      expect(playback.currentIndex).toBe(1)
      expect(playback.localPosition).toBe(42)
      expect(playback.volume).toBe(0.5)
      expect(playback.isPlaying).toBe(false)
    })

    /** A live stream has no position to come back to — resumeLocalPlayback()
     * reconnects at the edge and the counter starts from zero, so the
     * stored number is only ever how long the *previous* session listened.
     * Restored, it showed up as this session's listening time on a station
     * that had not been started at all. Reported live 2026-09-05. */
    it('does not carry a radio elapsed across a restart', () => {
      localStorage.setItem(
        PERSIST_KEY,
        snapshot({
          radioStation: {
            id: 'r1',
            name: 'Chill FM',
            streamUrl: 'https://stream.example/chill',
            homePageUrl: null,
          },
          localPosition: 243,
        }),
      )
      const playback = usePlaybackStore()

      playback.restoreFromStorage()

      // The station itself is restored — that is what the player bar shows
      // and what pressing play starts.
      expect(playback.radioStation?.name).toBe('Chill FM')
      expect(playback.localPosition).toBe(0)
    })

    it('starts empty when there is nothing stored', () => {
      const playback = usePlaybackStore()

      playback.restoreFromStorage()

      expect(playback.queue).toEqual([])
      expect(playback.currentIndex).toBe(-1)
    })

    it('starts empty rather than throwing on a snapshot it cannot read', () => {
      localStorage.setItem(PERSIST_KEY, '{not json')
      const playback = usePlaybackStore()

      expect(() => playback.restoreFromStorage()).not.toThrow()
      expect(playback.queue).toEqual([])
    })
  })

  describe('once init() has run', () => {
    function startApp(): ReturnType<typeof usePlaybackStore> {
      vi.mocked(getAudioEngine).mockReturnValue({
        setVolume: vi.fn(),
        setEqualizer: vi.fn(),
      } as unknown as ReturnType<typeof getAudioEngine>)
      const playback = usePlaybackStore()
      playback.init()
      return playback
    }

    it('saves a change on its own, so a reload finds the latest queue', async () => {
      vi.useFakeTimers()
      try {
        useAuthStore().authenticated = true
        const playback = startApp()

        playback.setQueue([makeSong('a'), makeSong('b')], 1)
        await nextTick()
        vi.advanceTimersByTime(1000)

        expect((persisted().queue as { id: string }[]).map((s) => s.id)).toEqual(['a', 'b'])
        expect(persisted().currentIndex).toBe(1)
      } finally {
        vi.useRealTimers()
      }
    })

    it('leaves the snapshot of an account alone while signing in to it', async () => {
      // restore() names the account a while before it is signed in. The
      // store still holds its empty boot state then, and saved into that
      // account's snapshot it was what reloadAccountScoped() read back:
      // queue, volume and ReplayGain gone on every start.
      vi.useFakeTimers()
      try {
        const scopedKey = 'beacon.playback::subsonic|https://music.example|me'
        localStorage.setItem(scopedKey, snapshot())
        const playback = startApp()
        const auth = useAuthStore()
        auth.serverType = 'subsonic'
        auth.serverUrl = 'https://music.example'
        auth.username = 'me'

        playback.bufferedPosition = 12
        await nextTick()
        vi.advanceTimersByTime(1000)
        auth.authenticated = true
        playback.reloadAccountScoped()

        expect(playback.queue.map((s) => s.id)).toEqual(['a', 'b'])
        expect(playback.volume).toBe(0.5)
      } finally {
        vi.useRealTimers()
      }
    })
  })

  describe('clearPersistedPlayback', () => {
    it('drops the snapshot, so the next account does not inherit the previous queue', () => {
      // Those stream URLs would not even be valid for a different account.
      localStorage.setItem(PERSIST_KEY, snapshot())

      clearPersistedPlayback()

      expect(localStorage.getItem(PERSIST_KEY)).toBeNull()
    })

    it('says nothing when there is no storage to clean up', () => {
      vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
        throw new Error('unavailable')
      })

      expect(() => clearPersistedPlayback()).not.toThrow()
    })
  })
})
