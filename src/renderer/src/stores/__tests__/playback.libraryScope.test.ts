import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAutoplayStore } from '../autoplay'
import { useAudioMuseStore } from '../audiomuse'
import { useLibraryStore } from '../library'
import { useLibraryFoldersStore } from '../libraryFolders'
import { usePlaybackStore } from '../playback'
import { getAudioMuseStatus, sonicMix } from '@/services/connect/audiomuse'
import { emitter } from '@/emitter'
import type { SubsonicClient } from '@/services/subsonic/client'
import { makeSong } from './fixtures'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/audiomuse', () => ({
  getAudioMuseStatus: vi.fn(),
  sonicMix: vi.fn(),
  sonicPath: vi.fn(),
  sonicMood: vi.fn(),
  sonicTheme: vi.fn(),
}))

/** Radio and Autoplay within the selected libraries (#108): the server
 * cannot narrow similar songs, so its answer is filtered - strictly. */

const official = (id: string) => makeSong(id, { albumId: 'al-official' })
const live = (id: string) => makeSong(id, { albumId: 'al-live' })

let similar: ReturnType<typeof vi.fn>

function stubMediaServer(songs: ReturnType<typeof makeSong>[]): void {
  similar = vi.fn().mockResolvedValue({ songs, plexPassRequired: false })
  vi.spyOn(useLibraryStore(), 'client').mockReturnValue({
    getSimilarSongs2: similar,
  } as unknown as SubsonicClient)
}

function onlyOfficial(): void {
  const folders = useLibraryFoldersStore()
  folders.setFolders([
    { id: '1', name: 'Official' },
    { id: '2', name: 'Live' },
  ])
  folders.adopt(['1'])
  useLibraryStore().folderMembership = [
    { id: '1', albumIds: ['al-official'], artistIds: [] },
    { id: '2', albumIds: ['al-live'], artistIds: [] },
  ]
}

beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
  vi.restoreAllMocks()
  vi.mocked(sonicMix).mockReset()
  vi.mocked(getAudioMuseStatus).mockResolvedValue({ available: false, reason: 'not-configured' })
  useAutoplayStore().enabled = true
  onlyOfficial()
})

afterEach(() => {
  emitter.all.clear()
  vi.useRealTimers()
})

describe('Song Radio', () => {
  it('plays only what is in the selected libraries', async () => {
    stubMediaServer([official('a'), live('b'), official('c')])
    const playback = usePlaybackStore()
    const played = vi.spyOn(playback, 'playSongList').mockResolvedValue(undefined)

    await playback.startSongRadio(live('seed'))

    expect(played.mock.calls[0]?.[0].map((s) => s.id)).toEqual(['seed', 'a', 'c'])
  })

  it('says so instead of starting when nothing similar is in there', async () => {
    stubMediaServer([live('a'), live('b')])
    const playback = usePlaybackStore()
    const played = vi.spyOn(playback, 'playSongList').mockResolvedValue(undefined)
    const toasts: unknown[] = []
    emitter.on('toast', (toast) => toasts.push(toast))

    await playback.startSongRadio(official('seed'))

    expect(played).not.toHaveBeenCalled()
    expect(toasts).toHaveLength(1)
  })

  it('asks the media server when AudioMuse found nothing in the selection', async () => {
    const audiomuse = useAudioMuseStore()
    audiomuse.status = { available: true, version: '3.7.4', server: 'Navidrome' }
    audiomuse.checkedAt = Date.now()
    vi.mocked(sonicMix).mockResolvedValue([live('x')])
    stubMediaServer([official('m')])
    const playback = usePlaybackStore()
    const played = vi.spyOn(playback, 'playSongList').mockResolvedValue(undefined)

    await playback.startSongRadio(official('seed'))

    expect(played.mock.calls[0]?.[0].map((s) => s.id)).toEqual(['seed', 'm'])
  })
})

describe('Autoplay', () => {
  it('queues only songs from the selected libraries', async () => {
    stubMediaServer([live('x'), official('y')])
    const playback = usePlaybackStore()
    playback.setQueue([official('a')], 0)

    await playback.maybeAutoplay()

    expect(playback.queue.map((song) => song.id)).toEqual(['a', 'y'])
  })
})
