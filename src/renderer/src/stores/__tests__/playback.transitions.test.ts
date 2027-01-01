import { beforeEach, describe, expect, it, vi } from 'vitest'
import { watch } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { useTransitionsStore } from '../transitions'
import { useConnectStore } from '../connect'
import * as connectPlayback from '@/services/connect/playback'
import { getAudioEngine } from '@/services/audioEngine'
import { getLocalMix, STALE_PAUSE_MS } from '@/services/playback/localMix'
import * as streamQuality from '@/services/streamQuality'
import * as audiomuse from '@/services/connect/audiomuse'
import type { SubsonicClient } from '@/services/subsonic/client'
import type { MixTransition, PlayResponse } from '@/services/connect/types'
import { makeSong, makeStatus } from './fixtures'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))
vi.mock('@/services/playback/localMix', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/playback/localMix')>()
  return { ...actual, getLocalMix: vi.fn() }
})

/** This device's mix, stood in for: what the store asks of it is the
 * subject here (the mix itself is tested in localMix.test.ts). */
function fakeMix() {
  const mix = {
    active: false,
    starting: false,
    heard: vi.fn(),
    loadedThrough: vi.fn((): number | null => 0),
    nextLocked: false,
    start: vi.fn(async (_options: unknown) => {
      mix.active = true
      return true
    }),
    stop: vi.fn(() => {
      mix.active = false
    }),
    pause: vi.fn(),
    resume: vi.fn(),
    pausedFor: vi.fn(() => 0),
    syncQueue: vi.fn(),
    fadeTo: vi.fn(async (..._args: unknown[]) => true),
    nextStartsIn: 18,
    onLost: null as (() => void) | null,
  }
  return mix
}

function fakeEngine() {
  return {
    play: vi.fn(),
    load: vi.fn(),
    playFrom: vi.fn(),
    loadFrom: vi.fn(),
    playLive: vi.fn(),
    pause: vi.fn(),
    resume: vi.fn(),
    stop: vi.fn(),
    seek: vi.fn(),
    setVolume: vi.fn(),
    setReplayGain: vi.fn(),
    setEqualizer: vi.fn(),
    crossfadeNext: vi.fn(),
    canCrossfade: true,
    hasEnded: false,
    failed: false,
  }
}

let mix: ReturnType<typeof fakeMix>
let engine: ReturnType<typeof fakeEngine>
let scrobble: ReturnType<typeof vi.fn>

const songs = ['a', 'b', 'c'].map((id) => makeSong(id, { duration: 200 }))

async function playingQueue(index = 0) {
  const playback = usePlaybackStore()
  playback.setQueue(songs, index)
  await playback.startCurrent()
  await flushPromises()
  return playback
}

describe('playback with transitions', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    mix = fakeMix()
    engine = fakeEngine()
    vi.mocked(getLocalMix).mockReturnValue(mix as never)
    vi.mocked(getAudioEngine).mockReturnValue(engine as never)
    scrobble = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      streamUrl: vi.fn((id: string) => `https://server.example/stream/${id}`),
      scrobble,
      getSimilarSongs2: vi.fn().mockResolvedValue({ songs: [], plexPassRequired: false }),
    } as unknown as SubsonicClient)
  })

  it('without them, songs play one at a time and no mix is ever asked for', async () => {
    await playingQueue()
    expect(engine.play).toHaveBeenCalled()
    expect(mix.start).not.toHaveBeenCalled()
  })

  describe('turned on', () => {
    beforeEach(() => {
      useTransitionsStore().set({ mode: 'gapless' })
    })

    it('plays the queue as one mix from the current song', async () => {
      const playback = await playingQueue(1)
      expect(engine.play).not.toHaveBeenCalled()
      expect(engine.playFrom).not.toHaveBeenCalled()
      const options = mix.start.mock.calls[0]![0] as {
        songs: { id: string }[]
        position: number
        autoplay: boolean
      }
      expect(options.songs.map((s) => s.id)).toEqual(['b', 'c'])
      expect(options.autoplay).toBe(true)
      expect(playback.activeLocalStream?.reasons).toEqual(['transitions'])
      expect(playback.isPlaying).toBe(true)
    })

    it('falls back to the song on its own when connect cannot start a mix', async () => {
      mix.start.mockRejectedValueOnce(new Error('connect down'))
      await playingQueue()
      expect(engine.play).toHaveBeenCalled()
    })

    it('on WebKit too, which gets the mix as a live playlist', async () => {
      const webkit = vi.spyOn(streamQuality, 'prefersHls').mockReturnValue(true)
      await playingQueue()
      expect(mix.start).toHaveBeenCalled()
      webkit.mockRestore()
    })

    it('follows the mix into the next song without starting anything', async () => {
      const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
      const playback = await playingQueue()
      engine.play.mockClear()
      mix.start.mockClear()
      scrobble.mockClear()

      mix.heard.mockReturnValue({ songId: 'a', queueIndex: 0, position: 150, startedAt: 0 })
      onTimeUpdate(150)
      expect(playback.localPosition).toBe(150)
      expect(playback.currentIndex).toBe(0)

      mix.heard.mockReturnValue({ songId: 'b', queueIndex: 1, position: 1, startedAt: 200 })
      onTimeUpdate(201)
      onTimeUpdate(201.25)
      expect(playback.currentIndex).toBe(1)
      expect(playback.localPosition).toBe(1)
      // Now-playing for the new song, once (150s into the first one also
      // submitted that one as played, which is the ordinary threshold).
      expect(scrobble.mock.calls.filter(([, played]) => !played)).toEqual([['b', false]])
      expect(mix.syncQueue).toHaveBeenCalled()
      expect(mix.start).not.toHaveBeenCalled()
      expect(engine.play).not.toHaveBeenCalled()
    })

    it('moves along when connect starts with a later song, the first being out of reach', async () => {
      const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
      const playback = await playingQueue()
      mix.heard.mockReturnValue({ songId: 'b', queueIndex: 1, position: 1, startedAt: 0 })
      onTimeUpdate(1)
      expect(playback.currentIndex).toBe(1)
    })

    it('shows how far the current song is loaded, not how far the stream is', async () => {
      const { onTimeUpdate, onBufferedChange } = initEngineCallbacks(usePlaybackStore())
      const playback = await playingQueue()
      mix.heard.mockReturnValue({ songId: 'a', queueIndex: 0, position: 120, startedAt: 0 })
      mix.loadedThrough.mockReturnValue(150)
      onTimeUpdate(0)
      onBufferedChange(30)
      expect(mix.loadedThrough).toHaveBeenLastCalledWith(30)
      expect(playback.bufferedPosition).toBe(150)

      // Loaded into the next song: all of this one is in hand.
      mix.loadedThrough.mockReturnValue(null)
      onBufferedChange(90)
      expect(playback.bufferedPosition).toBe(200)
    })

    describe('once the mix has settled on the next song', () => {
      const five = ['a', 'b', 'c', 'd', 'e'].map((id) => makeSong(id, { duration: 200 }))
      const ids = (playback: ReturnType<typeof usePlaybackStore>) =>
        playback.queue.map((song) => song.id)

      async function locked() {
        const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
        const playback = usePlaybackStore()
        playback.setQueue(five, 0)
        await playback.startCurrent()
        await flushPromises()
        mix.heard.mockReturnValue({ songId: 'a', queueIndex: 0, position: 190, startedAt: 0 })
        mix.nextLocked = true
        onTimeUpdate(190)
        return playback
      }

      it('takes the lock from the mix as it plays', async () => {
        const playback = await locked()
        expect(playback.lockedNextIndex).toBe(1)
      })

      it('takes over which song that is, too', async () => {
        const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
        const playback = await locked()
        Object.assign(mix, { lockedSongIds: ['c'] })
        onTimeUpdate(191)
        expect(playback.lockedNextIndex).toBe(2)
        Object.assign(mix, { lockedSongIds: null })
      })

      it('is no change to what shows the queue while it stays the same', async () => {
        const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
        const playback = await locked()
        const shown = vi.fn()
        const stop = watch(() => playback.lockedIndexes, shown, { flush: 'sync' })
        // A list of its own each time, as the mix hands them out.
        for (const ids of [['b'], ['b'], ['b']]) {
          Object.assign(mix, { lockedSongIds: ids })
          onTimeUpdate(191)
        }
        const status = { queue: ids(playback), current_song_index: 0, next_locked: true }
        await playback.adoptCastQueue(makeStatus({ ...status, locked_song_ids: ['b'] }))
        // Once, from not knowing which song it was.
        expect(shown).toHaveBeenCalledTimes(1)
        Object.assign(mix, { lockedSongIds: ['b', 'c'] })
        onTimeUpdate(192)
        expect(shown).toHaveBeenCalledTimes(2)
        stop()
        Object.assign(mix, { lockedSongIds: null })
      })

      it('"play next" goes in after it', async () => {
        const playback = await locked()
        playback.queueNext([makeSong('x')])
        expect(ids(playback)).toEqual(['a', 'b', 'x', 'c', 'd', 'e'])
      })

      it('it cannot be removed, or moved, or have a song moved in front of it', async () => {
        const playback = await locked()
        playback.removeFromQueue(1)
        playback.reorderQueue(1, 3)
        playback.reorderQueue(3, 1)
        playback.reorderQueue(0, 3)
        expect(ids(playback)).toEqual(['a', 'b', 'c', 'd', 'e'])
        // Everything behind it still moves.
        playback.reorderQueue(4, 2)
        playback.removeFromQueue(3)
        expect(ids(playback)).toEqual(['a', 'b', 'e', 'd'])
      })

      it('shuffling keeps it next', async () => {
        const playback = await locked()
        // Left to itself, this shuffle moves b to the end.
        const random = vi.spyOn(Math, 'random').mockReturnValue(0)
        playback.toggleShuffle()
        random.mockRestore()
        expect(ids(playback)).toEqual(['a', 'b', 'c', 'd', 'e'])
      })

      it('so does switching shuffle off', async () => {
        const playback = await locked()
        const [a, b, c, d, e] = playback.queue
        playback.queue = [a!, d!, b!, c!, e!]
        playback.shuffle = true
        playback.toggleShuffle()
        expect(ids(playback)).toEqual(['a', 'd', 'b', 'c', 'e'])
      })

      it('switching shuffle off with it before the current song keeps the current one current', async () => {
        const playback = await locked()
        const [a, b, c, d, e] = playback.queue
        // Shuffled order c, a, ...; c plays and a is locked in next.
        playback.originalQueue = [a!, b!, c!, d!, e!]
        playback.queue = [c!, a!, b!, d!, e!]
        playback.currentIndex = 0
        playback.shuffle = true
        playback.toggleShuffle()
        expect(ids(playback)).toEqual(['b', 'c', 'a', 'd', 'e'])
        expect(playback.currentSong?.id).toBe('c')
        expect(playback.lockedNextIndex).toBe(playback.currentIndex + 1)
      })

      it('picking another song does not carry the lock over to it', async () => {
        const playback = await locked()
        let answer: (started: boolean) => void = () => {}
        mix.start.mockImplementationOnce(
          () => new Promise<boolean>((resolve) => (answer = resolve)),
        )
        playback.currentIndex = 3
        const starting = playback.startCurrent()
        expect(playback.lockedNextIndex).toBe(-1)
        answer(true)
        await starting
      })

      it('clearing the queue keeps it', async () => {
        const playback = await locked()
        playback.clearQueue()
        expect(ids(playback)).toEqual(['a', 'b'])
      })

      it('not under repeat-one, which plays the current song again', async () => {
        const playback = await locked()
        playback.repeatMode = 'one'
        playback.removeFromQueue(1)
        expect(ids(playback)).toEqual(['a', 'c', 'd', 'e'])
      })

      it('keeps clear of it where a song in between was passed over', async () => {
        const playback = await locked()
        playback.mixLockedSongIds = ['c']
        expect(playback.lockedNextIndex).toBe(2)
        playback.queueNext([makeSong('x')])
        playback.reorderQueue(4, 1)
        expect(ids(playback)).toEqual(['a', 'b', 'c', 'x', 'd', 'e'])
        // Behind it, songs still move.
        playback.reorderQueue(5, 4)
        expect(ids(playback)).toEqual(['a', 'b', 'c', 'x', 'e', 'd'])
        playback.reorderQueue(5, 4)
        // The passed over one may still be moved out of the way.
        playback.reorderQueue(1, 5)
        expect(ids(playback)).toEqual(['a', 'c', 'x', 'd', 'e', 'b'])
      })

      describe('and, with that one very short, on the song after it', () => {
        async function bothLocked() {
          const playback = await locked()
          playback.mixLockedSongIds = ['b', 'c']
          expect(playback.lockedIndexes).toEqual([1, 2])
          return playback
        }

        it('neither can be removed, moved or separated', async () => {
          const playback = await bothLocked()
          playback.removeFromQueue(1)
          playback.removeFromQueue(2)
          playback.reorderQueue(1, 2)
          playback.reorderQueue(1, 4)
          playback.reorderQueue(4, 2)
          expect(playback.queueMoveTarget(1, 'end')).toBeNull()
          expect(ids(playback)).toEqual(['a', 'b', 'c', 'd', 'e'])
          playback.reorderQueue(4, 3)
          expect(ids(playback)).toEqual(['a', 'b', 'c', 'e', 'd'])
        })

        it('clearing the queue keeps both', async () => {
          const playback = await bothLocked()
          playback.clearQueue()
          expect(ids(playback)).toEqual(['a', 'b', 'c'])
          expect(playback.originalQueue).toHaveLength(3)
        })

        it('shuffling keeps both next, in their order', async () => {
          const playback = await bothLocked()
          const random = vi.spyOn(Math, 'random').mockReturnValue(0)
          playback.toggleShuffle()
          random.mockRestore()
          expect(ids(playback).slice(0, 3)).toEqual(['a', 'b', 'c'])
          expect([...ids(playback)].sort()).toEqual(['a', 'b', 'c', 'd', 'e'])
        })

        it('so does replacing what comes next', async () => {
          const playback = await bothLocked()
          playback.replaceQueueAfterCurrent([makeSong('x'), makeSong('c'), makeSong('y')])
          expect(ids(playback)).toEqual(['a', 'b', 'c', 'x', 'y'])
        })
      })

      describe('and that one is where the queue starts over', () => {
        async function wrapped() {
          const playback = await locked()
          playback.repeatMode = 'all'
          playback.currentIndex = 4
          playback.mixLockedSongIds = ['a']
          return playback
        }

        it('locks it', async () => {
          const playback = await wrapped()
          expect(playback.lockedIndexes).toEqual([0])
          expect(playback.mixInReady('beatmix', 0)).toBe(false) // gapless
          useTransitionsStore().set({ mode: 'crossfade' })
          expect(playback.mixInReady('beatmix', 0)).toBe(true)
          playback.mixLockedSongIds = ['a', 'b']
          expect(playback.lockedIndexes).toEqual([0, 1])
          playback.mixLockedSongIds = null
          expect(playback.lockedIndexes).toEqual([0])
          // The mix goes on into it, whatever is set meanwhile.
          playback.mixLockedSongIds = ['a']
          playback.repeatMode = 'off'
          expect(playback.lockedIndexes).toEqual([0])
        })

        it('it is neither removed nor cleared', async () => {
          const playback = await wrapped()
          playback.removeFromQueue(0)
          expect(ids(playback)).toEqual(['a', 'b', 'c', 'd', 'e'])
          playback.clearQueue()
          expect(ids(playback)).toEqual(['e', 'a'])
        })

        it('"play next" goes in after it', async () => {
          const playback = await wrapped()
          playback.queueNext([makeSong('x'), makeSong('y')])
          expect(ids(playback)).toEqual(['a', 'x', 'y', 'b', 'c', 'd', 'e'])
          expect(playback.originalQueue.map((song) => song.id)).toEqual(ids(playback))
          expect(playback.currentSong?.id).toBe('e')
          expect(playback.moveInQueue(5, 'next')).toBe(true)
          expect(ids(playback)).toEqual(['a', 'd', 'x', 'y', 'b', 'c', 'e'])
          expect(playback.queueMoveTarget(1, 'next')).toBeNull()
        })

        it('shuffling keeps it next', async () => {
          const playback = await wrapped()
          const random = vi.spyOn(Math, 'random').mockReturnValue(0)
          playback.toggleShuffle()
          random.mockRestore()
          expect(ids(playback).slice(0, 2)).toEqual(['e', 'a'])
          expect(playback.currentSong?.id).toBe('e')
        })

        it('nothing is moved in front of it', async () => {
          const playback = await wrapped()
          playback.reorderQueue(0, 2)
          playback.reorderQueue(2, 0)
          playback.reorderQueue(2, 4)
          playback.reorderQueue(4, 2)
          expect(playback.queueMoveTarget(1, 'end')).toBeNull()
          expect(ids(playback)).toEqual(['a', 'b', 'c', 'd', 'e'])
          // Right behind the song playing it is next as well.
          playback.reorderQueue(4, 0)
          expect(ids(playback)).toEqual(['e', 'a', 'b', 'c', 'd'])
          expect(playback.lockedIndexes).toEqual([1])
          playback.reorderQueue(4, 2)
          expect(ids(playback)).toEqual(['e', 'a', 'd', 'b', 'c'])
        })
      })

      it('a song queued more than once is taken up where the mix has it', async () => {
        const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
        const playback = usePlaybackStore()
        playback.setQueue(
          ['x', 'b', 'a', 'b', 'c'].map((id) => makeSong(id, { duration: 200 })),
          2,
        )
        await playback.startCurrent()
        mix.heard.mockReturnValue({ songId: 'a', queueIndex: 2, position: 190, startedAt: 0 })
        mix.nextLocked = true
        Object.assign(mix, { lockedSongIds: ['b'] })
        onTimeUpdate(190)
        playback.removeFromQueue(0)
        // The mix rendered it before the row in front of it went.
        mix.heard.mockReturnValue({ songId: 'b', queueIndex: 3, position: 1, startedAt: 200 })
        onTimeUpdate(201)
        expect(playback.currentIndex).toBe(2)
      })

      it('the same with nothing said about the next song', async () => {
        const playback = usePlaybackStore()
        playback.setQueue(
          ['b', 'a', 'b', 'c'].map((id) => makeSong(id, { duration: 200 })),
          1,
        )
        playback.localMixSongBegan('b', 3)
        expect(playback.currentIndex).toBe(2)
      })

      it('shuffling after a reload does not queue it twice', async () => {
        const playback = await locked()
        // Read back from storage, the two orders share no objects.
        playback.originalQueue = five.map((song) => ({ ...song }))
        playback.toggleShuffle()
        expect(ids(playback).slice(0, 2)).toEqual(['a', 'b'])
        expect(ids(playback)).toHaveLength(5)
      })

      it("while casting, it comes from connect's status", async () => {
        const playback = usePlaybackStore()
        playback.setQueue(five, 0)
        const status = { queue: ids(playback), current_song_index: 0 }
        await playback.adoptCastQueue(makeStatus({ ...status, next_locked: true }))
        expect(playback.lockedNextIndex).toBe(1)
        await playback.adoptCastQueue(
          makeStatus({ ...status, next_locked: true, locked_song_ids: ['c'] }),
        )
        expect(playback.lockedNextIndex).toBe(2)
        await playback.adoptCastQueue(makeStatus({ ...status, next_locked: false }))
        expect(playback.lockedNextIndex).toBe(-1)
      })

      it("the current song's transition is the one told, from connect's status", async () => {
        const playback = usePlaybackStore()
        playback.setQueue(five, 0)
        const told = (song_id: string) => ({
          song_id,
          queue_index: null,
          kind: 'crossfade' as const,
          start: 170,
          change: 178,
          bpm: null,
          bpm_out: null,
          no_beatmix: null,
          next_song_id: 'b',
          next_queue_index: 1,
          end: 8,
        })
        const status = { queue: ids(playback), current_song_index: 0 }
        await playback.adoptCastQueue(makeStatus({ ...status, transitions: [told('z')] }))
        expect(playback.upcomingTransition).toBeNull()
        await playback.adoptCastQueue(
          makeStatus({ ...status, transitions: [told('z'), told('a')] }),
        )
        expect(playback.upcomingTransition?.song_id).toBe('a')
      })

      it('the transition the current song came in with is told until a new one replaces it', async () => {
        const playback = usePlaybackStore()
        playback.setQueue(five, 1)
        const into = (song_id: string, next_song_id: string, kind: MixTransition['kind']) => ({
          song_id,
          queue_index: null,
          kind,
          start: 170,
          change: 178,
          bpm: null,
          bpm_out: null,
          no_beatmix: null,
          next_song_id,
          next_queue_index: null,
          end: 8,
        })
        const status = { queue: ids(playback), current_song_index: 1 }
        await playback.adoptCastQueue(
          makeStatus({ ...status, transitions: [into('a', 'b', 'crossfade')] }),
        )
        expect(playback.incomingTransition?.song_id).toBe('a')
        // A cut into it is nothing to hold the previous song for.
        await playback.adoptCastQueue(
          makeStatus({ ...status, transitions: [into('a', 'b', 'gapless')] }),
        )
        expect(playback.incomingTransition).toBeNull()
        // A song repeating into itself did not come from another one.
        await playback.adoptCastQueue(
          makeStatus({ ...status, transitions: [into('b', 'b', 'crossfade')] }),
        )
        expect(playback.incomingTransition).toBeNull()
      })

      it('lifts once a new run starts', async () => {
        const playback = await locked()
        await playback.seek(10)
        expect(playback.lockedNextIndex).toBe(-1)
      })
    })

    it('a seek starts the mix over from there', async () => {
      const playback = await playingQueue()
      await playback.seek(90)
      await flushPromises()
      expect(mix.start).toHaveBeenLastCalledWith(expect.objectContaining({ position: 90 }))
      expect(engine.seek).not.toHaveBeenCalled()
    })

    it('pause and play reach the mix', async () => {
      const playback = await playingQueue()
      await playback.togglePlay()
      expect(engine.pause).toHaveBeenCalled()
      expect(mix.pause).toHaveBeenCalled()
      await playback.togglePlay()
      expect(engine.resume).toHaveBeenCalled()
      expect(mix.resume).toHaveBeenCalled()
    })

    it('a long pause starts over from where it stood', async () => {
      const playback = await playingQueue()
      await playback.togglePlay()
      playback.localPosition = 77
      mix.pausedFor.mockReturnValue(STALE_PAUSE_MS + 1)
      mix.start.mockClear()
      await playback.togglePlay()
      expect(mix.start).toHaveBeenCalledWith(expect.objectContaining({ position: 77 }))
      expect(engine.resume).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(true)
    })

    it('play after the stream was lost starts a new run from where it was heard', async () => {
      const playback = await playingQueue()
      playback.isPlaying = false
      playback.localPosition = 42
      engine.failed = true
      mix.start.mockClear()
      await playback.togglePlay()
      await flushPromises()
      expect(mix.start).toHaveBeenCalledWith(expect.objectContaining({ position: 42 }))
      expect(engine.resume).not.toHaveBeenCalled()
      expect(mix.resume).not.toHaveBeenCalled()
      expect(playback.isPlaying).toBe(true)
    })

    it('a queue edit and a ReplayGain change are passed on to the mix', async () => {
      const playback = await playingQueue()
      mix.syncQueue.mockClear()
      playback.addToQueue([makeSong('d')])
      expect(mix.syncQueue).toHaveBeenCalledTimes(1)
      playback.setReplayGainMode('album')
      expect(mix.syncQueue).toHaveBeenCalledTimes(2)
      expect(engine.setReplayGain).not.toHaveBeenCalled()
    })

    it('a seek does not count the song as begun again', async () => {
      const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
      const playback = await playingQueue()
      // Two songs in: b began at stream time 200 of this run.
      mix.heard.mockReturnValue({ songId: 'b', queueIndex: 1, position: 1, startedAt: 200 })
      onTimeUpdate(201)
      scrobble.mockClear()
      let answer: (started: boolean) => void = () => {}
      mix.start.mockImplementationOnce(() => new Promise<boolean>((resolve) => (answer = resolve)))
      const seeking = playback.seek(30)
      // The old element ticks on while connect answers.
      onTimeUpdate(202)
      answer(true)
      await seeking
      // The new run starts b over at stream time 0.
      mix.heard.mockReturnValue({ songId: 'b', queueIndex: 1, position: 30, startedAt: 0 })
      onTimeUpdate(0.25)
      expect(scrobble).not.toHaveBeenCalled()
    })

    it("the old run's song changes are ignored while a new one starts", async () => {
      const { onTimeUpdate } = initEngineCallbacks(usePlaybackStore())
      const playback = await playingQueue()
      mix.heard.mockReturnValue({ songId: 'a', queueIndex: 0, position: 190, startedAt: 0 })
      onTimeUpdate(190)
      let answer: (started: boolean) => void = () => {}
      mix.start.mockImplementationOnce(() => {
        mix.starting = true
        return new Promise<boolean>((resolve) => (answer = resolve))
      })
      playback.currentIndex = 2
      const starting = playback.startCurrent()
      // The old run moves on to b while connect answers.
      mix.heard.mockReturnValue({ songId: 'b', queueIndex: 1, position: 0, startedAt: 200 })
      onTimeUpdate(200.25)
      expect(playback.currentSong?.id).toBe('c')
      mix.starting = false
      answer(true)
      await starting
    })

    it('stop and logout end the mix', async () => {
      const playback = await playingQueue()
      await playback.stop()
      expect(mix.stop).toHaveBeenCalled()
      await playingQueue()
      mix.stop.mockClear()
      playback.resetForLogout()
      expect(mix.stop).toHaveBeenCalled()
    })

    it('a cast taking over ends the mix', async () => {
      const playback = await playingQueue()
      playback.yieldToCastPlayback()
      expect(mix.stop).toHaveBeenCalled()
    })
  })
})

/** The engine callbacks init() installs, without the rest of init(). */
function initEngineCallbacks(playback: ReturnType<typeof usePlaybackStore>) {
  playback.init()
  const installed = vi.mocked(getAudioEngine).mock.results.at(-1)!.value as {
    onTimeUpdate: (position: number) => void
    onBufferedChange: (end: number) => void
  }
  return {
    onTimeUpdate: (position: number) => installed.onTimeUpdate(position),
    onBufferedChange: (end: number) => installed.onBufferedChange(end),
  }
}

describe('a song mixed in by hand', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    useTransitionsStore().set({ mode: 'gapless' })
  })

  it('fades in on this device, asked for before its mix starts', async () => {
    const playback = await playingQueue()
    useTransitionsStore().set({ mode: 'crossfade', crossfadeSeconds: 4 })

    await playback.mixIn(1, 'crossfade')

    expect(engine.crossfadeNext).toHaveBeenCalledExactlyOnceWith(4)
    expect(engine.crossfadeNext.mock.invocationCallOrder[0]).toBeLessThan(
      mix.start.mock.invocationCallOrder.at(-1)!,
    )
    expect(playback.currentSong?.id).toBe('b')
  })

  it.each([
    ['next', (playback: ReturnType<typeof usePlaybackStore>) => playback.playNext()],
    ['the queue', (playback: ReturnType<typeof usePlaybackStore>) => playback.playAtIndex(2)],
    ['a list', (playback: ReturnType<typeof usePlaybackStore>) => playback.playSongList(songs, 1)],
    ['a seek', (playback: ReturnType<typeof usePlaybackStore>) => playback.seek(50)],
  ])('is never what %s does', async (_from, change) => {
    const playback = await playingQueue()
    useTransitionsStore().set({ mode: 'crossfade' })
    mix.start.mockClear()
    await change(playback)
    expect(engine.crossfadeNext).not.toHaveBeenCalled()
    expect(mix.fadeTo).not.toHaveBeenCalled()
    expect(mix.start).toHaveBeenCalled()
  })

  it('takes several songs as a block behind the current one, the queue after them', async () => {
    const playback = await playingQueue()
    useTransitionsStore().set({ mode: 'crossfade' })
    await playback.mixIn([makeSong('x'), makeSong('y')], 'crossfade')
    expect(playback.queue.map((song) => song.id)).toEqual(['a', 'x', 'y', 'b', 'c'])
    expect(playback.currentSong?.id).toBe('x')
  })

  it('is only offered over a song playing with Crossfade on', async () => {
    const playback = await playingQueue()
    expect(playback.mixInAvailable).toBe(false)
    useTransitionsStore().set({ mode: 'crossfade' })
    expect(playback.mixInAvailable).toBe(true)
    playback.isPlaying = false
    expect(playback.mixInAvailable).toBe(false)
    await playback.mixIn([makeSong('x')], 'crossfade')
    expect(playback.queue).toHaveLength(3)
  })

  it('once the next song is settled, takes only what would not cut', async () => {
    const playback = await playingQueue()
    useTransitionsStore().set({ mode: 'crossfade' })
    playback.mixNextLocked = true
    playback.mixLockedSongIds = ['b']
    expect(playback.mixInReady('beatmix')).toBe(false)
    expect(playback.mixInReady('beatmix', 1)).toBe(true)
    expect(playback.mixInReady('beatmix', 2)).toBe(false)
    expect(playback.mixInReady('crossfade')).toBe(false)
    // A new run, side by side with the old one.
    expect(playback.mixInReady('crossfade', 2)).toBe(true)
    engine.canCrossfade = false
    expect(playback.mixInReady('crossfade', 2)).toBe(false)
    expect(playback.mixInReady('crossfade', 0)).toBe(false)
  })
})

/** Where the two cannot be played side by side: a phone, WebKit, a speaker. */
describe('a song mixed in by hand within the stream', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    mix = fakeMix()
    engine = fakeEngine()
    vi.mocked(getLocalMix).mockReturnValue(mix as never)
    vi.mocked(getAudioEngine).mockReturnValue(engine as never)
    scrobble = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      streamUrl: vi.fn((id: string) => `https://server.example/stream/${id}`),
      scrobble,
      getSimilarSongs2: vi.fn().mockResolvedValue({ songs: [], plexPassRequired: false }),
    } as unknown as SubsonicClient)
  })

  async function onAPhone() {
    engine.canCrossfade = false
    useTransitionsStore().set({ mode: 'crossfade', crossfadeSeconds: 4 })
    const playback = await playingQueue()
    playback.localPosition = 90
    mix.start.mockClear()
    return playback
  }

  it('leaves the old song the current one until the new one is heard', async () => {
    const playback = await onAPhone()
    const { onTimeUpdate } = initEngineCallbacks(playback)
    mix.heard.mockReturnValue({ songId: 'a', queueIndex: 0, position: 90, startedAt: 0 })
    onTimeUpdate(90)

    await playback.mixIn(2, 'crossfade')

    expect(mix.start).not.toHaveBeenCalled()
    expect(mix.fadeTo.mock.calls[0]![0]).toMatchObject([{ id: 'c' }])
    expect(playback.currentSong?.id).toBe('a')
    expect(playback.queuedSong?.id).toBe('c')
    expect(playback.localPosition).toBe(90)
    expect(playback.fadingOut?.startsIn).toBe(18)

    mix.heard.mockReturnValue({ songId: 'c', queueIndex: 2, position: 2, startedAt: 110 })
    onTimeUpdate(112)
    expect(playback.fadingOut).toBeNull()
    expect(playback.currentSong?.id).toBe('c')
    expect(playback.localPosition).toBe(2)
  })

  it.each([
    ['previous', (playback: ReturnType<typeof usePlaybackStore>) => playback.playPrevious()],
    ['the queue', (playback: ReturnType<typeof usePlaybackStore>) => playback.playAtIndex(0)],
    ['an album', (playback: ReturnType<typeof usePlaybackStore>) => playback.playSongList(songs)],
    [
      'its own menu',
      (playback: ReturnType<typeof usePlaybackStore>) =>
        playback.mixIn([makeSong('a')], 'crossfade'),
    ],
  ])('starts the song heard over at once, from %s', async (_from, startOver) => {
    const playback = await onAPhone()
    await startOver(playback)
    expect(mix.fadeTo).not.toHaveBeenCalled()
    expect(mix.start).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ position: 0 }))
    expect(playback.fadingOut).toBeNull()
    expect(playback.localPosition).toBe(0)
  })

  it('starts the song heard over on a speaker too, without waiting for connect', async () => {
    const playback = await onAPhone()
    const play = onASpeaker()
    let answer: (response: PlayResponse) => void = () => {}
    play.mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))
    const restarting = playback.playPrevious()
    expect(playback.fadingOut).toBeNull()
    expect(playback.localPosition).toBe(0)
    answer({ status: 'playing', fading: false })
    await restarting
    expect(playback.currentSong?.id).toBe('a')
    play.mockRestore()
  })

  it('does the same for WebKit, graph or not', async () => {
    const playback = await onAPhone()
    engine.canCrossfade = true
    const hls = vi.spyOn(streamQuality, 'prefersHls').mockReturnValue(true)
    await playback.mixIn(1, 'crossfade')
    hls.mockRestore()
    expect(mix.fadeTo).toHaveBeenCalledOnce()
    expect(playback.currentSong?.id).toBe('a')
  })

  it('leaves a beatmix to connect wherever it plays, a computer too', async () => {
    const playback = await onAPhone()
    engine.canCrossfade = true
    await playback.mixIn(1, 'beatmix')
    expect(mix.fadeTo.mock.calls[0]![2]).toMatchObject({ skip_seconds: 4, skip_beatmix: true })
    expect(mix.start).not.toHaveBeenCalled()
    expect(playback.currentSong?.id).toBe('a')
  })

  it('starts a new run where the mix cannot, or the pick is not to be waited for', async () => {
    const playback = await onAPhone()
    mix.fadeTo.mockResolvedValueOnce(false)
    await playback.mixIn(1, 'crossfade')
    expect(mix.start).toHaveBeenCalledOnce()
    expect(playback.currentSong?.id).toBe('b')
    expect(playback.localPosition).toBe(0)

    await playback.mixIn(2, 'crossfade')
    expect(playback.fadingOut?.song.id).toBe('b')
    playback.localPosition = 90
    await playback.startPickedNow()
    expect(mix.start).toHaveBeenLastCalledWith(expect.objectContaining({ position: 0 }))
    expect(mix.start).toHaveBeenCalledTimes(2)
    expect(playback.currentSong?.id).toBe('c')
  })

  it('next meanwhile starts the song waiting, not the one after it', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    await playback.seek(10)
    expect(playback.localPosition).toBe(90)
    await playback.playNext()
    expect(mix.fadeTo).toHaveBeenCalledOnce()
    expect(mix.start).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ position: 0 }))
    expect(playback.currentSong?.id).toBe('b')
  })

  it("next is there for the queue's last song waiting, too", async () => {
    const playback = await onAPhone()
    await playback.mixIn(2, 'crossfade')
    expect(playback.hasNext).toBe(true)
    await playback.playNext()
    expect(playback.currentSong?.id).toBe('c')
    expect(playback.fadingOut).toBeNull()
    expect(playback.hasNext).toBe(false)
  })

  it('another song picked meanwhile starts at once', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    await playback.playAtIndex(2)
    expect(playback.fadingOut).toBeNull()
    expect(playback.currentSong?.id).toBe('c')
    expect(mix.start).toHaveBeenCalledOnce()
  })

  it('a new source meanwhile, for another quality say, is the picked song from its start', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    playback.startLocalSong(playback.currentSong!, 90, true)
    await flushPromises()
    expect(playback.currentSong?.id).toBe('b')
    expect(mix.start).toHaveBeenLastCalledWith(expect.objectContaining({ position: 0 }))
  })

  it('a song from elsewhere goes in next, and the old one stays the current one', async () => {
    const playback = await onAPhone()
    await playback.mixIn([makeSong('x'), makeSong('y')], 'beatmix')
    expect(playback.currentSong?.id).toBe('a')
    expect(mix.fadeTo.mock.calls[0]![0]).toMatchObject([
      { id: 'x' },
      { id: 'y' },
      { id: 'b' },
      { id: 'c' },
    ])
  })

  it('on a speaker, connect says whether it fades', async () => {
    const playback = await onAPhone()
    const connect = useConnectStore()
    connect.status = makeStatus({ targets: [{ name: 'Room A', type: 'sonos' }], streaming: true })
    const play = vi.spyOn(connectPlayback, 'play')
    play.mockResolvedValueOnce({ status: 'playing', fading: true, starts_in: 15 })
    playback.isPlaying = true

    await playback.mixIn(1, 'crossfade')
    expect(playback.currentSong?.id).toBe('a')
    expect(playback.fadingOut?.startsIn).toBe(15)
    expect(playback.localPosition).toBe(90)

    play.mockResolvedValueOnce({ status: 'playing', fading: false })
    expect(play.mock.calls[0]![1]?.transitions).toMatchObject({ skip_seconds: 4 })

    await playback.playNext()
    expect(play.mock.calls[1]![1]?.transitions).not.toHaveProperty('skip_seconds')
    expect(playback.fadingOut).toBeNull()
    expect(playback.currentSong?.id).toBe('b')
    expect(playback.localPosition).toBe(0)
    play.mockRestore()
  })

  it('on a speaker that cannot, the new song is the current one once it is sent', async () => {
    const playback = await onAPhone()
    useConnectStore().status = makeStatus({
      targets: [{ name: 'Room A', type: 'sonos' }],
      streaming: true,
    })
    const play = vi.spyOn(connectPlayback, 'play')
    let answer: (response: PlayResponse) => void = () => {}
    play.mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))

    const switching = playback.mixIn(1, 'crossfade')
    // Built before connect had the pick: it says nothing of a fade.
    playback.adoptFade(makeStatus({ streaming: true }))
    expect(playback.currentSong?.id).toBe('a')

    answer({ status: 'playing', fading: false })
    await switching
    expect(playback.fadingOut).toBeNull()
    expect(playback.currentSong?.id).toBe('b')
    expect(playback.localPosition).toBe(0)
    play.mockRestore()
  })

  it("a start at the position heard, for the equalizer say, is not the picked song's", async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    await playback.startCurrent(playback.localPosition)
    expect(mix.start).toHaveBeenLastCalledWith(expect.objectContaining({ position: 0 }))
  })

  function onASpeaker() {
    useConnectStore().status = makeStatus({
      targets: [{ name: 'Room A', type: 'sonos' }],
      streaming: true,
    })
    const play = vi.spyOn(connectPlayback, 'play')
    play.mockClear()
    return play
  }

  it('a second tap changes nothing', async () => {
    const playback = await onAPhone()
    await playback.mixIn(2, 'crossfade')
    await playback.mixIn(2, 'crossfade')
    await playback.mixIn([makeSong('x')], 'crossfade')
    expect(mix.fadeTo).toHaveBeenCalledOnce()
    expect(mix.start).not.toHaveBeenCalled()
    expect(playback.queue).toHaveLength(3)
    expect(playback.currentSong?.id).toBe('a')
  })

  it('next while connect is still asked leaves the song on its way', async () => {
    const playback = await onAPhone()
    const play = onASpeaker()
    let answer: (response: PlayResponse) => void = () => {}
    play.mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)))
    const mixing = playback.mixIn(1, 'crossfade')
    await playback.playNext()
    answer({ status: 'playing', fading: true, starts_in: 15 })
    await mixing
    expect(play).toHaveBeenCalledOnce()
    expect(playback.currentSong?.id).toBe('a')
    expect(playback.queuedSong?.id).toBe('b')
    expect(playback.fadingOut?.startsIn).toBe(15)
    play.mockRestore()
  })

  it('tells the media server of a song faded in on a speaker once it is heard', async () => {
    const playback = await onAPhone()
    const play = onASpeaker()
    play.mockResolvedValue({ status: 'playing', fading: true, starts_in: 15 })
    await playback.mixIn(1, 'crossfade')
    const heard = (id: string, startsIn: number | null) =>
      makeStatus({
        streaming: true,
        starts_in: startsIn,
        current_song: { id, title: id, artist: '', album: '', cover_art_url: null, duration: 200 },
      })
    scrobble.mockClear()
    playback.adoptFade(heard('a', 3))
    expect(scrobble).not.toHaveBeenCalled()
    playback.adoptFade(heard('b', null))
    playback.adoptFade(heard('b', null))
    expect(scrobble).toHaveBeenCalledExactlyOnceWith('b', false)
    play.mockRestore()
  })

  it('casting meanwhile starts the picked song on the speaker, from its beginning', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    const play = vi.spyOn(connectPlayback, 'play').mockResolvedValue({ status: 'playing' })
    play.mockClear()
    await playback.castTo([{ name: 'Room A', type: 'sonos' }])
    expect(play).toHaveBeenCalledExactlyOnceWith(
      'b',
      expect.objectContaining({ startPosition: 0, queueIndex: 1 }),
    )
    expect(playback.currentSong?.id).toBe('b')
    expect(playback.localPosition).toBe(0)
    play.mockRestore()
  })

  it('a cast that ends meanwhile leaves the picked song at its beginning', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    playback.prepareLocalPlayback()
    expect(playback.currentSong?.id).toBe('b')
    expect(playback.localPosition).toBe(0)
  })

  it('previous goes back to the song before the picked one', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    await playback.playPrevious()
    expect(playback.currentSong?.id).toBe('a')
    expect(mix.start).toHaveBeenCalledOnce()
  })

  it('tells others the place of the song heard, and where the picked one starts', async () => {
    const playback = await onAPhone()
    expect([playback.heardIndex, playback.queuedPosition]).toEqual([0, 90])
    await playback.mixIn(2, 'crossfade')
    expect([playback.heardIndex, playback.queuedPosition]).toEqual([0, 0])
    playback.queue = playback.queue.slice(1)
    expect(playback.heardIndex).toBe(-1)
  })

  it('a preview meanwhile comes back to the picked song', async () => {
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    Object.assign(mix, { startPreview: vi.fn(async () => true) })
    await playback.startTracksPreview([makeSong('x')])
    playback.endPreview()
    expect(playback.currentSong?.id).toBe('b')
    expect(playback.localPosition).toBe(0)
  })

  it('knows the song heard from the status where the queue is a new list', async () => {
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('x')], 0)
    const getSong = vi.fn().mockResolvedValue(makeSong('a', { artistId: 'ar' }))
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({ getSong } as unknown as SubsonicClient)
    playback.adoptFade(
      makeStatus({
        starts_in: 9,
        current_song: {
          id: 'a',
          title: 'A',
          artist: '',
          album: '',
          cover_art_url: null,
          duration: 200,
        },
      }),
    )
    expect(playback.currentSong).toMatchObject({ id: 'a', title: 'A' })
    await flushPromises()
    expect(playback.currentSong?.artistId).toBe('ar')
  })

  it('a picked song that played before is taken up where it was picked', async () => {
    const playback = await onAPhone()
    playback.setQueue(
      ['x', 'b', 'a', 'c'].map((id) => makeSong(id, { duration: 200 })),
      2,
    )
    await playback.mixIn([makeSong('b')], 'crossfade')
    playback.removeFromQueue(0)
    playback.localMixSongBegan('b', 3)
    expect(playback.currentIndex).toBe(2)
  })

  it('a path leads from the picked song, which it follows', async () => {
    const path = vi.spyOn(audiomuse, 'sonicPath').mockResolvedValue([makeSong('p'), makeSong('z')])
    const playback = await onAPhone()
    await playback.mixIn(1, 'crossfade')
    await playback.queuePathTo(makeSong('z'))
    expect(path).toHaveBeenCalledWith('b', 'z')
    expect(playback.queue.map((song) => song.id)).toEqual(['a', 'b', 'p', 'z', 'c'])
    path.mockRestore()
  })

  it('a pick another client was ahead of leaves the play of the song heard counted', async () => {
    const playback = await onAPhone()
    const play = onASpeaker()
    play.mockResolvedValueOnce({ status: 'superseded' })
    playback.duration = 200
    playback.localPosition = 150
    playback.checkScrobbleThreshold()
    await playback.mixIn(1, 'crossfade')
    expect(playback.fadingOut).toBeNull()
    expect(playback.currentSong?.id).toBe('a')
    expect(playback.localPosition).toBe(150)
    playback.checkScrobbleThreshold()
    expect(scrobble.mock.calls.filter(([, played]) => played)).toEqual([['a', true]])
    play.mockRestore()
  })

  it('a second tap does not queue a song twice where it starts at once, either', async () => {
    useTransitionsStore().set({ mode: 'crossfade' })
    const playback = await playingQueue()
    mix.start.mockImplementationOnce(async () => {
      mix.starting = true
      await flushPromises()
      mix.starting = false
      return true
    })
    const first = playback.mixIn([makeSong('x')], 'crossfade')
    await playback.mixIn([makeSong('x')], 'crossfade')
    await first
    expect(playback.queue.map((song) => song.id)).toEqual(['a', 'x', 'b', 'c'])
  })
})
