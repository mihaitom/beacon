import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { i18n } from '@/i18n'
import { usePlaybackStore } from '@/stores/playback'
import { makeSong } from '@/stores/__tests__/fixtures'
import FadeCountdown from '../FadeCountdown.vue'
import FadeStatus from '../FadeStatus.vue'

describe.each([
  ['FadeCountdown', FadeCountdown],
  ['FadeStatus', FadeStatus],
])('%s', (_name, component) => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  const mounted = () =>
    mount(component, {
      global: {
        plugins: [i18n],
        stubs: { VBtn: { template: '<button><slot /></button>' } },
      },
    })

  it('is not there without a song waiting, nor while connect is still asked', async () => {
    const playback = usePlaybackStore()
    const wrapper = mounted()
    expect(wrapper.find('button').exists()).toBe(false)
    playback.fadingOut = { song: makeSong('a'), startsIn: null }
    await wrapper.vm.$nextTick()
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('counts down to the picked song and starts it when pressed', async () => {
    const playback = usePlaybackStore()
    const start = vi.spyOn(playback, 'startPickedNow').mockResolvedValue()
    playback.setQueue([makeSong('b', { title: 'Picked' })], 0)
    playback.fadingOut = { song: makeSong('a'), startsIn: 11.2 }
    const wrapper = mounted()
    expect(wrapper.text()).toContain('12')
    expect(wrapper.html()).toContain('Picked')
    await wrapper.get('button').trigger('click')
    expect(start).toHaveBeenCalledOnce()
  })
})
