import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { useAudioMuseStore } from '@/stores/audiomuse'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { getSonicMoods, getSonicThemes, sonicMix } from '@/services/connect/audiomuse'
import { makeSong } from '@/stores/__tests__/fixtures'
import { sonicHomeShelvesMixin } from '../sonicHomeShelves'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/connect/audiomuse', () => ({
  getAudioMuseStatus: vi.fn().mockResolvedValue({ available: false, reason: 'not-configured' }),
  getSonicMoods: vi.fn(),
  getSonicThemes: vi.fn(),
  sonicMix: vi.fn(),
}))

const Host = { mixins: [sonicHomeShelvesMixin], template: '<div />' }

function played(count: number) {
  return Array.from({ length: count }, (_, i) => makeSong(`top${i}`, { playCount: 100 - i }))
}

function audiomuseAnswers() {
  const store = useAudioMuseStore()
  store.status = { available: true }
  store.checkedAt = Date.now()
}

function mountHome() {
  return mount(Host, { global: { plugins: [i18n] } })
}

type HomeVm = {
  soundsLikeYouSongs: { id: string }[]
  sonicMoods: string[]
  loadSoundsLikeYou(): Promise<void>
  sonicThemes: string[]
  homeMixTiles: { kind: string; item: string }[]
  playHomeMix(kind: 'mood' | 'theme', item: string): Promise<void>
  homeMixPlaying: string | null
  heroCanStartDiscovery: boolean
  heroDiscoveryLoading: boolean
  onHeroDiscoveryRadio(): Promise<void>
}

describe("Home's AudioMuse rows", () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(sonicMix)
      .mockReset()
      .mockResolvedValue([makeSong('new')])
    vi.mocked(getSonicMoods).mockReset().mockResolvedValue(['sad', 'happy'])
    vi.mocked(getSonicThemes).mockReset().mockResolvedValue(['city'])
  })

  it('blends a few of the most played songs, never offering them back', async () => {
    audiomuseAnswers()
    useLibraryStore().allSongs = played(15)
    const vm = mountHome().vm as unknown as HomeVm
    await flushPromises()

    const request = vi.mocked(sonicMix).mock.calls[0]![0]
    const top = played(15).map((s) => s.id)
    expect(request.method).toBe('blend')
    expect(request.add.length).toBeLessThan(top.length)
    expect(request.add.every((item) => top.includes(item.id))).toBe(true)
    expect(request.exclude).toEqual(top)
    expect(vm.soundsLikeYouSongs.map((s) => s.id)).toEqual(['new'])
  })

  it('draws its seeds from what was played lately', async () => {
    audiomuseAnswers()
    const now = Date.now()
    const recent = played(5).map((s, i) => ({
      ...s,
      albumId: `recent${i}`,
      lastPlayed: new Date(now).toISOString(),
    }))
    // Unplayed for years: a weight of about 2^-36 against the recent ones' 1.
    // Fifteen of them, played more, push the recent ones out of Home's top
    // songs row - they are only reachable through the larger seed pool.
    const old = Array.from({ length: 15 }, (_, i) =>
      makeSong(`old${i}`, {
        albumId: `old${i}`,
        playCount: 200 - i,
        lastPlayed: new Date(now - 3 * 365 * 24 * 60 * 60 * 1000).toISOString(),
      }),
    )
    useLibraryStore().allSongs = [...old, ...recent]
    mountHome()
    await flushPromises()

    const seeds = vi.mocked(sonicMix).mock.calls[0]![0].add.map((item) => item.id)
    expect(seeds.sort()).toEqual(recent.map((s) => s.id).sort())
  })

  it('waits for the play counts when AudioMuse answers first', async () => {
    audiomuseAnswers()
    mountHome()
    await flushPromises()
    expect(sonicMix).not.toHaveBeenCalled()

    useLibraryStore().allSongs = played(3)
    await flushPromises()
    expect(sonicMix).toHaveBeenCalledTimes(1)
  })

  it('asks nothing without AudioMuse', async () => {
    useLibraryStore().allSongs = played(15)
    mountHome()
    await flushPromises()
    expect(sonicMix).not.toHaveBeenCalled()
    expect(getSonicMoods).not.toHaveBeenCalled()
    expect(getSonicThemes).not.toHaveBeenCalled()
  })

  it('shows an empty shelf rather than an old one when the blend fails', async () => {
    audiomuseAnswers()
    useLibraryStore().allSongs = played(15)
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const vm = mountHome().vm as unknown as HomeVm
    await flushPromises()

    vi.mocked(sonicMix).mockRejectedValue(new Error('503'))
    await vm.loadSoundsLikeYou()
    expect(vm.soundsLikeYouSongs).toEqual([])
  })

  it('offers the moods it has a name for, in its own order', async () => {
    audiomuseAnswers()
    vi.mocked(getSonicMoods).mockResolvedValue(['sad', 'grumpy', 'happy'])
    const vm = mountHome().vm as unknown as HomeVm
    await flushPromises()
    expect(vm.sonicMoods).toEqual(['happy', 'sad'])
  })

  it('marks the mood the queue was started from, until something else plays', () => {
    const playback = usePlaybackStore()
    const vm = mountHome().vm as unknown as HomeVm
    playback.setQueue([makeSong('m1'), makeSong('m2')], 0)
    playback.homeMix = 'theme:city'
    expect(vm.homeMixPlaying).toBe('theme:city')

    playback.setQueue([makeSong('m1')], 0)
    expect(vm.homeMixPlaying).toBeNull()
  })

  it('offers the themes AudioMuse can answer', async () => {
    audiomuseAnswers()
    const vm = mountHome().vm as unknown as HomeVm
    await flushPromises()
    expect(vm.sonicThemes).toEqual(['city'])
    // One section: the moods first, then the themes.
    expect(vm.homeMixTiles).toEqual([
      { kind: 'mood', item: 'happy' },
      { kind: 'mood', item: 'sad' },
      { kind: 'theme', item: 'city' },
    ])
  })

  it('plays a theme through the theme mix', async () => {
    audiomuseAnswers()
    const theme = vi.spyOn(usePlaybackStore(), 'startThemeMix').mockResolvedValue()
    const vm = mountHome().vm as unknown as HomeVm

    await vm.playHomeMix('theme', 'city')

    expect(theme).toHaveBeenCalledWith('city')
  })

  it('says so when a mood finds nothing', async () => {
    audiomuseAnswers()
    vi.spyOn(usePlaybackStore(), 'startMoodMix').mockRejectedValue(new Error('empty'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const toast = vi.fn()
    emitter.on('toast', toast)
    const vm = mountHome().vm as unknown as HomeVm

    await vm.playHomeMix('mood', 'sad')

    expect(toast).toHaveBeenCalledWith(expect.objectContaining({ level: 'error' }))
    emitter.off('toast', toast)
  })

  describe("the hero's Discovery Radio", () => {
    it('is offered for a library song only while AudioMuse answers', () => {
      const vm = mountHome().vm as unknown as HomeVm
      usePlaybackStore().setQueue([makeSong('seed')], 0)
      expect(vm.heroCanStartDiscovery).toBe(false)

      audiomuseAnswers()
      expect(vm.heroCanStartDiscovery).toBe(true)
    })

    it('starts from the song that is playing, with a spinner while it waits', async () => {
      audiomuseAnswers()
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('seed')], 0)
      let finish!: () => void
      const discovery = vi
        .spyOn(playback, 'startDiscoveryRadio')
        .mockReturnValue(new Promise<void>((resolve) => (finish = resolve)))
      const vm = mountHome().vm as unknown as HomeVm

      const started = vm.onHeroDiscoveryRadio()
      expect(vm.heroDiscoveryLoading).toBe(true)
      finish()
      await started

      expect(discovery).toHaveBeenCalledWith(expect.objectContaining({ id: 'seed' }))
      expect(vm.heroDiscoveryLoading).toBe(false)
    })

    it('says so when AudioMuse finds nothing', async () => {
      audiomuseAnswers()
      const playback = usePlaybackStore()
      playback.setQueue([makeSong('seed')], 0)
      vi.spyOn(playback, 'startDiscoveryRadio').mockRejectedValue(new Error('empty'))
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const toast = vi.fn()
      emitter.on('toast', toast)
      const vm = mountHome().vm as unknown as HomeVm

      await vm.onHeroDiscoveryRadio()

      expect(toast).toHaveBeenCalledWith(expect.objectContaining({ level: 'error' }))
      expect(vm.heroDiscoveryLoading).toBe(false)
      emitter.off('toast', toast)
    })
  })
})
