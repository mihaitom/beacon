import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { useLyricsStore } from '@/stores/lyrics'
import type { LyricSearchResult } from '@/services/connect/types'
import LyricsCandidateList from '../LyricsCandidateList.vue'
import { makeSong } from '@/stores/__tests__/fixtures'

const vuetify = createVuetify({ components, directives })

function candidate(
  id: string,
  name: string,
  fields: Partial<LyricSearchResult> = {},
): LyricSearchResult {
  return {
    id,
    name,
    artist: 'Some Artist',
    source: 'lrclib',
    score: 0.1,
    duration: 180,
    isSync: true,
    ...fields,
  }
}

/** Picking a match is the one interaction this list has, and the state it
 * leaves behind is shared with whatever container is showing it. */
describe('LyricsCandidateList', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    usePlaybackStore().setQueue([makeSong('a', { duration: 180 })], 0)
  })

  function mountList() {
    const lyrics = useLyricsStore()
    lyrics.candidates = { lrclib: [candidate('1', 'First'), candidate('2', 'Second')] }
    lyrics.candidatesLoading = false
    return mount(LyricsCandidateList, { global: { plugins: [vuetify, i18n] } })
  }

  it('tells its container to close when a match is picked', async () => {
    // Without this the picker stayed up after a pick. It used to then
    // show "No other matches found.", because selecting emptied the list;
    // the list is held now, but a picker that ignores the tap is still
    // wrong.
    const lyrics = useLyricsStore()
    vi.spyOn(lyrics, 'selectCandidate').mockResolvedValue()
    const wrapper = mountList()

    await wrapper.findAll('.lyrics-candidates__card')[1]!.trigger('click')

    expect(wrapper.emitted('select')).toHaveLength(1)
    expect(lyrics.selectCandidate).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'a' }),
      'lrclib',
      '2',
    )
  })

  it('shows the match in use even where it would be folded away', async () => {
    const lyrics = useLyricsStore()
    const wrapper = mountList()
    const fitting = Array.from({ length: 6 }, (_, i) => candidate(`f${i}`, `Fits ${i}`))
    const live = candidate('live', 'Live take', { duration: 300 })
    lyrics.candidates = { lrclib: [...fitting, live] }
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).not.toContain('Fits 5')
    expect(wrapper.text()).not.toContain('Live take')

    lyrics.$patch({ source: 'lrclib', remoteId: 'f5' })
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toContain('Fits 5')

    lyrics.$patch({ remoteId: 'live' })
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toContain('Live take')
  })

  it('does not fold away what does not fit when there is nothing else', async () => {
    const wrapper = mountList()
    useLyricsStore().candidates = { lrclib: [candidate('live', 'Live take', { duration: 300 })] }
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toContain('Live take')
  })

  it('offers no lyrics at all, and the way back', async () => {
    const lyrics = useLyricsStore()
    const off = vi.spyOn(lyrics, 'turnOff').mockReturnValue()
    const on = vi.spyOn(lyrics, 'turnOnAgain').mockResolvedValue()
    const wrapper = mountList()
    lyrics.candidates = {}

    await wrapper.find('.lyrics-candidates__off').trigger('click')
    expect(off).toHaveBeenCalledWith(expect.objectContaining({ id: 'a' }))
    lyrics.$patch({ source: 'none', remoteId: 'none' })
    await wrapper.vm.$nextTick()
    await wrapper.find('.lyrics-candidates__off').trigger('click')
    expect(on).toHaveBeenCalledWith(expect.objectContaining({ id: 'a' }))
    expect(off).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('select')).toHaveLength(2)
  })

  it('still says so when a search genuinely came back empty', () => {
    const lyrics = useLyricsStore()
    lyrics.candidates = {}
    lyrics.candidatesLoading = false

    const wrapper = mount(LyricsCandidateList, { global: { plugins: [vuetify, i18n] } })

    expect(wrapper.text()).toContain('No other matches found.')
  })
})
