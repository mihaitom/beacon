// The lyrics tools without hover: behind a button, and away again once
// somebody goes on reading.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { useLyricsStore } from '@/stores/lyrics'
import LyricsPanel from '../LyricsPanel.vue'
import { provideLyricsSource } from './sourceFixture'
import { makeSong } from '@/stores/__tests__/fixtures'

const vuetify = createVuetify({ components, directives })

describe('LyricsPanel tools on a touch screen', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    usePlaybackStore().setQueue([makeSong('a'), makeSong('b')], 0)
    const lyrics = useLyricsStore()
    vi.spyOn(lyrics, 'ensureLoaded').mockResolvedValue()
    lyrics.$patch({
      songId: 'a',
      synced: true,
      lines: [
        { time: 0, text: 'one' },
        { time: 4, text: 'two' },
      ],
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  function mountPanel(mobile = true) {
    const wrapper = mount(LyricsPanel, {
      props: { mobile },
      global: { plugins: [vuetify, i18n], provide: provideLyricsSource() },
    })
    return {
      wrapper,
      shown: () => wrapper.classes('lyrics-panel--tools-shown'),
      button: () => wrapper.find('.lyrics-panel__tools-btn'),
      resume: () => wrapper.find('.lyrics-panel__float-resume'),
      scroll: () => wrapper.get('.lyrics-panel__scroll').trigger('touchmove'),
    }
  }

  it('opens them with the button and closes them with theirs', async () => {
    const { wrapper, shown, button } = mountPanel()
    expect(shown()).toBe(false)

    await button().trigger('click')
    expect(shown()).toBe(true)
    expect(button().exists()).toBe(false)

    await wrapper.get('.lyrics-panel__close-btn').trigger('click')
    expect(shown()).toBe(false)
    expect(button().exists()).toBe(true)
  })

  it('puts them away when the lyrics are scrolled, with the way back beside the button', async () => {
    const { shown, button, resume, scroll } = mountPanel()
    await button().trigger('click')

    await scroll()
    expect(shown()).toBe(false)
    expect(button().exists()).toBe(true)

    await resume().trigger('click')
    expect(resume().exists()).toBe(false)
  })

  it('puts them away for lyrics without times too, which have no way back', async () => {
    useLyricsStore().synced = false
    const { shown, button, resume, scroll } = mountPanel()
    await button().trigger('click')

    await scroll()

    expect(shown()).toBe(false)
    expect(resume().exists()).toBe(false)
  })

  it('leaves them while a line is looked for to calibrate with', async () => {
    const { wrapper, shown, button, scroll } = mountPanel()
    await button().trigger('click')
    await wrapper.get('.mdi-target').trigger('click')

    await scroll()
    expect(shown()).toBe(true)

    await wrapper.get('.lyrics-panel__line').trigger('click')
    expect(shown()).toBe(true)
  })

  it('closes them for the next song', async () => {
    const { wrapper, shown, button } = mountPanel()
    await button().trigger('click')

    usePlaybackStore().setQueue([makeSong('b')], 0)
    useLyricsStore().songId = 'b'
    await wrapper.vm.$nextTick()

    expect(shown()).toBe(false)
  })

  it('has them open where there are no lyrics, with nothing to close', () => {
    useLyricsStore().lines = []
    const { wrapper, shown, button } = mountPanel()

    expect(shown()).toBe(true)
    expect(button().exists()).toBe(false)
    expect(wrapper.find('.lyrics-panel__close-btn').exists()).toBe(false)
  })

  it.each([
    [true, false],
    [false, true],
  ])('in the desktop layout, hover %s: a button %s', (hover, expected) => {
    vi.stubGlobal('matchMedia', () => ({ matches: hover }))

    expect(mountPanel(false).button().exists()).toBe(expected)
  })
})
