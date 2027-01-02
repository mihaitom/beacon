import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, watch } from 'vue'
import { useConnectStore } from '../connect'
import { useLibraryStore } from '../library'
import { usePlaybackStore } from '../playback'
import { runtime } from '../playback/shared'
import type { ConnectStatus } from '@/services/connect/types'
import type { SubsonicClient } from '@/services/subsonic/client'
import { getAudioEngine } from '@/services/audioEngine'
import { makeSong, makeStatus } from './fixtures'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/mediaSession', () => ({
  initMediaSession: vi.fn(),
  reassertActionHandlers: vi.fn(),
}))
vi.mock('@/services/connect/playHistory', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/playHistory')>()),
  recordListen: vi.fn().mockResolvedValue(undefined),
}))
vi.mock('@/services/connect/radioMetadata', () => ({
  startRadioMetadataWatch: vi.fn(),
  stopRadioMetadataWatch: vi.fn(),
  fetchRadioMetadata: vi.fn().mockResolvedValue(null),
  fetchRadioTitleHistory: vi.fn().mockResolvedValue({ url: null, history: [] }),
  RADIO_TITLE_PAGE_SIZE: 200,
}))

/** Stands in for App.vue: the real init() call site is a created() hook, and
 * that is the whole point of this file — a subscription opened from there
 * belongs to this component instance unless it says otherwise. */
const AppLike = defineComponent({
  template: '<div />',
  created() {
    usePlaybackStore().init()
  },
})

function castingStatus(index: number, elapsed: number) {
  return makeStatus({
    targets: [{ name: 'room A', type: 'sonos' }],
    streaming: true,
    current_song_index: index,
    elapsed,
  })
}

describe('the connect status subscription', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    vi.clearAllMocks()
    vi.mocked(getAudioEngine).mockReturnValue({
      setVolume: vi.fn(),
      play: vi.fn(),
      playLive: vi.fn(),
      load: vi.fn(),
      pause: vi.fn(),
      stop: vi.fn(),
      setReplayGain: vi.fn(),
      setEqualizer: vi.fn(),
    } as unknown as ReturnType<typeof getAudioEngine>)
  })

  // The bug this pins: without detached, Pinia dropped this subscription
  // with the component instance that happened to call init(), and init()'s
  // `initialized` guard meant nothing ever set it up again. The backend kept
  // the cast playing and advancing while the app stayed on the track it was
  // showing when the instance went away — reported live 2026-09-07.
  it('keeps following the backend after the component that called init() is gone', async () => {
    const app = mount(AppLike)
    const playback = usePlaybackStore()
    const connect = useConnectStore()
    playback.setQueue([makeSong('a'), makeSong('b'), makeSong('c')], 0)

    app.unmount()
    connect.status = castingStatus(2, 42)
    await Promise.resolve()

    expect(playback.localPosition).toBe(42)
    expect(playback.isPlaying).toBe(true)
  })

  it('counts a song connect started over by itself as another listen', async () => {
    // Under repeat-one connect replays the song with no word from the app:
    // the same id again, and only song_starts says it is a new play.
    mount(AppLike)
    const playback = usePlaybackStore()
    const connect = useConnectStore()
    const scrobble = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      scrobble,
    } as unknown as SubsonicClient)
    playback.setQueue([makeSong('a', { duration: 300 })], 0)
    const tick = (songStarts: number, elapsed: number) => {
      connect.status = { ...castingStatus(0, elapsed), song_starts: songStarts }
    }

    tick(7, 200)
    tick(7, 210)
    await Promise.resolve()
    expect(scrobble.mock.calls.filter(([, submission]) => submission)).toHaveLength(1)

    tick(8, 220)
    await Promise.resolve()
    expect(scrobble.mock.calls.filter(([, submission]) => submission)).toHaveLength(2)
  })

  it('leaves counting to a connect that counts casts, and follows it', async () => {
    mount(AppLike)
    const playback = usePlaybackStore()
    const connect = useConnectStore()
    const scrobble = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      scrobble,
    } as unknown as SubsonicClient)
    playback.setQueue([makeSong('a', { duration: 300, playCount: 4 })], 0)
    runtime.scrobbledSongId = null
    const tick = async (elapsed: number, counted: boolean) => {
      connect.status = { ...castingStatus(0, elapsed), play_counted: counted }
      await flushPromises()
    }

    await tick(200, false)
    expect(runtime.scrobbledSongId).toBeNull()
    await tick(210, true)
    await tick(212, true)

    expect(scrobble).not.toHaveBeenCalled()
    // What a skip and a song coming back to this device go by.
    expect(runtime.scrobbledSongId).toBe('a')
    expect(playback.currentSong?.playCount).toBe(5)
  })

  it('adds no play to a song that was counted before this window opened', async () => {
    mount(AppLike)
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('opened-late', { duration: 300, playCount: 4 })], 0)
    const status = castingStatus(0, 210)
    useConnectStore().status = {
      ...status,
      current_song: { ...status.current_song!, id: 'opened-late' },
      queue: ['opened-late'],
      play_counted: true,
    }
    await flushPromises()
    expect(playback.currentSong?.playCount).toBe(4)
    expect(runtime.scrobbledSongId).toBe('opened-late')
  })

  it('counts no song this window slept through by the position of a later one', async () => {
    mount(AppLike)
    const playback = usePlaybackStore()
    const connect = useConnectStore()
    const scrobble = vi.fn().mockResolvedValue(undefined)
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      scrobble,
    } as unknown as SubsonicClient)
    const songs = ['a', 'b', 'c'].map((id) => makeSong(id, { duration: 300 }))
    playback.setQueue(songs, 0)
    const tick = async (elapsed: number) => {
      connect.status = {
        ...castingStatus(2, elapsed),
        current_song: songs[2] as unknown as ConnectStatus['current_song'],
        queue: songs.map(({ id }) => id),
        song_starts: 9,
      }
      await flushPromises()
    }

    await tick(200)
    await tick(202)

    const counted = scrobble.mock.calls.filter(([, submission]) => submission)
    expect(counted.map(([id]) => id)).toEqual(['c'])
  })

  // Position and song used to arrive a render apart, so Now Playing drew the
  // old song at 0:00 in between and rebuilt the next song's card.
  it.each([
    ['the same queue', ['a', 'b']],
    ['a queue connect has topped up', ['a', 'b', 'new']],
  ])('moves on to the next song and its position in one render, with %s', async (_, queue) => {
    mount(AppLike)
    const playback = usePlaybackStore()
    const connect = useConnectStore()
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
      scrobble: vi.fn().mockResolvedValue(undefined),
      getSong: vi.fn(() => new Promise(() => {})),
    } as unknown as SubsonicClient)
    const songs = [makeSong('a', { duration: 300 }), makeSong('b', { duration: 200 })]
    playback.setQueue(songs, 0)
    const tick = (index: number, elapsed: number, ids: string[]) => {
      connect.status = {
        ...castingStatus(index, elapsed),
        queue: ids,
        original_queue: ids,
        current_song: songs[index] as unknown as ConnectStatus['current_song'],
      }
    }
    tick(0, 295, ['a', 'b'])
    await flushPromises()

    const rendered: string[] = []
    watch(
      () => `${playback.currentSong?.id} ${playback.localPosition < 10 ? 'start' : 'end'}`,
      (state) => rendered.push(state),
      { flush: 'post' },
    )
    tick(1, 1, queue)
    await flushPromises()

    expect(rendered).toEqual(['b start'])
  })
})
