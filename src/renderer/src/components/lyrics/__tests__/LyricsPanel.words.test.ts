// The line being sung lights up word by word, where the lyrics time them.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { useLyricsStore } from '@/stores/lyrics'
import { makeSong } from '@/stores/__tests__/fixtures'
import LyricsPanel from '../LyricsPanel.vue'
import { provideLyricsSource } from './sourceFixture'

describe('LyricsPanel word by word', () => {
  let wrapper: VueWrapper

  beforeEach(() => {
    vi.useFakeTimers()
    setActivePinia(createPinia())
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a')], 0)
    playback.localPosition = 10
    playback.isPlaying = true
    const lyrics = useLyricsStore()
    vi.spyOn(lyrics, 'ensureLoaded').mockResolvedValue()
    lyrics.$patch({
      songId: 'a',
      synced: true,
      lines: [
        {
          time: 10,
          text: 'oh no yes',
          words: [
            { from: 0, time: 10 },
            { from: 3, time: 10.1 },
            { from: 6, time: 12 },
          ],
        },
        { time: 20, text: 'no times here' },
      ],
    })
    wrapper = mount(LyricsPanel, {
      global: { plugins: [createVuetify(), i18n], provide: provideLyricsSource() },
    })
  })

  afterEach(() => {
    wrapper.unmount()
    vi.useRealTimers()
  })

  const active = () => wrapper.get('.lyrics-panel__line--active')
  const ahead = () => active().findAll('.lyrics-panel__word--ahead').length

  it('goes on between the steps of the position, and stops with the music', async () => {
    expect(active().text()).toBe('oh no yes')
    expect(ahead()).toBe(2)
    await vi.advanceTimersByTimeAsync(150)
    expect(ahead()).toBe(1)
    const playback = usePlaybackStore()
    playback.localPosition = 11.8
    playback.isPlaying = false
    await vi.advanceTimersByTimeAsync(500)
    expect(ahead()).toBe(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not count a pause as singing', async () => {
    const playback = usePlaybackStore()
    playback.localPosition = 11.2
    await vi.advanceTimersByTimeAsync(50)
    playback.isPlaying = false
    await vi.advanceTimersByTimeAsync(10_000)
    playback.isPlaying = true
    await vi.advanceTimersByTimeAsync(100)
    expect(ahead()).toBe(1)
  })

  it('follows a seek while paused, and the timing the listener corrected', async () => {
    const playback = usePlaybackStore()
    playback.isPlaying = false
    playback.localPosition = 13
    await vi.advanceTimersByTimeAsync(0)
    expect(ahead()).toBe(0)
    useLyricsStore().offset = 2
    await vi.advanceTimersByTimeAsync(0)
    expect(ahead()).toBe(1)
  })

  it('shows a line without word times as it always did', async () => {
    usePlaybackStore().localPosition = 21
    await vi.advanceTimersByTimeAsync(0)
    expect(active().text()).toBe('no times here')
    expect(active().find('span').exists()).toBe(false)
  })

  it('leaves no frame running behind', async () => {
    wrapper.unmount()
    // What was asked for once, for the scrolling, is through by then.
    await vi.advanceTimersByTimeAsync(50)
    expect(vi.getTimerCount()).toBe(0)
  })
})
