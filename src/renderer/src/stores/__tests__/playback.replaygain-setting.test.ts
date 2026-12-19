import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { clearPersistedPlayback, usePlaybackStore } from '../playback'
import { getAudioEngine } from '@/services/audioEngine'
import { pushAccountSettings } from '@/services/connect/accountSettings'
import { sanitizeReplayGain } from '@/services/playback/replayGainSetting'

vi.mock('@/services/audioEngine', () => ({ getAudioEngine: vi.fn() }))
vi.mock('@/services/mediaSession', () => ({
  initMediaSession: vi.fn(),
  reassertActionHandlers: vi.fn(),
}))
vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const engine = { setVolume: vi.fn(), setReplayGain: vi.fn(), stop: vi.fn() }

describe('the ReplayGain setting', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
    vi.mocked(getAudioEngine).mockReturnValue(
      engine as unknown as ReturnType<typeof getAudioEngine>,
    )
  })

  it('is kept and synced to the account', async () => {
    const playback = usePlaybackStore()

    playback.setReplayGainMode('album')
    await vi.waitFor(() => expect(pushAccountSettings).toHaveBeenCalledTimes(1))
    playback.setReplayGainPreamp(6)

    await vi.waitFor(() =>
      expect(pushAccountSettings).toHaveBeenCalledWith({
        replayGain: { mode: 'album', preamp: 6 },
      }),
    )
    playback.replayGainMode = 'off'
    playback.reloadAccountScoped()
    expect(playback.replayGainMode).toBe('album')
    expect(playback.replayGainPreamp).toBe(6)
  })

  it('survives signing out, which drops the resume snapshot', () => {
    const playback = usePlaybackStore()
    playback.setReplayGainMode('song')

    clearPersistedPlayback()
    playback.resetForLogout()
    playback.reloadAccountScoped()

    expect(playback.replayGainMode).toBe('song')
  })

  it('takes over the choice from the resume snapshot it used to live in', () => {
    localStorage.setItem(
      'beacon.playback',
      JSON.stringify({ queue: [], replayGainMode: 'album', replayGainPreamp: 3 }),
    )
    const playback = usePlaybackStore()

    playback.reloadAccountScoped()
    // The snapshot's next save leaves it out.
    playback.persistNow()
    playback.reloadAccountScoped()

    expect(playback.replayGainMode).toBe('album')
    expect(playback.replayGainPreamp).toBe(3)
  })

  it('applies what another device chose, and does nothing when that is already in use', () => {
    const playback = usePlaybackStore()

    playback.adoptReplayGain({ mode: 'song', preamp: 4 })
    expect(playback.replayGainMode).toBe('song')
    expect(engine.setReplayGain).toHaveBeenCalledTimes(1)

    // Pulled again on every return to the window.
    playback.adoptReplayGain({ mode: 'song', preamp: 4 })
    expect(engine.setReplayGain).toHaveBeenCalledTimes(1)
  })

  it('reads a damaged or older value as something it can play', () => {
    expect(sanitizeReplayGain({ mode: 'track', preamp: 2 })).toEqual({ mode: 'song', preamp: 2 })
    expect(sanitizeReplayGain({ mode: 'loud', preamp: 'x' })).toEqual({ mode: 'off', preamp: 0 })
    expect(sanitizeReplayGain({ mode: 'album', preamp: 99 }).preamp).toBe(12)
    expect(sanitizeReplayGain(null)).toEqual({ mode: 'off', preamp: 0 })
  })
})
