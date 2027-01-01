import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { useTransitionsStore } from '../transitions'
import { getAudioEngine } from '@/services/audioEngine'
import { getLocalMix } from '@/services/playback/localMix'
import * as connectPlayback from '@/services/connect/playback'
import * as mixClient from '@/services/connect/localMix'
import * as radioClient from '@/services/connect/radio'
import { loadMeasuredLoudness } from '@/services/connect/loudness'
import type { PlayResponse } from '@/services/connect/types'
import type { SubsonicClient } from '@/services/subsonic/client'
import { makeSong, makeStatus } from './fixtures'

// What is pressed while a song is still on its way to starting: connect is
// being asked for a mix, a fade or a speaker, or measures the song first.

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/loudness', () => ({ loadMeasuredLoudness: vi.fn() }))
vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))
vi.mock('@/services/connect/localMix', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/localMix')>()),
  startLocalMix: vi.fn(),
  startLocalPreview: vi.fn(),
  fadeLocalMix: vi.fn(),
  updateLocalMixQueue: vi.fn().mockResolvedValue({}),
  pauseLocalMix: vi.fn().mockResolvedValue({}),
  resumeLocalMix: vi.fn().mockResolvedValue({}),
  stopLocalMix: vi.fn().mockResolvedValue({}),
}))
vi.mock('@/services/connect/playback', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/playback')>()),
  play: vi.fn(),
  playUrl: vi.fn(),
  pause: vi.fn(),
  resume: vi.fn(),
  stop: vi.fn(),
  updateQueue: vi.fn(),
}))

/** An element that only says whether it sounds. */
function fakeEngine() {
  const engine = {
    sounding: null as string | null,
    play: vi.fn((url: string) => (engine.sounding = url)),
    load: vi.fn(() => (engine.sounding = null)),
    playFrom: vi.fn((urlFor: (at: number) => string) => (engine.sounding = urlFor(0))),
    loadFrom: vi.fn(() => (engine.sounding = null)),
    playLive: vi.fn(() => (engine.sounding = 'station')),
    pause: vi.fn(() => (engine.sounding = null)),
    resume: vi.fn(() => (engine.sounding = 'resumed')),
    stop: vi.fn(() => (engine.sounding = null)),
    seek: vi.fn(),
    setVolume: vi.fn(),
    setReplayGain: vi.fn(),
    setEqualizer: vi.fn(),
    setExpectedDuration: vi.fn(),
    crossfadeNext: vi.fn(),
    canCrossfade: true,
    hasEnded: false,
    failed: false,
  }
  return engine
}

function deferred<T>() {
  let resolve: (value: T) => void = () => {}
  let reject: (error: Error) => void = () => {}
  const promise = new Promise<T>((res, rej) => ([resolve, reject] = [res, rej]))
  return { promise, resolve, reject }
}

const run = (epoch: string) => ({
  epoch,
  timeline: [],
  end: null,
  next_committed: false,
  next_due: 20,
  transitions: [],
})
const station = { id: 'r', name: 'R', streamUrl: 'http://radio.example/s', homePageUrl: null }
// Songs from an external source are measured before they start.
const songs = [makeSong('a'), makeSong('ext:b'), makeSong('c')]
const target = { name: 'Room A', type: 'sonos' as const }

let engine: ReturnType<typeof fakeEngine>

async function playing() {
  const playback = usePlaybackStore()
  playback.setQueue(songs, 0)
  await playback.startCurrent()
  await flushPromises()
  return playback
}

function onASpeaker() {
  useConnectStore().status = makeStatus({ targets: [target], streaming: true })
}

describe('while a song is about to start', () => {
  beforeEach(() => {
    getLocalMix().stop()
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    engine = fakeEngine()
    vi.mocked(getAudioEngine).mockReturnValue(engine as never)
    vi.mocked(mixClient.startLocalMix).mockResolvedValue(run('one'))
    vi.mocked(mixClient.startLocalPreview).mockResolvedValue(run('preview'))
    vi.mocked(connectPlayback.play).mockResolvedValue({ status: 'playing' })
    vi.mocked(connectPlayback.playUrl).mockResolvedValue({ status: 'playing' })
    for (const call of ['pause', 'resume', 'stop'] as const) {
      vi.mocked(connectPlayback[call]).mockResolvedValue()
    }
    vi.mocked(connectPlayback.updateQueue).mockResolvedValue({ status: 'ok' } as never)
    vi.mocked(loadMeasuredLoudness).mockResolvedValue()
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      streamUrl: (id: string) => id,
      scrobble: vi.fn().mockResolvedValue(undefined),
      getSimilarSongs2: vi.fn().mockResolvedValue({ songs: [], plexPassRequired: false }),
    } as unknown as SubsonicClient)
  })

  describe('as a mix on this device', () => {
    async function skipping() {
      useTransitionsStore().set({ mode: 'crossfade' })
      const playback = await playing()
      const answer = deferred<ReturnType<typeof run>>()
      vi.mocked(mixClient.startLocalMix).mockReturnValueOnce(answer.promise)
      const skip = playback.playNext()
      return { playback, answer, skip }
    }

    it('a pause leaves it loaded, and play starts it', async () => {
      const { playback, answer, skip } = await skipping()
      await playback.togglePlay()
      answer.resolve(run('two'))
      await skip
      expect(engine.sounding).toBeNull()
      expect(playback.isPlaying).toBe(false)
      expect(playback.currentSong?.id).toBe('ext:b')
      // connect started it without knowing of the pause.
      expect(mixClient.pauseLocalMix).toHaveBeenCalled()

      await playback.togglePlay()
      expect(engine.sounding).toBe('resumed')
      expect(mixClient.resumeLocalMix).toHaveBeenCalled()
    })

    it('a pause taken back starts it', async () => {
      const { playback, answer, skip } = await skipping()
      await playback.togglePlay()
      await playback.togglePlay()
      answer.resolve(run('two'))
      await skip
      expect(engine.sounding).toContain('epoch=two')
      expect(playback.isPlaying).toBe(true)
      expect(mixClient.pauseLocalMix).not.toHaveBeenCalled()
    })

    it('a pause holds where connect cannot start the mix, too', async () => {
      const { playback, answer, skip } = await skipping()
      await playback.togglePlay()
      answer.reject(new Error('connect down'))
      await skip
      expect(engine.sounding).toBeNull()
      expect(playback.isPlaying).toBe(false)
    })

    it('headphones unplugged keep it silent', async () => {
      const { playback, answer, skip } = await skipping()
      playback.wireAudioEngine()
      engine.pause()
      ;(engine as unknown as { onExternalPause: () => void }).onExternalPause()
      answer.resolve(run('two'))
      await skip
      expect(engine.sounding).toBeNull()
      expect(playback.isPlaying).toBe(false)
    })

    it('a pause after a seek holds', async () => {
      useTransitionsStore().set({ mode: 'crossfade' })
      const playback = await playing()
      const answer = deferred<ReturnType<typeof run>>()
      vi.mocked(mixClient.startLocalMix).mockReturnValueOnce(answer.promise)
      await playback.seek(50)
      await playback.togglePlay()
      answer.resolve(run('two'))
      await flushPromises()
      expect(engine.sounding).toBeNull()
    })

    it('a pause holds for a preview', async () => {
      const playback = await playing()
      const answer = deferred<ReturnType<typeof run>>()
      vi.mocked(mixClient.startLocalPreview).mockReturnValueOnce(answer.promise)
      const previewing = playback.startTracksPreview([makeSong('x')])
      await playback.togglePlay()
      answer.resolve(run('two'))
      await previewing
      expect(engine.sounding).toBeNull()
      expect(playback.isPlaying).toBe(false)
    })

    it('stop ends it', async () => {
      const { playback, answer, skip } = await skipping()
      await playback.stop()
      answer.resolve(run('two'))
      await skip
      expect(engine.sounding).toBeNull()
      expect(playback.isPlaying).toBe(false)
    })
  })

  describe('mixed in on a phone', () => {
    async function mixing() {
      engine.canCrossfade = false
      useTransitionsStore().set({ mode: 'crossfade' })
      const playback = await playing()
      const answer = deferred<ReturnType<typeof run> & { fading: boolean }>()
      vi.mocked(mixClient.fadeLocalMix).mockReturnValueOnce(answer.promise)
      vi.mocked(mixClient.startLocalMix).mockResolvedValue(run('two'))
      const mix = playback.mixIn(2, 'crossfade')
      return { playback, answer, mix }
    }

    it('a pause holds where the running mix cannot take it', async () => {
      const { playback, answer, mix } = await mixing()
      await playback.togglePlay()
      answer.resolve({ ...run('one'), fading: false })
      await mix
      expect(engine.sounding).toBeNull()
      expect(playback.isPlaying).toBe(false)
      expect(playback.currentSong?.id).toBe('c')
    })

    it('a station is what plays', async () => {
      const { playback, answer, mix } = await mixing()
      await playback.playRadioStation(station)
      answer.resolve({ ...run('one'), fading: true })
      await mix
      expect(engine.sounding).toBe('station')
      expect(playback.radioStation?.name).toBe('R')
      expect(playback.isPlaying).toBe(true)
    })
  })

  describe('once its loudness is measured', () => {
    async function measuring() {
      const playback = await playing()
      playback.replayGainMode = 'song'
      const measured = deferred<void>()
      vi.mocked(loadMeasuredLoudness).mockReturnValue(measured.promise)
      return { playback, measured }
    }

    it('a pause leaves it loaded', async () => {
      const { playback, measured } = await measuring()
      const picking = playback.playAtIndex(1)
      await playback.togglePlay()
      measured.resolve()
      await picking
      expect(engine.sounding).toBeNull()
      expect(engine.load).toHaveBeenCalledWith('ext:b', 0, 1)
      expect(playback.isPlaying).toBe(false)
    })

    it.each([
      ['a station', (p: ReturnType<typeof usePlaybackStore>) => p.playRadioStation(station)],
      ['a preview', (p: ReturnType<typeof usePlaybackStore>) => p.startPreview([makeSong('x')])],
      [
        'a track preview',
        (p: ReturnType<typeof usePlaybackStore>) => p.startTracksPreview([makeSong('x')]),
      ],
      ['stop', (p: ReturnType<typeof usePlaybackStore>) => p.stop()],
      ['a cast', async (p: ReturnType<typeof usePlaybackStore>) => p.yieldToCastPlayback()],
    ])('%s takes its place', async (_what, press) => {
      const { playback, measured } = await measuring()
      const picking = playback.playAtIndex(1)
      await press(playback)
      const { sounding } = engine
      const { isPlaying } = playback
      measured.resolve()
      await picking
      expect(engine.sounding).toBe(sounding)
      expect(playback.isPlaying).toBe(isPlaying)
      // Where the queue goes on once that is over.
      expect(playback.queuedSong?.id).toBe('ext:b')
    })

    it('a pause holds on a speaker, which gets the song paused', async () => {
      const { playback, measured } = await measuring()
      onASpeaker()
      const picking = playback.playAtIndex(1)
      await playback.togglePlay()
      measured.resolve()
      await picking
      expect(connectPlayback.play).toHaveBeenCalledExactlyOnceWith(
        'ext:b',
        expect.objectContaining({ paused: true }),
      )
      expect(playback.isPlaying).toBe(false)
    })

    it('a pause the speaker refused does not count', async () => {
      const { playback, measured } = await measuring()
      onASpeaker()
      vi.mocked(connectPlayback.pause).mockRejectedValueOnce(new Error('no answer'))
      const picking = playback.playAtIndex(1)
      await expect(playback.togglePlay()).rejects.toThrow()
      measured.resolve()
      await picking
      expect(connectPlayback.play).toHaveBeenCalledExactlyOnceWith(
        'ext:b',
        expect.objectContaining({ paused: false }),
      )
    })

    it.each([
      ['a station', (p: ReturnType<typeof usePlaybackStore>) => p.playRadioStation(station)],
      ['stop', (p: ReturnType<typeof usePlaybackStore>) => p.stop()],
      [
        'the end of the cast',
        async (p: ReturnType<typeof usePlaybackStore>) => p.prepareLocalPlayback(),
      ],
    ])('%s on a speaker takes its place', async (_what, press) => {
      const { playback, measured } = await measuring()
      onASpeaker()
      const picking = playback.playAtIndex(1)
      await press(playback)
      measured.resolve()
      await picking
      expect(connectPlayback.play).not.toHaveBeenCalled()
    })

    it('the same song picked again after a stop starts', async () => {
      const { playback, measured } = await measuring()
      onASpeaker()
      const first = playback.playAtIndex(1)
      await playback.stop()
      const second = playback.playAtIndex(1)
      measured.resolve()
      await Promise.all([first, second])
      expect(connectPlayback.play).toHaveBeenCalledOnce()
    })

    it('a speaker gets the queue as it is by then', async () => {
      const { playback, measured } = await measuring()
      onASpeaker()
      const picking = playback.playAtIndex(1)
      playback.addToQueue([makeSong('x')])
      playback.removeFromQueue(0)
      measured.resolve()
      await picking
      expect(connectPlayback.play).toHaveBeenCalledExactlyOnceWith(
        'ext:b',
        expect.objectContaining({ fullQueue: ['ext:b', 'c', 'x'], queueIndex: 0 }),
      )
    })
  })

  it('a pause while the speaker is being asked shows as one', async () => {
    const playback = await playing()
    onASpeaker()
    const answer = deferred<PlayResponse>()
    vi.mocked(connectPlayback.play).mockReturnValueOnce(answer.promise)
    const picking = playback.playAtIndex(2)
    await playback.togglePlay()
    answer.resolve({ status: 'playing' })
    await picking
    expect(connectPlayback.pause).toHaveBeenCalledOnce()
    expect(playback.isPlaying).toBe(false)
  })

  it('a pause while a cast is being set up reaches the speaker', async () => {
    const playback = await playing()
    const answer = deferred<PlayResponse>()
    vi.mocked(connectPlayback.play).mockReturnValueOnce(answer.promise)
    const casting = playback.castTo([target])
    await playback.togglePlay()
    answer.resolve({ status: 'playing' })
    await casting
    expect(connectPlayback.pause).toHaveBeenCalledOnce()
    expect(playback.isPlaying).toBe(false)
  })

  it.each([
    ['a song', async (p: ReturnType<typeof usePlaybackStore>) => p.playAtIndex(2), 'c'],
    ['a pause', async (p: ReturnType<typeof usePlaybackStore>) => p.togglePlay(), null],
  ])('%s drops a station still being looked up', async (_what, press, sounding) => {
    const playback = await playing()
    const address = deferred<string>()
    const lookup = vi
      .spyOn(radioClient, 'resolveRadioStreamUrl')
      .mockReturnValueOnce(address.promise)
    const tuning = playback.playRadioStation(station)
    await press(playback)
    address.resolve(station.streamUrl)
    await tuning
    expect(engine.sounding).toBe(sounding)
    expect(playback.radioStation).toBeNull()
    lookup.mockRestore()
  })

  it('a song on its way here stays silent once a cast is set up, and is what the cast gets', async () => {
    const playback = await playing()
    playback.replayGainMode = 'song'
    const measured = deferred<void>()
    vi.mocked(loadMeasuredLoudness).mockReturnValue(measured.promise)
    const picking = playback.playAtIndex(1)
    const answer = deferred<PlayResponse>()
    vi.mocked(connectPlayback.play).mockReturnValueOnce(answer.promise)
    const casting = playback.castTo([target])
    measured.resolve()
    await picking
    expect(engine.sounding).toBeNull()
    answer.resolve({ status: 'playing' })
    await casting
    expect(vi.mocked(connectPlayback.play).mock.calls.map(([id]) => id)).toEqual(['ext:b'])
    expect(playback.isPlaying).toBe(true)
  })

  it('a new queue keeps its own place', async () => {
    useTransitionsStore().set({ mode: 'crossfade' })
    const playback = await playing()
    playback.currentIndex = 1
    const answer = deferred<ReturnType<typeof run>>()
    vi.mocked(mixClient.startLocalMix).mockReturnValueOnce(answer.promise)
    const skip = playback.playNext()
    await playback.playSongList([makeSong('x'), makeSong('y')])
    answer.resolve(run('two'))
    await skip
    expect(playback.currentSong?.id).toBe('x')
  })

  it('a mix that fails after a station took over does not play its song', async () => {
    useTransitionsStore().set({ mode: 'crossfade' })
    const playback = await playing()
    const answer = deferred<ReturnType<typeof run>>()
    vi.mocked(mixClient.startLocalMix).mockReturnValueOnce(answer.promise)
    const skip = playback.playNext()
    await playback.playRadioStation(station)
    answer.reject(new Error('connect down'))
    await skip
    expect(engine.sounding).toBe('station')
  })
})
