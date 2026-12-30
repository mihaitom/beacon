import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { getAudioEngine } from '@/services/audioEngine'
import * as connectPlayback from '@/services/connect/playback'
import type { SubsonicClient } from '@/services/subsonic/client'
import { makeSong, makeStatus } from './fixtures'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/playback', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/connect/playback')>()
  return { ...actual, play: vi.fn(), pause: vi.fn() }
})

const kitchen = { name: 'Kitchen', type: 'sonos' as const }
const saved = [makeSong('x'), makeSong('y')]
const ids = (songs: { id: string }[]) => songs.map((song) => song.id)

let engine: { load: ReturnType<typeof vi.fn>; play: ReturnType<typeof vi.fn> }
let scrobble: ReturnType<typeof vi.fn>

function casting(isPlaying: boolean) {
  const playback = usePlaybackStore()
  playback.setQueue([makeSong('a'), makeSong('b')], 1)
  playback.isPlaying = isPlaying
  const connect = useConnectStore()
  vi.spyOn(connect, 'isActive', 'get').mockReturnValue(true)
  vi.spyOn(connect, 'activeTargets', 'get').mockReturnValue([kitchen] as never)
  return playback
}

describe('taking over the server queue while casting', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.resetAllMocks()
    engine = { load: vi.fn(), play: vi.fn() }
    vi.mocked(getAudioEngine).mockReturnValue(
      engine as unknown as ReturnType<typeof getAudioEngine>,
    )
    vi.mocked(connectPlayback.play).mockResolvedValue({ status: 'paused' } as never)
    vi.mocked(connectPlayback.pause).mockResolvedValue(undefined)
    scrobble = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      scrobble,
    } as unknown as SubsonicClient)
  })

  it('hands a paused cast the queue at the saved place, still paused', async () => {
    const playback = casting(false)

    expect(await playback.adoptServerQueue(saved, 1, 30)).toBe(true)

    expect(connectPlayback.pause).not.toHaveBeenCalled()
    expect(connectPlayback.play).toHaveBeenCalledExactlyOnceWith(
      'y',
      expect.objectContaining({
        targets: [kitchen],
        fullQueue: ['x', 'y'],
        queueIndex: 1,
        startPosition: 30,
        paused: true,
      }),
    )
    expect(ids(playback.queue)).toEqual(['x', 'y'])
    expect(playback.localPosition).toBe(30)
    expect(playback.isPlaying).toBe(false)
    // Nothing plays yet, here or as "now playing" on the media server.
    expect(engine.load).not.toHaveBeenCalled()
    expect(scrobble).not.toHaveBeenCalled()
  })

  it('silences a playing cast first, whose status still carries the old queue', async () => {
    const playback = casting(true)
    vi.mocked(connectPlayback.pause).mockImplementation(async () => {
      await playback.reconcileFromStatus(
        makeStatus({
          queue: ['a', 'b'],
          original_queue: ['a', 'b'],
          current_song_index: 1,
          current_song: { id: 'b', duration: 100 } as never,
        }),
      )
    })

    await playback.adoptServerQueue(saved, 1, 30)

    expect(vi.mocked(connectPlayback.pause).mock.invocationCallOrder[0]).toBeLessThan(
      vi.mocked(connectPlayback.play).mock.invocationCallOrder[0]!,
    )
    expect(vi.mocked(connectPlayback.play).mock.calls[0]![1]).toMatchObject({
      fullQueue: ['x', 'y'],
    })
    expect(ids(playback.queue)).toEqual(['x', 'y'])
    expect(playback.isPlaying).toBe(false)
  })

  it('leaves everything as it was when the speakers cannot be paused', async () => {
    const playback = casting(true)
    vi.mocked(connectPlayback.pause).mockRejectedValue(new Error('gone'))

    expect(await playback.adoptServerQueue(saved, 1, 30)).toBe(false)

    expect(connectPlayback.play).not.toHaveBeenCalled()
    expect(ids(playback.queue)).toEqual(['a', 'b'])
  })

  it.each([
    ['fails', () => Promise.reject(new Error('gone'))],
    ['is superseded', () => Promise.resolve({ status: 'superseded' })],
  ])('puts the queue back when the handover %s', async (_how, answer) => {
    const playback = casting(false)
    vi.mocked(connectPlayback.play).mockImplementation(answer as never)

    expect(await playback.adoptServerQueue(saved, 0, 30)).toBe(false)

    expect(ids(playback.queue)).toEqual(['a', 'b'])
    expect(ids(playback.originalQueue)).toEqual(['a', 'b'])
    expect(playback.currentIndex).toBe(1)
  })
})
