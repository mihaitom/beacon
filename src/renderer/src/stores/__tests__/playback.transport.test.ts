import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { useRadioSettingsStore } from '../radioSettings'
import { useEqualizerStore } from '../equalizer'
import { useDeviceFormatsStore } from '../deviceFormats'
import { EQ_PRESETS, toBands } from '@/services/equalizer'
import { getAudioEngine } from '@/services/audioEngine'
import * as connectPlayback from '@/services/connect/playback'
import { ConnectApiError } from '@/services/connect/http'
import * as radioMetadata from '@/services/connect/radioMetadata'
import * as radioBrowser from '@/services/connect/radioBrowser'
import { rememberRadioBrowserStation } from '@/services/radioBrowserLinks'
import { resolveRadioStreamUrl } from '@/services/connect/radio'
import type { PlayResponse } from '@/services/connect/types'
import type { SubsonicClient } from '@/services/subsonic/client'
import { makeSong, makeStatus } from './fixtures'
import { useRadioMetadataStore } from '../radioMetadata'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/radioBrowser', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/connect/radioBrowser')>()
  return { ...actual, registerRadioBrowserClick: vi.fn() }
})

vi.mock('@/services/connect/radioMetadata', () => ({
  startRadioMetadataWatch: vi.fn(),
  stopRadioMetadataWatch: vi.fn(),
  fetchRadioMetadata: vi.fn().mockResolvedValue(null),
  fetchRadioTitleHistory: vi.fn().mockResolvedValue([]),
  RADIO_TITLE_PAGE_SIZE: 200,
}))

// Only resolveRadioStreamUrl is used from here; the rest of the module
// (radioFaviconRequest) stays real, same pattern as connect/playback below.
vi.mock('@/services/connect/radio', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/connect/radio')>()
  return { ...actual, resolveRadioStreamUrl: vi.fn() }
})

// Everything the transport actions dispatch to a cast session. The rest of
// the module stays real so useConnectStore()'s own imports keep working —
// same pattern as playback.clear-queue.test.ts.
vi.mock('@/services/connect/playback', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/connect/playback')>()
  return {
    ...actual,
    play: vi.fn(),
    pause: vi.fn(),
    resume: vi.fn(),
    seek: vi.fn(),
    stop: vi.fn(),
    playUrl: vi.fn(),
    updateQueue: vi.fn(),
  }
})

/** The shared <audio> wrapper, stubbed down to what the store actually
 * drives — see services/__tests__/audioEngine.test.ts for the engine's own
 * behaviour. */
function fakeEngine(): {
  play: ReturnType<typeof vi.fn>
  playFrom: ReturnType<typeof vi.fn>
  loadFrom: ReturnType<typeof vi.fn>
  playLive: ReturnType<typeof vi.fn>
  load: ReturnType<typeof vi.fn>
  pause: ReturnType<typeof vi.fn>
  resume: ReturnType<typeof vi.fn>
  stop: ReturnType<typeof vi.fn>
  seek: ReturnType<typeof vi.fn>
  setVolume: ReturnType<typeof vi.fn>
  setReplayGain: ReturnType<typeof vi.fn>
  setEqualizer: ReturnType<typeof vi.fn>
  hasEnded: boolean
  failed: boolean
  isPaused: boolean
} {
  return {
    play: vi.fn(),
    playFrom: vi.fn(),
    loadFrom: vi.fn(),
    playLive: vi.fn(),
    load: vi.fn(),
    pause: vi.fn(),
    resume: vi.fn(),
    stop: vi.fn(),
    seek: vi.fn(),
    setVolume: vi.fn(),
    setReplayGain: vi.fn(),
    setEqualizer: vi.fn(),
    hasEnded: false,
    failed: false,
    isPaused: true,
  }
}

let engine: ReturnType<typeof fakeEngine>

/** Casting is decided by the connect store reporting at least one target
 * (see its isActive getter), so this is all it takes to put the store on
 * the cast side of every branch below. */
function castTo(overrides: Parameters<typeof makeStatus>[0] = {}): void {
  useConnectStore().status = makeStatus({
    targets: [{ name: 'Living Room', type: 'sonos' }],
    ...overrides,
  })
}

function stubLibraryClient(): { streamUrl: ReturnType<typeof vi.fn> } {
  const client = {
    streamUrl: vi.fn((id: string) => `https://server.example/stream/${id}`),
    scrobble: vi.fn().mockResolvedValue(undefined),
  }
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue(client as unknown as SubsonicClient)
  return client
}

/** The two arguments playLive() is handed for `streamUrl` in the default
 * (relayed) mode: Beacon's own relay URL with the station's own inside it,
 * and the option that follows from the same decision (see
 * startLocalRadio()). Spread into toHaveBeenCalledWith. Both are pinned in
 * full where they are the subject, in playback.transport.test.ts — here the
 * only question is which station is playing.
 */
function playingStation(streamUrl: string): [unknown, unknown] {
  return [expect.stringContaining(encodeURIComponent(streamUrl)), { holdsConnection: true }]
}

describe('playback transport', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    engine = fakeEngine()
    vi.mocked(getAudioEngine).mockReturnValue(
      engine as unknown as ReturnType<typeof getAudioEngine>,
    )
    vi.mocked(connectPlayback.play).mockResolvedValue({ status: 'playing' })
    vi.mocked(connectPlayback.pause).mockResolvedValue(undefined)
    vi.mocked(connectPlayback.resume).mockResolvedValue(undefined)
    vi.mocked(connectPlayback.seek).mockResolvedValue(undefined)
    vi.mocked(connectPlayback.stop).mockResolvedValue(undefined)
    vi.mocked(connectPlayback.playUrl).mockResolvedValue({ status: 'playing' })
    vi.mocked(connectPlayback.updateQueue).mockResolvedValue({ status: 'ok' })
    // Pass-through by default — the overwhelmingly common case, and what
    // the real thing does for any URL that isn't a playlist file.
    vi.mocked(resolveRadioStreamUrl).mockImplementation(async (url) => url)
  })

  describe('nextIndex', () => {
    it('walks the queue in both directions', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 1)

      expect(playback.nextIndex(1)).toBe(2)
      expect(playback.nextIndex(-1)).toBe(0)
    })

    it('reports nowhere to go at either end of a non-repeating queue', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      expect(playback.nextIndex(1)).toBeNull()

      playback.currentIndex = 0
      expect(playback.nextIndex(-1)).toBeNull()
    })

    it('wraps around both ends under repeat-all', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.repeatMode = 'all'

      expect(playback.nextIndex(1)).toBe(0)

      playback.currentIndex = 0
      expect(playback.nextIndex(-1)).toBe(1)
    })

    it('leaves currentIndex untouched — committing it is switchToIndex()s job', () => {
      // It used to move here, which let the UI jump to a song a failed
      // dispatch never actually started.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)

      playback.nextIndex(1)

      expect(playback.currentIndex).toBe(0)
    })
  })

  describe('togglePlay, playing locally', () => {
    it('pauses the element and says so right away', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true

      await playback.togglePlay()

      expect(engine.pause).toHaveBeenCalledOnce()
      expect(playback.isPlaying).toBe(false)
    })

    it('resumes the loaded element rather than re-fetching the song', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = false

      await playback.togglePlay()

      expect(engine.resume).toHaveBeenCalledOnce()
      expect(engine.play).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(true)
    })

    it('stops a playing station instead of pausing it, so nothing goes on fetching it', async () => {
      // A paused element keeps its connection open, and the station's
      // server (or connect's relay) goes on streaming to it.
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      playback.isPlaying = true
      vi.mocked(radioMetadata.stopRadioMetadataWatch).mockClear()

      await playback.togglePlay()

      expect(engine.stop).toHaveBeenCalled()
      expect(engine.pause).not.toHaveBeenCalled()
      expect(radioMetadata.stopRadioMetadataWatch).toHaveBeenCalledOnce()
      expect(playback.isPlaying).toBe(false)
      expect(playback.radioStation?.id).toBe('r1')
    })

    it('starts radio via play(), not resume(), when nothing was loaded yet', async () => {
      // Regression: resumeLocalPlayback() deliberately never loads radio
      // into the engine after a plain app restart (not a reload of an
      // already-playing session) — there's no position to preload a live
      // stream to. A bare engine.resume() then had no src to resume at
      // all and silently did nothing, reported live 2026-09-02 as "could
      // not start local playback" after a reload.
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      playback.isPlaying = false

      await playback.togglePlay()

      expect(engine.resume).not.toHaveBeenCalled()
      expect(engine.playLive).toHaveBeenCalledWith(
        ...playingStation('https://stream.example/chill'),
      )
      expect(playback.isPlaying).toBe(true)
    })

    it('restarts a track that already played to the end, which resume() cannot', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = false
      engine.hasEnded = true

      await playback.togglePlay()

      expect(engine.resume).not.toHaveBeenCalled()
      expect(engine.play).toHaveBeenCalledWith('https://server.example/stream/a', 0, 1)
      expect(playback.isPlaying).toBe(true)
    })

    it('reloads a track whose connection was lost, from where it stood', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = false
      playback.localPosition = 30
      engine.failed = true

      await playback.togglePlay()

      expect(engine.resume).not.toHaveBeenCalled()
      expect(engine.play).toHaveBeenCalledWith('https://server.example/stream/a', 30, 1)
      expect(playback.isPlaying).toBe(true)
    })
  })

  describe('togglePlay, casting', () => {
    it('waits for the device instead of claiming the new state itself', async () => {
      // isPlaying is left to the next SSE status tick here — the device is
      // the authority on whether it actually paused.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true
      castTo()

      await playback.togglePlay()

      expect(connectPlayback.pause).toHaveBeenCalledOnce()
      expect(playback.isPlaying).toBe(true)
    })

    it('resumes a paused session', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = false
      castTo({ paused: true })

      await playback.togglePlay()

      expect(connectPlayback.resume).toHaveBeenCalledOnce()
    })

    it('records a pause the speaker refused, so the device picker can say why', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true
      castTo()
      vi.mocked(connectPlayback.pause).mockRejectedValue(
        new ConnectApiError('delivery_failed', {
          error: 'delivery_failed',
          reason: 'unreachable',
          device: 'Living Room',
          detail: 'no route',
        }),
      )

      await expect(playback.togglePlay()).rejects.toThrow()

      expect(useConnectStore().errors.message).not.toBeNull()
      expect(useConnectStore().errors.detail).toBe('no route')
    })

    it('starts a song on the speakers with its gain and the mode it came from', async () => {
      // The mode is for every song after this one, which connect starts by
      // itself and works the gain out for.
      const playback = usePlaybackStore()
      stubLibraryClient()
      castTo()
      playback.setReplayGainMode('album')
      playback.setQueue([makeSong('a', { replayGain: { albumGain: -6 } })], 0)

      await playback.startCurrent()

      expect(connectPlayback.play).toHaveBeenCalledWith(
        'a',
        expect.objectContaining({
          gain: playback.replayGainMultiplier,
          replayGain: { mode: 'album', preamp: 0 },
        }),
      )
    })

    it("starts a song on the speakers with each one's equalizer", async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      castTo()
      useEqualizerStore().setSpeakers({
        'sonos:Kitchen': { enabled: true, gains: [...EQ_PRESETS.treble] },
      })
      playback.setQueue([makeSong('a')], 0)

      await playback.startCurrent()

      expect(connectPlayback.play).toHaveBeenCalledWith(
        'a',
        expect.objectContaining({
          equalizers: {
            'sonos:Kitchen': toBands({ enabled: true, gains: [...EQ_PRESETS.treble] }),
          },
        }),
      )
    })

    it('starts a song with the format picked for each speaker', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      castTo()
      useDeviceFormatsStore().set({ type: 'sonos', name: 'Living Room' }, ['mp3'])
      playback.setQueue([makeSong('a')], 0)

      await playback.startCurrent()

      expect(connectPlayback.play).toHaveBeenCalledWith(
        'a',
        expect.objectContaining({ deviceFormats: { 'sonos:Living Room': ['mp3'] } }),
      )
    })

    it('restarts a session whose stream already ran out, which resume() cannot', async () => {
      // The backend-side twin of the ended-<audio> case: a bare resume
      // leaves the position frozen, so the visualizer and lyrics feeds get
      // nothing to work from either.
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = false
      castTo({ ended: true })

      await playback.togglePlay()

      expect(connectPlayback.resume).not.toHaveBeenCalled()
      expect(connectPlayback.play).toHaveBeenCalledWith('a', expect.anything())
    })

    it('ignores a second press while the first is still in flight', async () => {
      // Observed live as two /pause calls 66ms apart with no /resume
      // between: isPlaying only moves on the next status tick, so an
      // unguarded second press reads the same stale value and repeats the
      // same command — each one forcing a real device reconnect.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true
      castTo()
      let releaseFirstPause = (): void => {}
      vi.mocked(connectPlayback.pause).mockReturnValue(
        new Promise<void>((resolve) => {
          releaseFirstPause = resolve
        }),
      )

      const first = playback.togglePlay()
      await playback.togglePlay()

      expect(connectPlayback.pause).toHaveBeenCalledOnce()

      releaseFirstPause()
      await first
    })
  })

  describe('switchToIndex', () => {
    it('keeps the new song once the dispatch actually succeeded', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)

      await playback.switchToIndex(1)

      expect(playback.currentIndex).toBe(1)
      expect(playback.isPlaying).toBe(true)
      expect(engine.play).toHaveBeenCalledWith('https://server.example/stream/b', 0, 1)
    })

    it('rolls back to the song that is still playing when the dispatch fails', async () => {
      // Otherwise the UI keeps showing "now playing" for a song the cast
      // target never started, while it is audibly still on the old one.
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      castTo()
      vi.mocked(connectPlayback.play).mockRejectedValue(new Error('device unreachable'))
      vi.spyOn(console, 'error').mockImplementation(() => {})

      await playback.switchToIndex(1)

      expect(playback.currentIndex).toBe(0)
      expect(playback.isPlaying).toBe(false)
    })

    it('rolls back just the same when another client won the dispatch', async () => {
      // 'superseded' means nothing started here either — whichever client
      // actually won reports the truth on the next status tick.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      castTo()
      vi.mocked(connectPlayback.play).mockResolvedValue({ status: 'superseded' })

      await playback.switchToIndex(1)

      expect(playback.currentIndex).toBe(0)
    })

    it('stays paused when the transport buttons move through a paused queue', async () => {
      // startCurrent() has no "load paused" mode, so navigating while
      // paused has to pause again afterwards rather than silently starting
      // playback the user deliberately stopped.
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      playback.isPlaying = false

      await playback.switchToIndex(1, true)

      expect(playback.currentIndex).toBe(1)
      expect(engine.pause).toHaveBeenCalledOnce()
      expect(playback.isPlaying).toBe(false)
    })

    it('plays right away when a song is picked out of the queue by hand', async () => {
      // playAtIndex() deliberately doesn't preserve the pause: clicking a
      // song reads as "play this now", not "load this".
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      playback.isPlaying = false

      await playback.playAtIndex(1)

      expect(playback.currentIndex).toBe(1)
      expect(engine.pause).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(true)
    })

    it('ignores an index outside the queue', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)

      await playback.playAtIndex(5)
      await playback.playAtIndex(-1)

      expect(playback.currentIndex).toBe(0)
      expect(engine.play).not.toHaveBeenCalled()
    })
  })

  describe('playNext / playPrevious', () => {
    it('stops at the end of a queue with nothing left to play', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.isPlaying = true

      await playback.playNext()

      expect(playback.currentIndex).toBe(1)
      expect(playback.isPlaying).toBe(false)
    })

    it('skips past the current song even with repeat-one on', async () => {
      // Repeat-one only replays a song that ended by itself — a press of
      // Next is an explicit "done with this one", as in every other player.
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      playback.repeatMode = 'one'

      await playback.playNext()

      expect(playback.currentIndex).toBe(1)
    })

    it('has no queue to advance while a radio station is playing', async () => {
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      await playback.playNext()
      await playback.playPrevious()

      expect(engine.play).not.toHaveBeenCalled()
    })

    it('restarts the current song once you are a few seconds into it', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.localPosition = 10

      await playback.playPrevious()

      expect(playback.currentIndex).toBe(1)
      expect(engine.play).toHaveBeenCalledWith('https://server.example/stream/b', 0, 1)
    })

    it('goes back a song when pressed early on, not just in the first second', async () => {
      // Reacting to a track change takes a moment; the window has to be
      // wide enough that the correction lands on the song you meant.
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.localPosition = 4

      await playback.playPrevious()

      expect(playback.currentIndex).toBe(0)
    })

    it('restarts the first song rather than doing nothing at the top of a queue', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      playback.localPosition = 1

      await playback.playPrevious()

      expect(playback.currentIndex).toBe(0)
      expect(engine.play).toHaveBeenCalledOnce()
    })
  })

  describe('advanceOnSongEnd', () => {
    it('replays the same song under repeat-one', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      playback.repeatMode = 'one'

      await playback.advanceOnSongEnd()

      expect(playback.currentIndex).toBe(0)
      expect(engine.play).toHaveBeenCalledWith('https://server.example/stream/a', 0, 1)
    })

    it('moves on to the next song otherwise', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)

      await playback.advanceOnSongEnd()

      expect(playback.currentIndex).toBe(1)
    })

    it('keeps a cast playing when repeat-one replays the song', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      playback.repeatMode = 'one'
      playback.isPlaying = false
      castTo({ ended: true })

      await playback.advanceOnSongEnd()

      expect(playback.currentIndex).toBe(0)
      expect(connectPlayback.play).toHaveBeenCalledWith('a', expect.anything())
      expect(connectPlayback.pause).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(true)
    })

    it('keeps a cast playing when repeat-all wraps to the start', async () => {
      // connect leaves the wrap to the app and reports the queue as ended,
      // which already reads as "not playing" by the time this runs - that
      // must not count as a pause the user asked for (#107).
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.repeatMode = 'all'
      playback.isPlaying = false
      castTo({ ended: true })

      await playback.advanceOnSongEnd()

      expect(playback.currentIndex).toBe(0)
      expect(connectPlayback.play).toHaveBeenCalledWith('a', expect.anything())
      expect(connectPlayback.pause).not.toHaveBeenCalled()
    })

    it('lets a radio stream end without touching the queue', async () => {
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      await playback.advanceOnSongEnd()

      expect(engine.play).not.toHaveBeenCalled()
    })
  })

  describe('seek', () => {
    it('moves the local element and the position shown for it', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)

      await playback.seek(42)

      expect(engine.seek).toHaveBeenCalledWith(42)
      expect(playback.localPosition).toBe(42)
    })

    it('sends the seek to the device it is casting to', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      castTo()

      await playback.seek(42)

      expect(connectPlayback.seek).toHaveBeenCalledWith(42)
      expect(engine.seek).not.toHaveBeenCalled()
      expect(playback.localPosition).toBe(42)
    })
  })

  describe('stop', () => {
    it('stops the local element and forgets the position', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true
      playback.localPosition = 30

      await playback.stop()

      expect(engine.stop).toHaveBeenCalledOnce()
      expect(playback.isPlaying).toBe(false)
      expect(playback.localPosition).toBe(0)
    })

    it('stops the cast session instead while casting', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true
      castTo()

      await playback.stop()

      expect(connectPlayback.stop).toHaveBeenCalledOnce()
      expect(engine.stop).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(false)
    })

    it('clears a stale buffering flag along with everything else', async () => {
      // Same reasoning as prepareLocalPlayback()'s identical reset —
      // nothing is casting any more to still be filling a startup buffer.
      const playback = usePlaybackStore()
      playback.radioBuffering = true

      await playback.stop()

      expect(playback.radioBuffering).toBe(false)
    })

    it('stops the radio-metadata watch when stopping local radio playback', async () => {
      const playback = usePlaybackStore()
      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      await playback.stop()

      expect(radioMetadata.stopRadioMetadataWatch).toHaveBeenCalledOnce()
      expect(useRadioMetadataStore().nowPlaying).toBeNull()
    })

    it("leaves the radio-metadata watch to the backend's own /stop while casting", async () => {
      const playback = usePlaybackStore()
      castTo()
      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })
      vi.mocked(radioMetadata.stopRadioMetadataWatch).mockClear()

      await playback.stop()

      // /play-url already started it server-side (see routes/playback.py) —
      // connectPlayback.stop() (mocked above) is what tells the backend's
      // own /stop to tear it back down, not a second call from here.
      expect(radioMetadata.stopRadioMetadataWatch).not.toHaveBeenCalled()
    })

    it('does not call stopRadioMetadataWatch when no radio was playing', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)

      await playback.stop()

      expect(radioMetadata.stopRadioMetadataWatch).not.toHaveBeenCalled()
    })
  })

  describe('radio', () => {
    // The one switch that decides where a station's bytes come from, for
    // this device's own player as much as for a speaker (see
    // startLocalRadio()). What follows from it is not only the URL: direct
    // mode needs a second connection of its own to read the now-playing
    // tag, relayed mode gets it out of the fetch the relay already holds.
    describe('where the audio comes from', () => {
      const station = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      it('routes a station through Beacon by default', async () => {
        const playback = usePlaybackStore()

        await playback.playRadioStation(station)

        expect(engine.playLive).toHaveBeenCalledWith(
          expect.stringContaining('/stream/radio-local?url=https%3A%2F%2Fstream.example%2Fchill'),
          // The relay keeps fetching the station whether or not this
          // device can be reached, and queues what it misses — so a gap is
          // something to wait through, not to reconnect out of.
          { holdsConnection: true },
        )
        expect(radioMetadata.startRadioMetadataWatch).not.toHaveBeenCalled()
      })

      it('fetches the station itself, and its titles separately, in direct mode', async () => {
        const playback = usePlaybackStore()
        useRadioSettingsStore().castDirectly = true

        await playback.playRadioStation(station)

        // No second argument: a station's own server holds nothing for
        // anyone, so a gap here is a dropped connection to reconnect.
        expect(engine.playLive).toHaveBeenCalledWith('https://stream.example/chill')
        expect(radioMetadata.startRadioMetadataWatch).toHaveBeenCalledWith(
          'https://stream.example/chill',
        )
      })
    })

    it('keeps the queue it interrupts, and plays the stream over it', async () => {
      const playback = usePlaybackStore()
      const songs = [makeSong('a'), makeSong('b')]
      playback.setQueue(songs, 1)
      const station = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      await playback.playRadioStation(station)

      // A station interrupts the queue rather than replacing it — it is
      // still there, at the same position, to pick back up afterwards.
      expect(playback.queue.map((t) => t.id)).toEqual(['a', 'b'])
      expect(playback.currentIndex).toBe(1)
      // ...while the station, not the queue's own entry, is what counts as
      // playing for as long as it runs.
      expect(playback.currentSong).toBeNull()
      expect(playback.queuedSong?.id).toBe('b')
      expect(playback.radioStation).toEqual(station)
      expect(engine.playLive).toHaveBeenCalledWith(
        ...playingStation('https://stream.example/chill'),
      )
      expect(playback.isPlaying).toBe(true)
      // No separate now-playing watch: relayed is the default, and the
      // relay reads the station's ICY tag out of the fetch it already
      // holds (see startLocalRadio()). Direct mode is what still needs one
      // — covered by its own test.
      expect(radioMetadata.startRadioMetadataWatch).not.toHaveBeenCalled()
    })

    // Regression test, reported live 2026-09-06 while casting: clicking a
    // station showed it in the player bar, then the *previous* station
    // replaced it, then the new one came back about two seconds later. The
    // status ticks arriving while /play-url is still in flight still name
    // the old station, and reconcileFromStatus() reads those as another
    // client in this shared session having switched - so it switches back.
    // Each flip also resets the now-playing tag and the title log, which is
    // what made a station look like it never reported anything.
    it('casts a station with the format picked for each speaker', async () => {
      const playback = usePlaybackStore()
      castTo()
      useDeviceFormatsStore().set({ type: 'sonos', name: 'Living Room' }, ['mp3'])

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(connectPlayback.playUrl).toHaveBeenCalledWith(
        expect.any(String),
        'Chill FM',
        expect.objectContaining({ deviceFormats: { 'sonos:Living Room': ['mp3'] } }),
      )
    })

    it('ignores a status tick still naming the previous station while its own dispatch is in flight', async () => {
      const playback = usePlaybackStore()
      castTo()
      let releaseDispatch: () => void = () => {}
      vi.mocked(connectPlayback.playUrl).mockImplementation(
        () =>
          new Promise((resolve) => {
            releaseDispatch = () => resolve({ status: 'playing' } as PlayResponse)
          }),
      )
      playback.radioStation = {
        id: 'r0',
        name: 'Old FM',
        streamUrl: 'https://stream.example/old',
        homePageUrl: null,
      }

      const dispatch = playback.playRadioStation({
        id: 'r1',
        name: 'New FM',
        streamUrl: 'https://stream.example/new',
        homePageUrl: null,
      })
      await flushPromises()
      useRadioMetadataStore().nowPlaying = 'Fun. - We Are Young'

      // The tick that used to undo the switch.
      await playback.reconcileFromStatus(
        makeStatus({ radio: { title: 'Old FM', url: 'https://stream.example/old' } }),
      )

      expect(playback.radioStation?.streamUrl).toBe('https://stream.example/new')
      expect(useRadioMetadataStore().nowPlaying).toBe('Fun. - We Are Young')

      releaseDispatch()
      await dispatch

      // ...and once the dispatch has landed, a tick naming a genuinely
      // different station is adopted again as it always was.
      await playback.reconcileFromStatus(
        makeStatus({ radio: { title: 'Third FM', url: 'https://stream.example/third' } }),
      )
      expect(playback.radioStation?.streamUrl).toBe('https://stream.example/third')
    })

    // The same race arrived at from a *track* rather than another station,
    // which is the far more common way into radio and went unguarded: the
    // ticks in flight while /play-url runs still carry the song the station
    // is replacing, so reconcileFromStatus() took its song branch and
    // leaveRadio()'d the station the listener could already see. Reported
    // live as the station appearing, the track coming back, and the station
    // returning several seconds later.
    it('ignores a status tick still naming the previous track while its own dispatch is in flight', async () => {
      const playback = usePlaybackStore()
      const song = makeSong('a')
      castTo()
      playback.setQueue([song], 0)
      playback.duration = 180
      let releaseDispatch: () => void = () => {}
      vi.mocked(connectPlayback.playUrl).mockImplementation(
        () =>
          new Promise((resolve) => {
            releaseDispatch = () => resolve({ status: 'playing' } as PlayResponse)
          }),
      )

      const dispatch = playback.playRadioStation({
        id: 'r1',
        name: 'New FM',
        streamUrl: 'https://stream.example/new',
        homePageUrl: null,
      })
      await flushPromises()

      // The tick that used to undo the switch.
      await playback.reconcileFromStatus(
        makeStatus({
          current_song: {
            id: 'a',
            artist: '',
            album: '',
            cover_art_url: null,
            duration: 180,
            title: 'Song a',
          },
          queue: ['a'],
          original_queue: ['a'],
          current_song_index: 0,
        }),
      )

      expect(playback.radioStation?.streamUrl).toBe('https://stream.example/new')

      releaseDispatch()
      await dispatch

      // ...and once the dispatch has landed, a tick genuinely reporting a
      // song again ends the station as it always did.
      await playback.reconcileFromStatus(
        makeStatus({
          current_song: {
            id: 'a',
            artist: '',
            album: '',
            cover_art_url: null,
            duration: 180,
            title: 'Song a',
          },
          queue: ['a'],
          original_queue: ['a'],
          current_song_index: 0,
        }),
      )
      expect(playback.radioStation).toBeNull()
    })

    // The other half of the same stale tick: it carries the old track's
    // length and elapsed, which a station has neither of, so the "Live ·
    // {elapsed}" readout started wherever the track had got to.
    it("does not take the outgoing track's position onto the station it is replacing", async () => {
      const playback = usePlaybackStore()
      castTo()
      playback.setQueue([makeSong('a')], 0)
      playback.init()
      let releaseDispatch: () => void = () => {}
      vi.mocked(connectPlayback.playUrl).mockImplementation(
        () =>
          new Promise((resolve) => {
            releaseDispatch = () => resolve({ status: 'playing' } as PlayResponse)
          }),
      )

      const dispatch = playback.playRadioStation({
        id: 'r1',
        name: 'New FM',
        streamUrl: 'https://stream.example/new',
        homePageUrl: null,
      })
      await flushPromises()

      castTo({
        current_song: {
          id: 'a',
          artist: '',
          album: '',
          cover_art_url: null,
          duration: 180,
          title: 'Song a',
        },
        elapsed: 97,
        streaming: true,
      })
      await flushPromises()

      expect(playback.localPosition).toBe(0)
      expect(playback.duration).toBe(0)

      releaseDispatch()
      await dispatch
    })

    // Regression test: status.current_song is always null for radio, so
    // nothing else ever clears whatever `duration` held from the last
    // track played, and positionTracker.extrapolate() then clamps every
    // 200ms tick to that stale number instead of leaving live elapsed
    // unclamped — the seek bar's "Live · {time}" label sticking on the
    // previous track's duration. Reported live 2026-09-02.
    // Both halves of what a new station does to the radio-metadata store,
    // which is a different store and therefore the kind of call a refactor
    // can drop without anything else noticing.
    it("drops the previous station's log and tag rather than showing them under the new name", async () => {
      const playback = usePlaybackStore()
      const radioMeta = useRadioMetadataStore()
      radioMeta.nowPlaying = 'Old Artist - Old Track'
      radioMeta.titleLog = [{ title: 'Old Artist - Old Track', at: 1000 }]
      radioMeta.codec = 'AAC'

      await playback.playRadioStation({
        id: 'r2',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(radioMeta.nowPlaying).toBeNull()
      expect(radioMeta.titleLog).toEqual([])
      expect(radioMeta.codec).toBeNull()
    })

    // Without this the log waits out a whole 8s interval, and longer in the
    // relayed case - see the metadata store's startCatchup().
    it("starts asking for the new station's log straight away", async () => {
      const playback = usePlaybackStore()

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(radioMetadata.fetchRadioMetadata).toHaveBeenCalled()
    })

    it('clears the leftover track duration so live elapsed is not clamped to it', async () => {
      const playback = usePlaybackStore()
      playback.duration = 195

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(playback.duration).toBe(0)
    })

    // A station published as a .m3u/.pls names where its audio really is
    // rather than being it — a Sonos answers `UPnP Error 800` and a browser's
    // <audio> simply fails to load. Resolved once here and used everywhere
    // below, so what this store holds matches what connect reports (see
    // playRadioStation()'s own comment on reconcileFromStatus()).
    it('plays what a playlist-file station actually points at, not the playlist', async () => {
      const playback = usePlaybackStore()
      const stream = 'http://dispatcher.rndfnk.com/br/br24/live/mp3/mid'
      vi.mocked(resolveRadioStreamUrl).mockResolvedValue(stream)

      await playback.playRadioStation({
        id: 'r1',
        name: 'B5 aktuell',
        streamUrl: 'http://streams.br.de/b5aktuell_2.m3u',
        homePageUrl: null,
      })

      expect(engine.playLive).toHaveBeenCalledWith(...playingStation(stream))
      expect(playback.radioStation?.streamUrl).toBe(stream)
      // Everything else about the station is untouched.
      expect(playback.radioStation?.name).toBe('B5 aktuell')
    })

    it('casts what a playlist-file station points at, not the playlist', async () => {
      const playback = usePlaybackStore()
      const stream = 'http://dispatcher.rndfnk.com/br/br24/live/mp3/mid'
      vi.mocked(resolveRadioStreamUrl).mockResolvedValue(stream)
      castTo()

      await playback.playRadioStation({
        id: 'r1',
        name: 'B5 aktuell',
        streamUrl: 'http://streams.br.de/b5aktuell_2.m3u',
        homePageUrl: null,
      })

      expect(connectPlayback.playUrl).toHaveBeenCalledWith(stream, 'B5 aktuell', expect.anything())
    })

    it("plays a station locally under this device's own ceiling", async () => {
      // Local radio goes through Beacon's relay too now, which is what puts
      // the setting in reach of a station at all.
      const playback = usePlaybackStore()
      playback.setLocalQuality('mp3', 128)

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      const [url] = engine.playLive.mock.calls[0] as [string]
      expect(url).toContain('max_bitrate_kbps=128')
      // The format goes with it: it decides what a conversion comes out as,
      // and which stations can be passed through untouched.
      expect(url).toContain('format=mp3')
    })

    it('asks for the station untouched while the setting caps nothing', async () => {
      const playback = usePlaybackStore()
      // Stated rather than assumed: the setting is persisted, so a default
      // here would be whatever the test before it happened to leave behind.
      playback.setLocalQuality('original')

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(engine.playLive).toHaveBeenCalledWith(
        expect.not.stringContaining('max_bitrate_kbps'),
        { holdsConnection: true },
      )
    })

    it('hands the raw stream URL to the cast targets, bypassing the library', async () => {
      const playback = usePlaybackStore()
      castTo()

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(connectPlayback.playUrl).toHaveBeenCalledWith(
        'https://stream.example/chill',
        'Chill FM',
        expect.objectContaining({ targets: [{ name: 'Living Room', type: 'sonos' }] }),
      )
      expect(engine.play).not.toHaveBeenCalled()
    })

    it('passes the radio-cast-directly setting through to /play-url', async () => {
      useRadioSettingsStore().setCastDirectly(true)
      const playback = usePlaybackStore()
      castTo()

      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })

      expect(connectPlayback.playUrl).toHaveBeenCalledWith(
        'https://stream.example/chill',
        'Chill FM',
        expect.objectContaining({ castDirectly: true }),
      )
    })

    it('stops the radio-metadata watch when a song queue replaces the playing station', async () => {
      const playback = usePlaybackStore()
      await playback.playRadioStation({
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      })
      vi.mocked(radioMetadata.stopRadioMetadataWatch).mockClear()

      playback.setQueue([makeSong('a')], 0)

      expect(playback.radioStation).toBeNull()
      expect(useRadioMetadataStore().nowPlaying).toBeNull()
      expect(radioMetadata.stopRadioMetadataWatch).toHaveBeenCalledOnce()
    })

    it('does not call stopRadioMetadataWatch replacing a song queue with another', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)

      playback.setQueue([makeSong('b')], 0)

      expect(radioMetadata.stopRadioMetadataWatch).not.toHaveBeenCalled()
    })

    /** Radio Browser orders its directory by how often a station is
     * actually listened to, and that is the ordering Beacon's own Discover
     * search offers to sort by. Reporting only at the moment a station was
     * found - added, or played once from the dialog - left every later play
     * of a saved station uncounted, which is nearly all listening. */
    describe('reporting a listen back to Radio Browser', () => {
      beforeEach(() => {
        // The links live in localStorage, which outlives a fresh pinia —
        // without this the previous test's link is still there and the
        // "added by hand" case below is not the case it says it is.
        localStorage.clear()
      })

      const station = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      it('reports a station that came from the directory', async () => {
        const playback = usePlaybackStore()
        rememberRadioBrowserStation(station.streamUrl, 'uuid-1')

        await playback.playRadioStation(station)

        expect(radioBrowser.registerRadioBrowserClick).toHaveBeenCalledWith('uuid-1')
      })

      it('stays quiet for a station added by hand', async () => {
        const playback = usePlaybackStore()

        await playback.playRadioStation(station)

        expect(radioBrowser.registerRadioBrowserClick).not.toHaveBeenCalled()
      })

      /** Against the URL as saved, not the one a playlist file resolves to
       * - that resolved address is not what the directory knows the station
       * by. */
      it('reports a playlist-file station by the address it was saved with', async () => {
        const playback = usePlaybackStore()
        vi.mocked(resolveRadioStreamUrl).mockResolvedValue('http://cdn.example/actual.mp3')
        rememberRadioBrowserStation('http://streams.example/station.m3u', 'uuid-2')

        await playback.playRadioStation({
          ...station,
          streamUrl: 'http://streams.example/station.m3u',
        })

        expect(radioBrowser.registerRadioBrowserClick).toHaveBeenCalledWith('uuid-2')
      })
    })

    /** The queue survives a station now, so these cover what it survives
     * *as*: still there and still consistent, but never something the
     * station's own playback can fall into. */
    describe('the queue behind a station', () => {
      const station = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      it('is picked back up by playing a song out of it, which ends the station', async () => {
        const playback = usePlaybackStore()
        stubLibraryClient()
        playback.setQueue([makeSong('a'), makeSong('b')], 0)
        await playback.playRadioStation(station)
        vi.mocked(radioMetadata.stopRadioMetadataWatch).mockClear()

        await playback.playAtIndex(1)

        expect(playback.radioStation).toBeNull()
        expect(useRadioMetadataStore().nowPlaying).toBeNull()
        expect(radioMetadata.stopRadioMetadataWatch).toHaveBeenCalledOnce()
        expect(playback.currentSong?.id).toBe('b')
        expect(engine.play).toHaveBeenLastCalledWith(
          'https://server.example/stream/b',
          0,
          expect.anything(),
        )
      })

      // Regression: toggleShuffle() re-pins the queue around currentSong,
      // which is null for as long as a station plays — read straight, it
      // reshuffled the queue and left currentIndex on whatever song
      // happened to land in that slot.
      it('keeps its position when shuffle is toggled while the station plays', async () => {
        const playback = usePlaybackStore()
        // Shuffled state written directly, so toggling it *off* below
        // restores a known order rather than producing a random one — the
        // buggy and the correct currentIndex are then two different, fixed
        // numbers instead of a coin flip.
        playback.originalQueue = [makeSong('a'), makeSong('b'), makeSong('c')]
        playback.queue = [makeSong('c'), makeSong('b'), makeSong('a')]
        playback.currentIndex = 0 // 'c'
        playback.shuffle = true
        await playback.playRadioStation(station)

        playback.toggleShuffle()

        expect(playback.queue.map((t) => t.id)).toEqual(['a', 'b', 'c'])
        expect(playback.queuedSong?.id).toBe('c')
      })

      it('is not pushed at connect while it is dispatching a station', async () => {
        const playback = usePlaybackStore()
        castTo()
        playback.setQueue([makeSong('a')], 0)
        await playback.playRadioStation(station)
        vi.mocked(connectPlayback.updateQueue).mockClear()

        playback.addToQueue([makeSong('b')])

        // The backend drops its own queue for a station (see /play-url in
        // routes/playback.py) precisely so nothing auto-advances into it;
        // handing it one back mid-station would undo that. It gets the
        // whole queue in one go at the next real dispatch instead.
        expect(connectPlayback.updateQueue).not.toHaveBeenCalled()
        expect(playback.queue.map((t) => t.id)).toEqual(['a', 'b'])
      })

      it('reaches connect in full once a song out of it is dispatched', async () => {
        const playback = usePlaybackStore()
        stubLibraryClient()
        castTo()
        playback.setQueue([makeSong('a'), makeSong('b')], 0)
        await playback.playRadioStation(station)

        await playback.playAtIndex(1)

        expect(connectPlayback.play).toHaveBeenCalledWith(
          'b',
          expect.objectContaining({ fullQueue: ['a', 'b'], queueIndex: 1 }),
        )
      })

      // The station is loaded in the same element the queue's own track
      // was, and a live stream that dropped leaves it in its ended state —
      // pressing play then has to restart the station, not the track it
      // interrupted.
      it('is not restarted by pressing play on an ended stream', async () => {
        const playback = usePlaybackStore()
        stubLibraryClient()
        playback.setQueue([makeSong('a')], 0)
        await playback.playRadioStation(station)
        playback.isPlaying = false
        engine.hasEnded = true
        vi.mocked(engine.playLive).mockClear()

        await playback.togglePlay()

        expect(engine.playLive).toHaveBeenCalledWith(
          ...playingStation('https://stream.example/chill'),
        )
        expect(playback.isPlaying).toBe(true)
      })

      // advanceOnSongEnd() is what both the local element's 'ended' and
      // the cast side's status.ended edge land in.
      it('is never advanced into by a stream ending', async () => {
        const playback = usePlaybackStore()
        stubLibraryClient()
        playback.setQueue([makeSong('a'), makeSong('b')], 0)
        await playback.playRadioStation(station)
        vi.mocked(engine.play).mockClear()

        await playback.advanceOnSongEnd()

        expect(engine.play).not.toHaveBeenCalled()
        expect(playback.currentIndex).toBe(0)
        expect(playback.radioStation).toEqual(station)
      })
    })
  })

  describe('volume and ReplayGain', () => {
    it('keeps the stored volume and the element in step', () => {
      const playback = usePlaybackStore()

      playback.setVolume(0.35)

      expect(playback.volume).toBe(0.35)
      expect(engine.setVolume).toHaveBeenCalledWith(0.35)
    })

    it('applies a ReplayGain mode change to the song already playing', async () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a', { replayGain: { trackGain: -6, trackPeak: 1 } })], 0)

      playback.setReplayGainMode('song')

      expect(playback.replayGainMode).toBe('song')
      expect(engine.setReplayGain).toHaveBeenCalledWith(playback.replayGainMultiplier)
      await flushPromises()
    })

    it('leaves a running cast alone, where the gain is baked into the stream', () => {
      // ffmpeg's volume filter argument is fixed when the stream starts, so
      // this only takes effect from the next song onward while casting.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      castTo()

      playback.setReplayGainMode('album')

      expect(engine.setReplayGain).not.toHaveBeenCalled()
    })

    it('tells a running cast the new mode, for the songs connect starts by itself', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      castTo()
      vi.mocked(connectPlayback.updateQueue).mockClear()

      playback.setReplayGainMode('album')

      expect(connectPlayback.updateQueue).toHaveBeenCalledWith(
        ['a', 'b'],
        0,
        expect.objectContaining({ replayGain: { mode: 'album', preamp: 0 } }),
      )
    })
  })

  describe('resetForLogout', () => {
    it('silences this device and drops the previous account queue', () => {
      // The store is a singleton for the app's lifetime, so without this
      // the next account would inherit songs it has no right to stream.
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.isPlaying = true

      playback.resetForLogout()

      expect(engine.stop).toHaveBeenCalledOnce()
      expect(playback.queue).toEqual([])
      expect(playback.currentIndex).toBe(-1)
      expect(playback.isPlaying).toBe(false)
    })
  })

  describe('setQueue', () => {
    it('keeps the song that was clicked playing, and shuffles the rest around it', () => {
      const playback = usePlaybackStore()
      const songs = [makeSong('a'), makeSong('b'), makeSong('c'), makeSong('d')]
      playback.shuffle = true

      playback.setQueue(songs, 2)

      expect(playback.currentSong?.id).toBe('c')
      expect(playback.currentIndex).toBe(0)
      expect(playback.queue.map((s) => s.id).sort()).toEqual(['a', 'b', 'c', 'd'])
      // The unshuffled order stays available for turning shuffle back off.
      expect(playback.originalQueue.map((s) => s.id)).toEqual(['a', 'b', 'c', 'd'])
    })

    it('plays the position that was clicked, not the first song sharing its id', () => {
      // A playlist can hold the same song twice; re-deriving the index by
      // id would jump to the wrong one of them.
      const playback = usePlaybackStore()
      const songs = [makeSong('a'), makeSong('b'), makeSong('a')]

      playback.setQueue(songs, 2)

      expect(playback.currentIndex).toBe(2)
    })
  })

  describe('hasNext / hasPrevious', () => {
    it('describes where the transport buttons can actually go', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)

      expect(playback.hasNext).toBe(true)
      expect(playback.hasPrevious).toBe(false)

      playback.currentIndex = 1
      expect(playback.hasNext).toBe(false)
      expect(playback.hasPrevious).toBe(true)
    })

    it('can always go both ways under repeat, which wraps around', () => {
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('a')], 0)
      playback.repeatMode = 'all'

      expect(playback.hasNext).toBe(true)
      expect(playback.hasPrevious).toBe(true)
    })

    it('has nowhere to go with an empty queue', () => {
      const playback = usePlaybackStore()
      playback.repeatMode = 'all'

      expect(playback.hasNext).toBe(false)
      expect(playback.hasPrevious).toBe(false)
    })
  })

  /** Seeking inside a transcode used to be the browser's job: connect
   * declared a length of `bitrate x duration`, the element divided by the
   * bitrate it saw in the stream, and the two agreed only for mp3 - the one
   * format whose encoder pads every frame to size. Beacon asks for the
   * position instead now, which is what lets aac be offered locally at all. */
  describe('seeking a transcoded local stream', () => {
    // The WebKit case below spies on the browser itself, which the outer
    // beforeEach only clears rather than restores.
    afterEach(() => {
      vi.restoreAllMocks()
    })

    function playingTranscoded(quality: { format: string; bitrate: number }) {
      const playback = usePlaybackStore()
      playback.setLocalQuality(quality.format as 'mp3' | 'aac', quality.bitrate)
      playback.setQueue([makeSong('a', { format: 'flac', bitRate: 1000 })], 0)
      return playback
    }

    it('fetches a fresh stream that starts at the new position', async () => {
      const playback = playingTranscoded({ format: 'aac', bitrate: 192 })
      // Playing already: activeLocalStream is what says which of the two
      // kinds of stream is loaded, and it is set by starting one.
      playback.startLocalSong(playback.currentSong!, 0, true)
      playback.isPlaying = true
      engine.playFrom.mockClear()

      await playback.seek(73.5)

      expect(engine.seek).not.toHaveBeenCalled()
      expect(engine.playFrom).toHaveBeenCalledOnce()
      const [urlFor, seconds] = engine.playFrom.mock.calls[0]!
      expect(seconds).toBe(73.5)
      // The factory is what a reconnect uses to come back at a later
      // position, so it has to answer for any second, not just this one.
      expect(urlFor(73.5)).toContain('start=73.500')
      expect(urlFor(0)).toContain('start=0.000')
      expect(playback.localPosition).toBe(73.5)
    })

    it('asks for the beginning with a start of its own, so no length is declared', () => {
      const playback = playingTranscoded({ format: 'aac', bitrate: 192 })

      expect(engine.playFrom).not.toHaveBeenCalled()
      playback.startLocalSong(playback.currentSong!, 0, true)

      const [urlFor] = engine.playFrom.mock.calls.at(-1)!
      expect(urlFor(0)).toContain('start=0.000')
    })

    /** The untouched file has a real length from the media server; the
     * element seeks in it by itself, instantly, and there is nothing here to
     * improve on. */
    it('leaves an untouched file to the element', async () => {
      const playback = usePlaybackStore()
      playback.setLocalQuality('original')
      playback.setQueue([makeSong('a', { format: 'mp3', bitRate: 320 })], 0)
      playback.startLocalSong(playback.currentSong!, 0, true)

      await playback.seek(42)

      expect(engine.seek).toHaveBeenCalledWith(42)
      expect(engine.playFrom).not.toHaveBeenCalled()
    })

    /** The engine needs it too, and for a sharper reason than the scrub
     * bar: a transcode carries no length, so a connection lost mid-track
     * reaches the element as a stream that simply finished. Without the
     * track's real length there is nothing to tell those two apart. */
    it('hands the track length to the engine as well', () => {
      const playback = playingTranscoded({ format: 'aac', bitrate: 192 })

      playback.startLocalSong(playback.currentSong!, 0, true)

      const [, , , duration] = engine.playFrom.mock.calls.at(-1)!
      expect(duration).toBe(playback.currentSong!.duration)
    })

    /** WebKit gets the same transcode as an HLS playlist of the whole track
     * (see prefersHls()), and an iPhone's lock screen shows and scrubs that
     * element's own clock - so it is played and seeked like the file, with
     * `start` only saying where to begin. */
    describe('as HLS on WebKit', () => {
      beforeEach(() => {
        vi.spyOn(HTMLMediaElement.prototype, 'canPlayType').mockReturnValue('maybe')
        vi.spyOn(navigator, 'vendor', 'get').mockReturnValue('Apple Computer, Inc.')
      })

      it('is played like the file, from where it was asked to begin', () => {
        const playback = playingTranscoded({ format: 'aac', bitrate: 192 })

        playback.startLocalSong(playback.currentSong!, 73.5, true)

        expect(engine.playFrom).not.toHaveBeenCalled()
        const [url, position, , options] = engine.play.mock.calls.at(-1)!
        expect(url).toContain('start=73.500')
        expect(position).toBe(73.5)
        // What has the engine hold the position back until Safari's player
        // has media - see the engine's writePosition().
        expect(options).toEqual({ hls: true })
      })

      it('is seeked in place rather than fetched again', async () => {
        const playback = playingTranscoded({ format: 'aac', bitrate: 192 })
        playback.startLocalSong(playback.currentSong!, 0, true)
        playback.isPlaying = true
        engine.play.mockClear()

        await playback.seek(42)

        expect(engine.seek).toHaveBeenCalledWith(42)
        expect(engine.play).not.toHaveBeenCalled()
        expect(engine.playFrom).not.toHaveBeenCalled()
      })
    })

    /** A transcode declares no duration, so the element never reports one.
     * The library already knows how long the track is. */
    it('takes the duration from the track rather than from the element', () => {
      const playback = playingTranscoded({ format: 'aac', bitrate: 192 })
      playback.duration = 0

      playback.startLocalSong(playback.currentSong!, 0, true)

      expect(playback.duration).toBe(playback.currentSong!.duration)
    })
  })
})
