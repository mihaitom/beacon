import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { nextTick } from 'vue'
import { useAuthStore } from '../auth'
import { useLibraryStore } from '../library'
import { usePartyStore } from '../party'
import { usePlaybackStore } from '../playback'
import { useRemoteControlStore } from '../remoteControl'
import { getAudioEngine } from '@/services/audioEngine'
import type { Song } from '@/types/library'
import { makeSong } from './fixtures'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/remoteControl/agent', () => ({
  RemoteAgentEventSource: class {
    start(): void {}
    stop(): void {}
  },
}))
vi.mock('@/services/remoteControl/http', async (original) => ({
  ...(await original<object>()),
  pushRemoteState: vi.fn().mockResolvedValue(undefined),
  sendRemoteKeepalive: vi.fn().mockResolvedValue(undefined),
}))

const PERSIST_KEY = 'beacon.playback'
type Snapshot = { queue: Song[]; originalQueue: Song[]; localPosition: number }

const persisted = (): Snapshot => JSON.parse(localStorage.getItem(PERSIST_KEY)!) as Snapshot
const ids = (songs: Song[]): string[] => songs.map((song) => song.id)

let reads = 0

/** A song that counts how often somebody looks inside it. */
function countedSong(id: string): Song {
  const song = makeSong(id)
  Object.defineProperty(song, 'comment', {
    enumerable: true,
    configurable: true,
    get: () => {
      reads++
      return 'x'
    },
  })
  return song
}

/** The saving timer set by the last change, and the watchers before it. */
async function settle(): Promise<void> {
  await nextTick()
  await vi.advanceTimersByTimeAsync(1000)
}

function startApp(songs: Song[]): ReturnType<typeof usePlaybackStore> {
  useAuthStore().authenticated = true
  const playback = usePlaybackStore()
  playback.init()
  playback.setQueue(songs, 0)
  return playback
}

describe('what a position tick costs, and what is still noticed', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    vi.mocked(getAudioEngine).mockReturnValue({
      setVolume: vi.fn(),
      stop: vi.fn(),
      setEqualizer: vi.fn(),
    } as unknown as ReturnType<typeof getAudioEngine>)
    vi.stubGlobal(
      'MediaMetadata',
      class {
        title: string
        constructor(init: MediaMetadataInit) {
          this.title = init.title ?? ''
        }
      },
    )
    Object.defineProperty(navigator, 'mediaSession', {
      configurable: true,
      value: { setActionHandler: vi.fn(), setPositionState: vi.fn(), metadata: null },
    })
    reads = 0
  })

  afterEach(async () => {
    // The saving timer is the module's: left pending, the next test never saves.
    await settle()
    vi.useRealTimers()
    vi.unstubAllGlobals()
    Reflect.deleteProperty(navigator, 'mediaSession')
  })

  it('does not look into the queued songs, nor serialise them again', async () => {
    const playback = startApp([countedSong('a'), countedSong('b')])
    await settle()
    expect(reads).toBeGreaterThan(0)
    reads = 0

    for (let second = 1; second <= 3; second++) {
      playback.localPosition = second
      await settle()
    }

    expect(reads).toBe(0)
    expect(persisted()).toMatchObject({ localPosition: 3 })
    expect(ids(persisted().queue)).toEqual(['a', 'b'])
  })

  it('does not look into them for the remote and a party either', async () => {
    const playback = startApp([countedSong('a'), countedSong('b')])
    usePartyStore().started() // starts the remote's relay with it
    await settle()
    reads = 0

    playback.localPosition = 1
    await settle()

    expect(reads).toBe(0)
    useRemoteControlStore().stopRelay()
  })

  it.each<[string, (playback: ReturnType<typeof usePlaybackStore>) => void, string[], string[]]>([
    ['added', (p) => p.addToQueue([makeSong('d')]), ['a', 'b', 'c', 'd'], ['a', 'b', 'c', 'd']],
    ['inserted', (p) => p.queueNext([makeSong('d')]), ['a', 'd', 'b', 'c'], ['a', 'd', 'b', 'c']],
    ['removed', (p) => p.removeFromQueue(1), ['a', 'c'], ['a', 'c']],
    ['moved', (p) => p.reorderQueue(2, 1), ['a', 'c', 'b'], ['a', 'b', 'c']],
    ['swapped in place', (p) => void p.queue.reverse(), ['c', 'b', 'a'], ['a', 'b', 'c']],
  ])('saves a song %s in a pause', async (_name, edit, queue, originalQueue) => {
    const playback = startApp([makeSong('a'), makeSong('b'), makeSong('c')])
    await settle()

    edit(playback)
    await settle()

    expect(ids(persisted().queue)).toEqual(queue)
    expect(ids(persisted().originalQueue)).toEqual(originalQueue)
  })

  it('saves a heart, a rating and a play counted on a queued song in a pause', async () => {
    const playback = startApp([makeSong('a'), makeSong('b')])
    await settle()

    useLibraryStore().markFavorite(playback.queue[1]!, true)
    await settle()
    expect(persisted().queue[1]!.starred).toBe(true)

    useLibraryStore().markRating(playback.queue[1]!, 4)
    await settle()
    expect(persisted().queue[1]!.rating).toBe(4)

    useLibraryStore().notePlayed(playback.queue[1]!)
    await settle()
    // lastPlayed is a field the song did not have before.
    expect(persisted().queue[1]).toMatchObject({ playCount: 1, lastPlayed: expect.any(String) })
  })

  it('shows the OS a song that took the current place without the index moving', async () => {
    const playback = startApp([makeSong('a'), makeSong('b')])
    await nextTick()
    expect(navigator.mediaSession.metadata?.title).toBe('Song a')

    playback.queue.splice(0, 1)
    await nextTick()

    expect(navigator.mediaSession.metadata?.title).toBe('Song b')
  })

  it('shows the OS the next excerpt of a preview', async () => {
    const playback = startApp([makeSong('a')])
    playback.preview = {
      songs: [makeSong('x'), makeSong('y')],
      picks: [0, 1],
      index: 0,
      resumeAt: 0,
      whole: true,
    }
    await nextTick()
    playback.preview.index = 1
    await nextTick()

    expect(navigator.mediaSession.metadata?.title).toBe('Song y')
  })

  it('never saves the queue of one account under another', async () => {
    const auth = useAuthStore()
    Object.assign(auth, { serverType: 'subsonic', serverUrl: 'https://music.example' })
    auth.username = 'one'
    const playback = startApp([makeSong('a')])
    await settle()

    playback.resetForLogout()
    auth.username = 'two'
    playback.setQueue([makeSong('z')], 0)
    await settle()

    const saved = (name: string) =>
      ids(
        (
          JSON.parse(
            localStorage.getItem(`${PERSIST_KEY}::subsonic|https://music.example|${name}`)!,
          ) as Snapshot
        ).queue,
      )
    expect(saved('one')).toEqual(['a'])
    expect(saved('two')).toEqual(['z'])
  })
})
