import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { useEqualizerStore } from '../equalizer'
import { useDrawersStore } from '../drawers'
import { useLinkedServersStore } from '../linkedServers'
import { getAudioEngine } from '@/services/audioEngine'
import * as radioMetadata from '@/services/connect/radioMetadata'
import type { SubsonicClient } from '@/services/subsonic/client'
import { emitter } from '@/emitter'
import { makeSong, makeStatus } from './fixtures'
import { useRadioMetadataStore } from '../radioMetadata'
import { useRadioSettingsStore } from '../radioSettings'
import { getLinkedServers, type LinkedServer } from '@/services/connect/linkedServers'
import { reportRadioSilence } from '@/services/connect/radio'
import { reassertActionHandlers } from '@/services/mediaSession'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
// Reaches for navigator.mediaSession, which jsdom has no implementation of
// — and what it wires is covered by services/mediaSession.ts's own tests.
vi.mock('@/services/mediaSession', () => ({
  initMediaSession: vi.fn(),
  reassertActionHandlers: vi.fn(),
}))
vi.mock('@/services/connect/linkedServers', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/linkedServers')>()),
  getLinkedServers: vi.fn(),
}))
vi.mock('@/services/connect/radio', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/connect/radio')>()
  return { ...actual, reportRadioSilence: vi.fn() }
})
vi.mock('@/services/connect/radioMetadata', () => ({
  startRadioMetadataWatch: vi.fn(),
  stopRadioMetadataWatch: vi.fn(),
  fetchRadioMetadata: vi.fn().mockResolvedValue(null),
  fetchRadioTitleHistory: vi.fn().mockResolvedValue({ url: null, history: [] }),
  searchRadioTitleHistory: vi.fn().mockResolvedValue({ url: null, history: [] }),
  RADIO_TITLE_PAGE_SIZE: 200,
}))

/** Only the callback sinks matter here: init() assigns them, and these
 * tests then call them the way the real <audio> element's events would. */
interface WiredEngine {
  play: ReturnType<typeof vi.fn>
  playLive: ReturnType<typeof vi.fn>
  bufferedAhead: number
  load: ReturnType<typeof vi.fn>
  pause: ReturnType<typeof vi.fn>
  stop: ReturnType<typeof vi.fn>
  setVolume: ReturnType<typeof vi.fn>
  setReplayGain: ReturnType<typeof vi.fn>
  setEqualizer: ReturnType<typeof vi.fn>
  onTimeUpdate: ((position: number) => void) | null
  onEnded: (() => void) | null
  onError: ((message: string) => void) | null
  onDurationChange: ((duration: number) => void) | null
  onReconnectStateChange: ((reconnecting: boolean) => void) | null
  onConnectionLost: (() => void) | null
  onUnplayable: (() => void) | null
  onSilence: ((seconds: number) => void) | null
  onPlaying: (() => void) | null
  onExternalPause: (() => void) | null
}

let engine: WiredEngine

function castTo(): void {
  useConnectStore().status = makeStatus({ targets: [{ name: 'Living Room', type: 'sonos' }] })
}

function stubLibraryClient(): void {
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
    streamUrl: vi.fn((id: string) => `https://server.example/stream/${id}`),
    scrobble: vi.fn().mockResolvedValue(undefined),
  } as unknown as SubsonicClient)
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

describe('the store wiring the audio engine', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    vi.clearAllMocks()
    engine = {
      play: vi.fn(),
      playLive: vi.fn(),
      bufferedAhead: 0,
      load: vi.fn(),
      pause: vi.fn(),
      stop: vi.fn(),
      setVolume: vi.fn(),
      setReplayGain: vi.fn(),
      setEqualizer: vi.fn(),
      onTimeUpdate: null,
      onEnded: null,
      onError: null,
      onDurationChange: null,
      onReconnectStateChange: null,
      onConnectionLost: null,
      onUnplayable: null,
      onSilence: null,
      onPlaying: null,
      onExternalPause: null,
    }
    vi.mocked(getAudioEngine).mockReturnValue(
      engine as unknown as ReturnType<typeof getAudioEngine>,
    )
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it("puts this device's stored equalizer into the graph at start", () => {
    useEqualizerStore().local = { enabled: true, gains: [0, 4, 0, 0, 0, 0, 0, 0, 0, 0] }
    usePlaybackStore().init()
    expect(engine.setEqualizer).toHaveBeenCalledWith([
      expect.objectContaining({ frequency: 62, gain: 4 }),
    ])
  })

  it('shows playback as paused once the browser paused it on its own', () => {
    const playback = usePlaybackStore()
    playback.init()
    playback.isPlaying = true

    engine.onExternalPause?.()

    expect(playback.isPlaying).toBe(false)
  })

  it('stops a station the browser paused on its own, so nothing goes on fetching it', () => {
    const playback = usePlaybackStore()
    playback.init()
    playback.radioStation = {
      id: 'r1',
      name: 'Chill FM',
      streamUrl: 'https://stream.example/chill',
      homePageUrl: null,
    }
    playback.isPlaying = true
    vi.mocked(radioMetadata.stopRadioMetadataWatch).mockClear()

    engine.onExternalPause?.()

    expect(engine.stop).toHaveBeenCalled()
    expect(radioMetadata.stopRadioMetadataWatch).toHaveBeenCalledOnce()
    expect(playback.isPlaying).toBe(false)
  })

  it('leaves a cast alone when the local element is paused underneath it', () => {
    const playback = usePlaybackStore()
    playback.init()
    castTo()
    playback.isPlaying = true

    engine.onExternalPause?.()

    expect(playback.isPlaying).toBe(true)
  })

  it('registers the lock-screen controls again once sound starts', () => {
    usePlaybackStore().init()

    engine.onPlaying?.()

    expect(reassertActionHandlers).toHaveBeenCalledOnce()
  })

  it('hands the element the restored volume rather than starting at full blast', () => {
    const playback = usePlaybackStore()
    playback.volume = 0.4

    playback.init()

    expect(engine.setVolume).toHaveBeenCalledWith(0.4)
  })

  it('opens with the queue drawer and the lyrics panel shut, whatever the last session left open', () => {
    const playback = usePlaybackStore()
    const drawers = useDrawersStore()
    drawers.queueDrawerOpen = true
    drawers.lyricsPanelOpen = true

    playback.init()

    expect(drawers.queueDrawerOpen).toBe(false)
    expect(drawers.lyricsPanelOpen).toBe(false)
  })

  it('wires the element up once, however often App.vue calls it', () => {
    const playback = usePlaybackStore()

    playback.init()
    playback.init()

    expect(engine.setVolume).toHaveBeenCalledOnce()
  })

  describe('position updates', () => {
    it('follows the element while it is the one playing', () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.setQueue([makeSong('a')], 0)

      engine.onTimeUpdate?.(12.5)

      expect(playback.localPosition).toBe(12.5)
    })

    it('registers the play once the element has been past the threshold', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.init()
      playback.setQueue([makeSong('scrobble-me', { duration: 100 })], 0)

      engine.onTimeUpdate?.(60)
      await flushPromises()

      expect(useLibraryStore().client().scrobble).toHaveBeenCalledWith('scrobble-me', true)
    })

    it('ignores the silent element while a speaker is the one playing', () => {
      // The position then comes from the connect status tick instead, which
      // is server-authoritative and calibrated for the device's buffering
      // delay — the local element is not even loaded.
      const playback = usePlaybackStore()
      playback.init()
      playback.setQueue([makeSong('a')], 0)
      castTo()
      playback.localPosition = 90

      engine.onTimeUpdate?.(3)

      expect(playback.localPosition).toBe(90)
    })

    it('never lets a status tick reading a little below the counter pull it backwards', async () => {
      // The backend slews a recalibrated position_offset in over two seconds
      // (connect/core/playback_clock.py), so a tick landing mid-slew reads
      // below the previous one — smoothed away by positionTracker, which
      // this must go through rather than writing status.elapsed straight to
      // the display. It used to do both, which showed the raw value for the
      // ~200ms until the smoothing interval overwrote it again: the seek
      // bar's counter (and the lyrics highlight following it) jumping back
      // and forth twice per tick.
      const playback = usePlaybackStore()
      playback.init()
      const connect = useConnectStore()
      const target = { name: 'Living Room', type: 'sonos' as const }

      connect.status = makeStatus({ targets: [target], streaming: true, elapsed: 30 })
      await flushPromises()
      const before = playback.localPosition
      expect(before).toBeCloseTo(30)

      connect.status = makeStatus({ targets: [target], streaming: true, elapsed: 29.5 })
      await flushPromises()

      expect(playback.localPosition).toBeGreaterThanOrEqual(before)
    })

    it('counts down to a picked song the speaker has not reached yet', async () => {
      vi.useFakeTimers()
      try {
        const playback = usePlaybackStore()
        playback.init()
        const connect = useConnectStore()
        const target = { name: 'Living Room', type: 'sonos' as const }

        playback.setQueue([makeSong('a'), makeSong('b')], 0)
        const heard = (id: string, extra: object) =>
          makeStatus({
            targets: [target],
            streaming: true,
            queue: ['a', 'b'],
            current_song: {
              id,
              title: id,
              artist: '',
              album: '',
              cover_art_url: null,
              duration: 200,
            },
            ...extra,
          })

        // Another client picked b: the queue stands there, a is still heard.
        connect.status = heard('a', { current_song_index: 1, elapsed: 90, starts_in: 12 })
        await vi.advanceTimersByTimeAsync(3000)
        expect(playback.currentSong?.id).toBe('a')
        expect(playback.queuedSong?.id).toBe('b')
        expect(playback.localPosition).toBeCloseTo(93, 0)
        expect(playback.fadingOut?.startsIn).toBeCloseTo(9, 0)

        connect.status = heard('b', { current_song_index: 1, elapsed: 2, starts_in: null })
        await vi.advanceTimersByTimeAsync(1000)
        expect(playback.fadingOut).toBeNull()
        expect(playback.currentSong?.id).toBe('b')
        expect(playback.localPosition).toBeLessThan(5)
      } finally {
        vi.useRealTimers()
      }
    })

    it('does not clamp a live station to whatever length the last track left', async () => {
      // Confirmed live 2026-09-06: duration 170 (a previous track's length)
      // and localPosition stuck at exactly 170, on a station a quarter of an
      // hour in, with the backend reporting elapsed correctly the whole
      // time. A station has no length to clamp against — and every route to
      // a playing station other than playRadioStation() leaves duration
      // alone, since none of them changes the station: pressing play on a
      // restored one, picking a cast target for one already playing, and
      // both hand-off paths. See the positionClamp getter.
      const playback = usePlaybackStore()
      playback.init()
      const connect = useConnectStore()
      const radio = { title: 'Chill FM', url: 'https://stream.example/chill' }
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: radio.url,
        homePageUrl: null,
      }
      playback.duration = 170

      connect.status = makeStatus({
        targets: [{ name: 'Living Room', type: 'sonos' }],
        streaming: true,
        elapsed: 900,
        radio,
      })
      await flushPromises()

      expect(playback.localPosition).toBeCloseTo(900, 0)
    })

    it('still clamps a track to its own length', async () => {
      // The clamp is not simply gone: a track really does end, and letting
      // the extrapolation run past that would report a position the audio
      // never reaches.
      const playback = usePlaybackStore()
      playback.init()
      const connect = useConnectStore()
      playback.setQueue([makeSong('a', { duration: 170 })], 0)
      playback.duration = 170

      connect.status = makeStatus({
        targets: [{ name: 'Living Room', type: 'sonos' }],
        streaming: true,
        elapsed: 900,
      })
      await flushPromises()

      expect(playback.localPosition).toBe(170)
    })

    it('does not re-read a status payload the connect store merely touched again', async () => {
      // The handler runs on every mutation of that store and re-reads the
      // same `status` object — the device picker's own 4s poll produces one
      // such mutation after another while it is open. status.elapsed is a
      // snapshot from when the payload was built, so recording it again
      // later hands the tracker a position that has since fallen behind,
      // which past its smoothing window reads as a real rewind and pulls
      // the counter back.
      const playback = usePlaybackStore()
      playback.init()
      const connect = useConnectStore()
      connect.status = makeStatus({
        targets: [{ name: 'Living Room', type: 'sonos' }],
        streaming: true,
        elapsed: 30,
      })
      await flushPromises()

      // Three seconds of smoothing later — well past the 1.5s the tracker
      // is willing to treat as a correction rather than a real move.
      vi.advanceTimersByTime(3000)
      const smoothed = playback.localPosition
      expect(smoothed).toBeGreaterThan(32)

      connect.isScanning = true // an unrelated mutation, same payload
      await flushPromises()

      expect(playback.localPosition).toBeGreaterThanOrEqual(smoothed)
    })
  })

  describe('duration', () => {
    it('takes the length the element measured', () => {
      const playback = usePlaybackStore()
      playback.init()

      engine.onDurationChange?.(212)

      expect(playback.duration).toBe(212)
    })

    it('keeps the cast session length while casting', () => {
      const playback = usePlaybackStore()
      playback.init()
      castTo()
      playback.duration = 300

      engine.onDurationChange?.(0)

      expect(playback.duration).toBe(300)
    })
  })

  describe('a track running out', () => {
    it('advances the queue when the element reports the end', async () => {
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.init()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)

      engine.onEnded?.()
      await flushPromises()

      expect(playback.currentIndex).toBe(1)
    })

    it('leaves the advance to the cast session while casting', async () => {
      // connect drives its own auto-advance there; acting on both would
      // skip a song.
      const playback = usePlaybackStore()
      playback.init()
      playback.setQueue([makeSong('a'), makeSong('b')], 0)
      castTo()

      engine.onEnded?.()
      await flushPromises()

      expect(playback.currentIndex).toBe(0)
    })
  })

  it('drops the playing state when the element reports a failure', () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
    const playback = usePlaybackStore()
    playback.init()
    playback.isPlaying = true

    engine.onError?.('MEDIA_ELEMENT_ERROR: Format error')

    expect(playback.isPlaying).toBe(false)
    expect(logged).toHaveBeenCalled()
  })

  describe('a song that cannot be played', () => {
    const toast = vi.fn()

    beforeEach(() => {
      stubLibraryClient()
      vi.spyOn(console, 'error').mockImplementation(() => {})
      toast.mockClear()
      emitter.on('toast', toast)
      // The count outlives a store on purpose, so each test starts it over.
      usePlaybackStore().init()
      engine.onEnded?.()
    })

    afterEach(() => emitter.off('toast', toast))

    function queue(count: number, index = 0) {
      const playback = usePlaybackStore()
      const songs = Array.from({ length: count }, (_, i) => makeSong(`s${i}`))
      playback.setQueue(songs, index)
      playback.isPlaying = true
      return playback
    }

    async function fail(): Promise<void> {
      engine.onError?.('broken')
      engine.onUnplayable?.()
      await flushPromises()
    }

    it('is skipped, and the listener told', async () => {
      const playback = queue(3)
      await fail()

      expect(playback.currentIndex).toBe(1)
      expect(playback.isPlaying).toBe(true)
      expect(engine.play).toHaveBeenCalledOnce()
      expect(toast).toHaveBeenCalledOnce()
    })

    it('is skipped under repeat-one too, rather than failing again', async () => {
      const playback = queue(3)
      playback.repeatMode = 'one'
      await fail()

      expect(playback.currentIndex).toBe(1)
    })

    it('stops at the end of the queue, still with a word about it', async () => {
      const playback = queue(2, 1)
      await fail()

      expect(playback.currentIndex).toBe(1)
      expect(playback.isPlaying).toBe(false)
      expect(toast).toHaveBeenCalledOnce()
    })

    it('stops after three in a row instead of running through the queue', async () => {
      const playback = queue(10)
      for (let i = 0; i < 3; i++) await fail()

      expect(playback.currentIndex).toBe(2)
      expect(playback.isPlaying).toBe(false)

      // Play again is a fresh attempt.
      await fail()
      expect(playback.currentIndex).toBe(3)
    })

    it('does not count songs as a row with one that played in between', async () => {
      const playback = queue(10)
      await fail()
      await fail()
      engine.onTimeUpdate?.(30)
      await fail()

      expect(playback.currentIndex).toBe(3)
      expect(playback.isPlaying).toBe(true)
    })

    describe('on a linked server', () => {
      // A key per test: what was said about a server outlives the store.
      let count = 0
      let key = ''

      function serverIs(state: LinkedServer['state']): void {
        key = `away${count++}`
        const server = { key, name: 'Attic', server_type: 'jellyfin', state: 'ok' } as LinkedServer
        const answer = { allowed: true, account_confirmed: true, offered: [] }
        useLinkedServersStore().servers = [server]
        vi.mocked(getLinkedServers).mockResolvedValue({
          ...answer,
          servers: [{ ...server, state }],
        })
      }

      /** 'x' for a song on the linked server, '.' for one on the main one. */
      function mixedQueue(songs: string, index = 0) {
        const playback = usePlaybackStore()
        playback.setQueue(
          [...songs].map((kind, i) => makeSong(kind === 'x' ? `srv:${key}:${i}` : `s${i}`)),
          index,
        )
        playback.isPlaying = true
        return playback
      }

      it('that is off goes on with the next song elsewhere, however far', async () => {
        serverIs('unreachable')
        const playback = mixedQueue('xxxxx.x.')
        await fail()
        expect(playback.currentIndex).toBe(5)
        expect(playback.isPlaying).toBe(true)

        // Named once, not again for the next of its songs.
        playback.currentIndex = 6
        await fail()
        expect(playback.currentIndex).toBe(7)
        expect(toast).toHaveBeenCalledOnce()
        expect(toast.mock.calls[0]![0].title).toContain('Attic')
      })

      it('stops when no other song is left, and says so every time', async () => {
        serverIs('unreachable')
        const playback = mixedQueue('.xx', 1)
        await fail()
        expect(playback.currentIndex).toBe(1)
        expect(playback.isPlaying).toBe(false)
        vi.advanceTimersByTime(60_000)
        await fail()
        expect(toast).toHaveBeenCalledTimes(2)
      })

      it('starts over under repeat-all', async () => {
        serverIs('sign_in')
        const playback = mixedQueue('.xx', 1)
        playback.repeatMode = 'all'
        await fail()
        expect(playback.currentIndex).toBe(0)
        expect(playback.isPlaying).toBe(true)
      })

      it('that answers is one bad song like any other', async () => {
        serverIs('ok')
        const playback = mixedQueue('xxxxx')
        for (let i = 0; i < 3; i++) await fail()
        // Three in a row, as ever.
        expect(playback.currentIndex).toBe(2)
        expect(playback.isPlaying).toBe(false)
      })

      it('leaves alone what was started while the server was asked', async () => {
        serverIs('unreachable')
        const playback = mixedQueue('x..')
        engine.onUnplayable?.()
        playback.currentIndex = 2
        await flushPromises()
        expect(playback.currentIndex).toBe(2)
        expect(toast).not.toHaveBeenCalled()
      })
    })

    it('leaves a cast alone', async () => {
      const playback = queue(3)
      castTo()
      await fail()

      expect(playback.currentIndex).toBe(0)
      expect(toast).not.toHaveBeenCalled()
    })

    it('leaves the queue alone when it is a station that failed', async () => {
      const playback = queue(3)
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      await fail()

      expect(playback.currentIndex).toBe(0)
      expect(engine.play).not.toHaveBeenCalled()
    })
  })

  describe('radio reconnect buffering', () => {
    it('shows buffering while a local radio stream is retrying a dropped connection', () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }

      engine.onReconnectStateChange?.(true)

      expect(playback.radioBuffering).toBe(true)

      engine.onReconnectStateChange?.(false)

      expect(playback.radioBuffering).toBe(false)
    })

    it('leaves a song reconnect silent, there being no station to report it for', () => {
      // Matches audioEngine.ts's own reconnectOnDrop() comment: a song's
      // reconnect stays quiet on purpose, so this callback firing for one
      // must not surface anything.
      const playback = usePlaybackStore()
      playback.init()
      playback.setQueue([makeSong('a')], 0)
      playback.radioBuffering = false

      engine.onReconnectStateChange?.(true)

      expect(playback.radioBuffering).toBe(false)
    })

    it('leaves the cast-reported buffering flag alone while casting', () => {
      // radioBuffering while casting is server-authoritative (the SSE
      // status tick, see playback.ts's own $subscribe handler) - the local
      // element is not even the thing making sound then, so its own
      // reconnects say nothing about whether the cast target is buffering.
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      castTo()
      playback.radioBuffering = true

      engine.onReconnectStateChange?.(false)

      expect(playback.radioBuffering).toBe(true)
    })
  })

  // Behind a reverse proxy a stalled link never reaches the relay, so the
  // player's own measurement is the only record of a gap.
  describe('silence on a station', () => {
    function playChillFm() {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      playback.reconnectRadio()
      return playback
    }

    function connectionIdOf(call: number): string | null {
      const url = engine.playLive.mock.calls[call]![0] as string
      return new URL(url).searchParams.get('conn')
    }

    it('is reported for the connection that heard it', () => {
      playChillFm()

      engine.onSilence?.(9.4)

      expect(reportRadioSilence).toHaveBeenCalledWith(connectionIdOf(0), 9.4)
    })

    it('gives every start of a station its own connection id', () => {
      const playback = playChillFm()
      playback.reconnectRadio()

      expect(connectionIdOf(0)).toBeTruthy()
      expect(connectionIdOf(1)).not.toBe(connectionIdOf(0))
    })

    it('is not reported for a station fetched directly, which no relay serves', () => {
      useRadioSettingsStore().castDirectly = true
      playChillFm()

      engine.onSilence?.(9.4)

      expect(reportRadioSilence).not.toHaveBeenCalled()
    })

    it('is not reported while casting, this element not being what is playing', () => {
      playChillFm()
      castTo()

      engine.onSilence?.(9.4)

      expect(reportRadioSilence).not.toHaveBeenCalled()
    })
  })

  // The backend reads the station's tag at the live edge; this device is
  // playing out of a buffer handed to it as fast as the network allowed.
  // Announcing the next song while the previous one is still audible is
  // the visible half of that gap.
  describe('radio connection lost', () => {
    function playChillFm() {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      return playback
    }

    it('offers a way back once the engine has stopped retrying a station', () => {
      const playback = playChillFm()

      engine.onConnectionLost?.()

      expect(playback.radioConnectionLost).toBe(true)
    })

    it('says nothing for a song, which has its own queue to fall back on', () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.setQueue([makeSong('a')], 0)

      engine.onConnectionLost?.()

      expect(playback.radioConnectionLost).toBe(false)
    })

    it('says nothing while casting, this element not being what is playing', () => {
      // The backend relay holds the station's connection then, and it never
      // stops retrying on its own (core/radio_relay.py) - so there is no
      // give-up state here for a button to answer.
      const playback = playChillFm()
      castTo()

      engine.onConnectionLost?.()

      expect(playback.radioConnectionLost).toBe(false)
    })

    it('restarts the live connection from the edge when the listener asks', () => {
      const playback = playChillFm()
      playback.radioConnectionLost = true

      playback.reconnectRadio()

      expect(engine.playLive).toHaveBeenCalledWith(
        ...playingStation('https://stream.example/chill'),
      )
      expect(playback.radioConnectionLost).toBe(false)
      expect(playback.isPlaying).toBe(true)
      // Shown as connecting straight away - a button that changes nothing
      // visible for several seconds reads as one that did not work.
      expect(playback.radioBuffering).toBe(true)
      // No separate now-playing watch: relayed is the default, and the
      // relay reads the station's ICY tag out of the fetch it already
      // holds (see startLocalRadio()). Direct mode is what still needs one
      // — covered by its own test.
      expect(radioMetadata.startRadioMetadataWatch).not.toHaveBeenCalled()
    })

    it('does nothing without a station to reconnect to', () => {
      const playback = usePlaybackStore()
      playback.init()

      playback.reconnectRadio()

      expect(engine.playLive).not.toHaveBeenCalled()
    })
  })

  describe('prepareLocalPlayback', () => {
    it('loads the song where the speaker left it, without starting to play it', async () => {
      // The local element is never kept in sync while casting, and
      // yieldToCastPlayback() dropped its src outright, so without this
      // pressing play afterwards acts on nothing. Loading it is the whole
      // job: a cast that was playing does not become sound here.
      const playback = usePlaybackStore()
      stubLibraryClient()
      playback.setQueue([makeSong('a'), makeSong('b')], 1)
      playback.localPosition = 75
      playback.isPlaying = true

      playback.prepareLocalPlayback()

      expect(engine.load).toHaveBeenCalledWith('https://server.example/stream/b', 75, 1)
      expect(engine.play).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(false)
    })

    it('leaves a station for the play button to reconnect, with nothing to preload', async () => {
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      playback.isPlaying = true

      playback.prepareLocalPlayback()

      expect(engine.playLive).not.toHaveBeenCalled()
      expect(radioMetadata.startRadioMetadataWatch).not.toHaveBeenCalled()
      // Still on the player bar, so pressing play is all it takes to carry
      // the station on here (see togglePlay()'s radio branch).
      expect(playback.radioStation?.streamUrl).toBe('https://stream.example/chill')
      expect(playback.isPlaying).toBe(false)
    })

    it('clears a stale buffering flag, there being no cast target left to still be filling one', () => {
      // The SSE handler that normally clears this stops updating it the
      // moment casting becomes inactive (see playback.ts's own
      // `!activeNow` early return) — without this, SeekBar.vue/
      // MobileTransportControls.vue keep showing "Buffering…" for a station
      // that is not playing anywhere at all.
      const playback = usePlaybackStore()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      playback.radioBuffering = true

      playback.prepareLocalPlayback()

      expect(playback.radioBuffering).toBe(false)
    })

    it('clears the offer to resume, there being no device left to resume on', () => {
      const playback = usePlaybackStore()
      playback.castInterrupted = true

      playback.prepareLocalPlayback()

      expect(playback.castInterrupted).toBe(false)
    })

    it('has nothing to load with an empty queue', () => {
      const playback = usePlaybackStore()

      playback.prepareLocalPlayback()

      expect(engine.play).not.toHaveBeenCalled()
      expect(engine.load).not.toHaveBeenCalled()
    })
  })

  describe('a cast ending', () => {
    /** Nothing starts playing here, whichever way it ended. The case that
     * first made this a rule: a station kept playing on the phone's own
     * speaker a minute and a half after it was stopped at the speaker
     * itself (reported live 2026-09-12), the backend having given the
     * station up once nothing was listening to it (see
     * _radio_relay_orphaned()). It applies to a cast ended from this very
     * device too — a session is shared, so anything audible on this end of
     * a cast ending happens on every client at once. */
    async function endCast(overrides: Record<string, unknown> = {}): Promise<void> {
      const connect = useConnectStore()
      connect.status = makeStatus({ targets: [], streaming: false, ...overrides })
      await flushPromises()
    }

    /** Awaited, so the handler actually sees the cast *start* — it tracks
     * the transition, and a test that sets both statuses in one go leaves
     * it with nothing to fall from. */
    async function playingStationOnACast(): Promise<ReturnType<typeof usePlaybackStore>> {
      const playback = usePlaybackStore()
      playback.init()
      castTo()
      await flushPromises()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      playback.isPlaying = true
      return playback
    }

    it('goes quiet instead of playing a station on here that was stopped at the speaker', async () => {
      const playback = await playingStationOnACast()

      await endCast({ orphaned: true })

      expect(engine.playLive).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(false)
    })

    it('goes quiet when the cast is ended from this device as well', async () => {
      const playback = await playingStationOnACast()

      await endCast()

      expect(engine.playLive).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(false)
    })

    describe('through "play on this device instead"', () => {
      async function songOnACast(): Promise<ReturnType<typeof usePlaybackStore>> {
        const playback = usePlaybackStore()
        playback.init()
        stubLibraryClient()
        playback.setQueue([makeSong('a'), makeSong('b')], 1)
        castTo()
        await flushPromises()
        vi.spyOn(useConnectStore(), 'stopAll').mockResolvedValue(undefined)
        return playback
      }

      it('carries the song on here where the speaker left it', async () => {
        const playback = await songOnACast()
        playback.localPosition = 75

        await playback.playHere()
        await endCast()

        expect(useConnectStore().stopAll).toHaveBeenCalled()
        expect(engine.play).toHaveBeenCalledWith('https://server.example/stream/b', 75, 1)
        expect(playback.isPlaying).toBe(true)
      })

      it('carries a station on here', async () => {
        const playback = await playingStationOnACast()
        vi.spyOn(useConnectStore(), 'stopAll').mockResolvedValue(undefined)

        await playback.playHere()
        await endCast()

        expect(engine.playLive).toHaveBeenCalled()
        expect(playback.isPlaying).toBe(true)
      })

      it('applies to that one cast end only', async () => {
        const playback = await songOnACast()
        await playback.playHere()
        await endCast()
        vi.mocked(engine.play).mockClear()

        castTo()
        await flushPromises()
        await endCast()

        expect(engine.play).not.toHaveBeenCalled()
      })

      it('drops the request when the cast could not be stopped', async () => {
        const playback = await songOnACast()
        vi.mocked(useConnectStore().stopAll).mockRejectedValue(new Error('offline'))

        await expect(playback.playHere()).rejects.toThrow('offline')
        await endCast()

        expect(engine.play).not.toHaveBeenCalled()
      })
    })
  })

  describe('the radio now-playing poll', () => {
    it('picks up the backend-reported title while a station is playing', async () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      vi.mocked(radioMetadata.fetchRadioMetadata).mockResolvedValue({
        url: 'https://stream.example/chill',
        title: 'Artist - Track',
        history: [{ title: 'Artist - Track', at: 1_757_000_000 }],
        bitrate: 320,
        codec: 'MP3',
        relayBitrate: null,
        relayReason: null,
        relayContentType: null,
      })

      await vi.advanceTimersByTimeAsync(8000)

      expect(useRadioMetadataStore().nowPlaying).toBe('Artist - Track')
      expect(useRadioMetadataStore().titleLog).toEqual([
        { title: 'Artist - Track', at: 1_757_000_000 },
      ])
    })

    it('never polls while nothing is playing', async () => {
      const playback = usePlaybackStore()
      playback.init()

      await vi.advanceTimersByTimeAsync(8000)

      expect(radioMetadata.fetchRadioMetadata).not.toHaveBeenCalled()
    })

    it('discards a stale answer for a station that has since changed', async () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      let resolveFirst: (metadata: radioMetadata.RadioMetadata) => void = () => {}
      vi.mocked(radioMetadata.fetchRadioMetadata).mockImplementation(
        () =>
          new Promise((resolve) => {
            resolveFirst = resolve
          }),
      )

      await vi.advanceTimersByTimeAsync(8000)
      // The station changes while that poll is still in flight.
      playback.radioStation = {
        id: 'r2',
        name: 'Jazz FM',
        streamUrl: 'https://stream.example/jazz',
        homePageUrl: null,
      }
      resolveFirst({
        url: 'https://stream.example/chill',
        title: 'Old Artist - Old Track',
        history: [{ title: 'Old Artist - Old Track', at: 1_757_000_000 }],
        bitrate: 128,
        codec: 'AAC',
        relayBitrate: null,
        relayReason: null,
        relayContentType: null,
      })
      await flushPromises()

      expect(useRadioMetadataStore().nowPlaying).toBeNull()
      // The log belongs to the station it came from just as much as the
      // title does — a stale one must not land under the new station.
      expect(useRadioMetadataStore().titleLog).toEqual([])
    })

    /** The half of "which station is this about" that only the backend
     * knows. It switches stations on its own schedule — a relayed station
     * becomes current there once the player has opened the new stream and
     * the relay has connected — so a poll sent right after a switch is
     * answered, correctly, for the station before it. */
    it('drops an answer the backend was still building for the previous station', async () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r2',
        name: 'Jazz FM',
        streamUrl: 'https://stream.example/jazz',
        homePageUrl: null,
      }
      vi.mocked(radioMetadata.fetchRadioMetadata).mockResolvedValue({
        url: 'https://stream.example/chill',
        title: 'Old Artist - Old Track',
        history: [{ title: 'Old Artist - Old Track', at: 1_757_000_000 }],
        bitrate: 128,
        codec: 'AAC',
        relayBitrate: null,
        relayReason: null,
        relayContentType: null,
      })

      await vi.advanceTimersByTimeAsync(8000)

      expect(useRadioMetadataStore().nowPlaying).toBeNull()
      // The one that made this worth fixing: applied once, it stayed —
      // every later poll only asks for what is newer than the newest entry
      // held, so nothing replaced it short of a reload.
      expect(useRadioMetadataStore().titleLog).toEqual([])
      // What describes the station is that station's too.
      expect(useRadioMetadataStore().codec).toBeNull()
    })

    it('still applies an answer from a connect too old to name the station', async () => {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      vi.mocked(radioMetadata.fetchRadioMetadata).mockResolvedValue({
        url: null,
        title: 'Artist - Track',
        history: [{ title: 'Artist - Track', at: 1_757_000_000 }],
        bitrate: null,
        codec: null,
        relayBitrate: null,
        relayReason: null,
        relayContentType: null,
      })

      await vi.advanceTimersByTimeAsync(8000)

      expect(useRadioMetadataStore().nowPlaying).toBe('Artist - Track')
    })
  })

  /** Without this the log arrives up to a poll interval late, and later
   * than that in the usual relayed case — the backend does not even know
   * which station is current until the player has opened the stream, so
   * the first answer after a click is normally for the station before it
   * and dropped. It read as "the log only shows up once the station is
   * buffered". */
  describe('catching up with the backend after a station starts', () => {
    function startChillFm() {
      const playback = usePlaybackStore()
      playback.init()
      playback.radioStation = {
        id: 'r1',
        name: 'Chill FM',
        streamUrl: 'https://stream.example/chill',
        homePageUrl: null,
      }
      useRadioMetadataStore().startCatchup()
      return playback
    }

    function metadataFor(url: string | null): radioMetadata.RadioMetadata {
      return {
        url,
        title: 'Artist - Track',
        history: [{ title: 'Artist - Track', at: 1_757_000_000 }],
        bitrate: null,
        codec: null,
        relayBitrate: null,
        relayReason: null,
        relayContentType: null,
      }
    }

    it('asks straight away rather than waiting out the interval', async () => {
      vi.mocked(radioMetadata.fetchRadioMetadata).mockResolvedValue(
        metadataFor('https://stream.example/chill'),
      )
      startChillFm()
      await flushPromises()

      expect(useRadioMetadataStore().titleLog).toHaveLength(1)
    })

    it('keeps asking every second until the backend has switched over', async () => {
      // The first two answers are still the previous station's, the way
      // they are until the relay for this one is up.
      vi.mocked(radioMetadata.fetchRadioMetadata)
        .mockResolvedValueOnce(metadataFor('https://stream.example/previous'))
        .mockResolvedValueOnce(metadataFor('https://stream.example/previous'))
        .mockResolvedValue(metadataFor('https://stream.example/chill'))
      startChillFm()

      await vi.advanceTimersByTimeAsync(2000)

      expect(useRadioMetadataStore().titleLog).toHaveLength(1)
      expect(radioMetadata.fetchRadioMetadata).toHaveBeenCalledTimes(3)
    })

    it('stops once an answer for this station has landed', async () => {
      vi.mocked(radioMetadata.fetchRadioMetadata).mockResolvedValue(
        metadataFor('https://stream.example/chill'),
      )
      startChillFm()
      await flushPromises()
      vi.mocked(radioMetadata.fetchRadioMetadata).mockClear()

      // Four seconds of the fast cadence, none of which happen — the 8s
      // interval owns the polling again.
      await vi.advanceTimersByTimeAsync(4000)

      expect(radioMetadata.fetchRadioMetadata).not.toHaveBeenCalled()
    })

    it('gives up on a station whose stream never comes up', async () => {
      vi.mocked(radioMetadata.fetchRadioMetadata).mockResolvedValue(
        metadataFor('https://stream.example/previous'),
      )
      startChillFm()

      await vi.advanceTimersByTimeAsync(60_000)

      // 20 tries plus the immediate one, and whatever the 8s interval
      // asked for in that minute — the point is that it is bounded rather
      // than one per second for as long as the station is on screen.
      expect(vi.mocked(radioMetadata.fetchRadioMetadata).mock.calls.length).toBeLessThan(30)
    })
  })
})
