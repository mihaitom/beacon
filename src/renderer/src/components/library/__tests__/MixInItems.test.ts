import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { useTransitionsStore } from '@/stores/transitions'
import { makeSong } from '@/stores/__tests__/fixtures'
import MixInItems from '../MixInItems.vue'

const Item = {
  props: { disabled: Boolean },
  template: '<button :disabled="disabled"><slot /></button>',
}

describe('MixInItems', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    const playback = usePlaybackStore()
    playback.setQueue([makeSong('a'), makeSong('b')], 0)
    playback.isPlaying = true
  })

  const mounted = (queueIndex = -1) =>
    mount(MixInItems, {
      props: { queueIndex },
      global: { plugins: [i18n], stubs: { VListItem: Item, VIcon: true } },
    })

  it('is not there without Crossfade', () => {
    expect(mounted().find('button').exists()).toBe(false)
  })

  it('says which of the two was picked, and offers neither for the song playing', async () => {
    useTransitionsStore().$patch({ mode: 'crossfade' })
    const wrapper = mounted(1)
    for (const button of wrapper.findAll('button')) await button.trigger('click')
    expect(wrapper.emitted('mix-in')).toEqual([['crossfade'], ['beatmix']])
    const current = mounted(0).findAll('button')
    expect(current.every((button) => button.attributes('disabled') !== undefined)).toBe(true)
  })
})
