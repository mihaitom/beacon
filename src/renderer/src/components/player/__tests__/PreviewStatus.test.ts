import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { makeSong } from '@/stores/__tests__/fixtures'
import PreviewStatus from '../PreviewStatus.vue'
import { previewSong } from '@/services/playback/preview'

const vuetify = createVuetify({ components, directives })

function mountStatus() {
  return mount(PreviewStatus, { global: { plugins: [vuetify, i18n] } })
}

describe('PreviewStatus', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('is not there without a preview', () => {
    expect(mountStatus().find('button').exists()).toBe(false)
  })

  it('offers to play from the previewed song', async () => {
    const playback = usePlaybackStore()
    playback.preview = {
      songs: [makeSong('a'), makeSong('b')],
      picks: [0, 1],
      index: 1,
      resumeAt: 0,
      whole: true,
    }
    const play = vi.spyOn(playback, 'playFromPreview').mockResolvedValue()
    const wrapper = mountStatus()
    expect(wrapper.text()).toContain('2/2')
    await wrapper.get('button').trigger('click')
    expect(play).toHaveBeenCalled()
  })

  it('has nothing to play from while a missing track is previewed', () => {
    usePlaybackStore().preview = {
      songs: [makeSong('a'), previewSong('deezer:7', { title: 'Bonus', artist: 'Artist' })],
      picks: [0, 1],
      index: 1,
      resumeAt: 0,
      whole: true,
    }
    expect(mountStatus().find('button').exists()).toBe(false)
  })

  it('plays on just the song where there is no album or playlist', async () => {
    usePlaybackStore().preview = {
      songs: [makeSong('a')],
      picks: [0],
      index: 0,
      resumeAt: 0,
      whole: false,
    }
    const play = vi.spyOn(usePlaybackStore(), 'playFromPreview').mockResolvedValue()
    const wrapper = mountStatus()
    expect(wrapper.text()).toContain('1/1')
    expect(wrapper.find('button').text()).toContain(i18n.global.t('player.playWholeSong'))
    await wrapper.find('button').trigger('click')
    expect(play).toHaveBeenCalled()
  })

  it('credits the iTunes Store for its previews and links to the song', () => {
    const playback = usePlaybackStore()
    const show = (id: string) => {
      const song = previewSong(id, { title: 'Bonus', artist: 'Artist' })
      playback.queue = [song]
      playback.currentIndex = 0
      playback.preview = { songs: [song], picks: [0], index: 0, resumeAt: 0, whole: false }
      return mountStatus()
    }
    const wrapper = show('itunes:de:42')
    expect(wrapper.text()).toContain('iTunes')
    expect(wrapper.get('a').attributes('href')).toContain('/de/song/42')
    expect(show('deezer:42').find('a').exists()).toBe(false)
  })
})
