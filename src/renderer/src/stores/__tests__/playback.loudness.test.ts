import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { getAudioEngine } from '@/services/audioEngine'
import * as connectPlayback from '@/services/connect/playback'
import { loadMeasuredLoudness } from '@/services/connect/loudness'
import { rememberMeasured } from '@/services/replayGain'
import type { SubsonicClient } from '@/services/subsonic/client'
import { makeSong, makeStatus } from './fixtures'

// Songs from an external source come without ReplayGain; connect measures
// them (connect/core/loudness.py), and the app waits for that before it
// starts one.

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/loudness', () => ({ loadMeasuredLoudness: vi.fn() }))
vi.mock('@/services/connect/playback', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/connect/playback')>()
  return { ...actual, play: vi.fn(), updateQueue: vi.fn() }
})

const engine = {
  play: vi.fn(),
  playFrom: vi.fn(),
  load: vi.fn(),
  loadFrom: vi.fn(),
  pause: vi.fn(),
  stop: vi.fn(),
  setReplayGain: vi.fn(),
  setVolume: vi.fn(),
  hasEnded: false,
  failed: false,
  isPaused: true,
}

/** -8 dB measured: a loud master. */
const MEASURED = { trackGain: -8, trackPeak: 0.9 }
const dB = (db: number): number => 10 ** (db / 20)

/** The gain the local player was started with. */
function startedGain(): number | undefined {
  const call = engine.playFrom.mock.calls.at(-1) ?? engine.play.mock.calls.at(-1)
  return call?.[2] as number | undefined
}

function measureReturns(promise: Promise<void>): void {
  vi.mocked(loadMeasuredLoudness).mockImplementation((id) =>
    promise.then(() => rememberMeasured(id, MEASURED)),
  )
}

let songIds = 0

/** A fresh id per test: measurements are remembered for the whole run. */
function externalSong(): ReturnType<typeof makeSong> {
  return makeSong(`ext:song-${++songIds}`)
}

describe('playback of songs without ReplayGain', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(getAudioEngine).mockReturnValue(
      engine as unknown as ReturnType<typeof getAudioEngine>,
    )
    vi.mocked(connectPlayback.play).mockResolvedValue({ status: 'playing' })
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      streamUrl: (id: string) => `https://server.example/stream/${id}`,
      scrobble: vi.fn().mockResolvedValue(undefined),
    } as unknown as SubsonicClient)
  })

  it('starts one at its measured level, with the preamp on top', async () => {
    measureReturns(Promise.resolve())
    const playback = usePlaybackStore()
    playback.setReplayGainMode('song')
    playback.setReplayGainPreamp(4)
    const song = externalSong()
    playback.setQueue([song], 0)

    await playback.startCurrent()

    expect(loadMeasuredLoudness).toHaveBeenCalledWith(song.id)
    expect(startedGain()).toBeCloseTo(dB(-8 + 4))
  })

  it('measures the next song ahead of time', async () => {
    measureReturns(Promise.resolve())
    const playback = usePlaybackStore()
    playback.setReplayGainMode('song')
    const next = externalSong()
    playback.setQueue([makeSong('al-1'), next], 0)

    await playback.startCurrent()

    expect(loadMeasuredLoudness).toHaveBeenCalledWith(next.id)
  })

  it('measures one that starts without startCurrent(), as after a reload', () => {
    measureReturns(Promise.resolve())
    const playback = usePlaybackStore()
    playback.setReplayGainMode('song')
    const song = externalSong()
    playback.setQueue([song], 0)

    playback.startLocalSong(song, 30, false)

    expect(loadMeasuredLoudness).toHaveBeenCalledWith(song.id)
  })

  it('measures nothing with ReplayGain off, or for a library song', async () => {
    const playback = usePlaybackStore()
    playback.setQueue([externalSong()], 0)
    await playback.startCurrent()
    playback.setQueue([makeSong('al-1')], 0)
    playback.setReplayGainMode('song')
    await playback.startCurrent()

    expect(loadMeasuredLoudness).not.toHaveBeenCalled()
  })

  it('starts at the preamp alone when measuring takes too long, and corrects it after', async () => {
    vi.useFakeTimers()
    try {
      let finish!: () => void
      measureReturns(new Promise<void>((resolve) => (finish = resolve)))
      const playback = usePlaybackStore()
      playback.setReplayGainMode('song')
      playback.setReplayGainPreamp(4)
      playback.setQueue([externalSong()], 0)

      const started = playback.startCurrent()
      await vi.advanceTimersByTimeAsync(5000)
      await started
      expect(startedGain()).toBeCloseTo(dB(4))

      finish()
      await flushPromises()
      expect(engine.setReplayGain).toHaveBeenLastCalledWith(expect.closeTo(dB(-8 + 4), 5))
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps the song while casting, though the speaker still reports the one before', async () => {
    let finish!: () => void
    measureReturns(new Promise<void>((resolve) => (finish = resolve)))
    useConnectStore().status = makeStatus({ targets: [{ name: 'Room A', type: 'sonos' }] })
    const playback = usePlaybackStore()
    playback.setReplayGainMode('song')
    const song = externalSong()
    playback.setQueue([makeSong('al-1'), song], 1)

    const started = playback.startCurrent()
    // A status tick from before the switch, while the song is measured.
    await playback.reconcileFromStatus(
      makeStatus({
        current_song: {
          id: 'al-1',
          artist: '',
          album: '',
          cover_art_url: null,
          duration: 180,
          title: 'Song al-1',
        },
        queue: ['al-1', song.id],
        original_queue: ['al-1', song.id],
        current_song_index: 0,
      }),
    )
    finish()
    await started

    expect(playback.currentSong?.id).toBe(song.id)
    expect(connectPlayback.play).toHaveBeenCalledWith(song.id, expect.anything())
  })

  it('sends the cast the measured gain and the preamp for the songs after it', async () => {
    measureReturns(Promise.resolve())
    useConnectStore().status = makeStatus({ targets: [{ name: 'Room A', type: 'sonos' }] })
    const playback = usePlaybackStore()
    playback.setReplayGainMode('album')
    playback.setReplayGainPreamp(6)
    const song = externalSong()
    playback.setQueue([song], 0)

    await playback.startCurrent()

    expect(connectPlayback.play).toHaveBeenCalledWith(
      song.id,
      expect.objectContaining({
        gain: expect.closeTo(dB(-8 + 6), 5),
        replayGain: { mode: 'album', preamp: 6 },
      }),
    )
  })
})
