import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import DeviceFormatsSetting from '../DeviceFormatsSetting.vue'
import { useConnectStore } from '@/stores/connect'
import { useDeviceFormatsStore } from '@/stores/deviceFormats'
import { usePlaybackStore } from '@/stores/playback'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const vuetify = createVuetify({ components, directives })

function mountIt() {
  return mount(DeviceFormatsSetting, { global: { plugins: [vuetify, i18n] } })
}

describe('DeviceFormatsSetting', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('says so when no speaker has been found yet', () => {
    const wrapper = mountIt()
    expect(wrapper.text()).toContain(wrapper.vm.$t('settings.deviceFormatsNone'))
  })

  it('stores what was ticked for a found speaker', async () => {
    useConnectStore().devices = {
      airplay: [],
      chromecast: [],
      dlna: [{ name: 'Receiver' }],
      sonos: [],
    }
    const wrapper = mountIt()
    await wrapper.findComponent({ name: 'VSelect' }).vm.$emit('update:modelValue', ['flac'])
    expect(useDeviceFormatsStore().ticked({ type: 'dlna', name: 'Receiver' })).toEqual([
      'flac',
      'mp3',
    ])
  })

  it('locks MP3 in while something else is ticked, and frees it alone', () => {
    const receiver = { type: 'dlna' as const, name: 'Receiver' }
    useDeviceFormatsStore().set(receiver, ['flac', 'mp3'])
    const wrapper = mountIt()
    const mp3 = () =>
      (
        wrapper.findComponent({ name: 'VSelect' }).props('items') as {
          value: string
          props: { disabled: boolean }
        }[]
      ).find((item) => item.value === 'mp3')!
    expect(mp3().props.disabled).toBe(true)
  })

  it('says what everything else is converted to, unless a quality limit decides that', async () => {
    useDeviceFormatsStore().set({ type: 'dlna', name: 'Receiver' }, ['aac', 'mp3'])
    const wrapper = mountIt()
    const line = wrapper.vm.$t('settings.deviceFormatConvertsTo', { format: 'AAC 256 kbps' })
    expect(wrapper.text()).toContain(line)

    usePlaybackStore().castQuality = { format: 'mp3', bitrate: 192 }
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).not.toContain(line)
  })

  it('keeps a speaker with a choice listed while it is not around, so it can be undone', () => {
    useDeviceFormatsStore().set({ type: 'dlna', name: 'Receiver' }, ['mp3'])
    const wrapper = mountIt()
    expect(wrapper.text()).toContain('Receiver')
  })
})
