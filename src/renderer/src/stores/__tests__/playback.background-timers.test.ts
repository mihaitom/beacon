import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { usePlaybackStore } from '../playback'
import { useRadioMetadataStore } from '../radioMetadata'

describe('the radio title while the window is hidden', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    setActivePinia(createPinia())
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('is not asked for, and is refreshed as soon as it is shown again', () => {
    const poll = vi.spyOn(useRadioMetadataStore(), 'poll').mockImplementation(() => {})
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    usePlaybackStore().startBackgroundTimers()

    vi.advanceTimersByTime(60_000)
    expect(poll).not.toHaveBeenCalled()

    visibility.mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    expect(poll).toHaveBeenCalledOnce()
  })
})
