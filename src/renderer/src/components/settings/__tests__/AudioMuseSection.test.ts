import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import {
  getAudioMuseSettings,
  getAudioMuseStatus,
  saveAudioMuseSettings,
} from '@/services/connect/audiomuse'
import { ConnectApiError } from '@/services/connect/http'
import AudioMuseSection from '../AudioMuseSection.vue'

vi.mock('@/services/connect/audiomuse', () => ({
  getAudioMuseSettings: vi.fn(),
  saveAudioMuseSettings: vi.fn(),
  getAudioMuseStatus: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const NOTHING = {
  url: '',
  urlFromServer: false,
  key: { configured: false, fromServer: false },
}
const LENT = {
  url: 'http://audiomuse.local:8000',
  urlFromServer: true,
  key: { configured: true, fromServer: true },
}

function mountSection() {
  return mount(AudioMuseSection, {
    global: { plugins: [vuetify, i18n], mocks: { $emitter: emitter } },
  })
}

describe('AudioMuseSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getAudioMuseSettings).mockReset().mockResolvedValue(NOTHING)
    vi.mocked(getAudioMuseStatus)
      .mockReset()
      .mockResolvedValue({ available: false, reason: 'not-configured' })
  })

  it('shows what a sync with the paired server brought, without reopening Settings', async () => {
    const wrapper = mountSection()
    await flushPromises()

    vi.mocked(getAudioMuseSettings).mockResolvedValue(LENT)
    vi.mocked(getAudioMuseStatus).mockResolvedValue({ available: true, version: '3.7.4' })
    emitter.emit('serverLinkSynced')
    await flushPromises()

    expect((wrapper.get('input').element as HTMLInputElement).value).toBe(LENT.url)
    expect(getAudioMuseStatus).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('asks for the token again when the address moves', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const toast = vi.fn()
    emitter.on('toast', toast)
    const wrapper = mountSection()
    await flushPromises()
    vi.mocked(saveAudioMuseSettings).mockRejectedValue(
      new ConnectApiError('', { detail: 'key_required' }, 422),
    )
    await wrapper.get('input').setValue('http://elsewhere')
    await wrapper.get('input').trigger('keyup.enter')
    await flushPromises()
    expect(toast.mock.calls[0]![0].message).toBe(i18n.global.t('settings.audiomuseKeyRequired'))
    emitter.off('toast', toast)
    wrapper.unmount()
  })

  it('leaves an address being typed alone', async () => {
    const wrapper = mountSection()
    await flushPromises()
    await wrapper.get('input').setValue('http://typing')

    vi.mocked(getAudioMuseSettings).mockResolvedValue(LENT)
    emitter.emit('serverLinkSynced')
    await flushPromises()

    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('http://typing')
    wrapper.unmount()
  })

  it('says it at each field where only the address is lent', async () => {
    vi.mocked(getAudioMuseSettings).mockResolvedValue({
      ...LENT,
      key: { ...LENT.key, fromServer: false },
    })
    const wrapper = mountSection()
    await flushPromises()

    expect(wrapper.find('.section-head .setting-scopes').exists()).toBe(false)
    const marks = wrapper.findAll('.setting-scopes button').map((b) => b.attributes('aria-label'))
    expect(marks).toEqual([
      i18n.global.t('settings.scope.lent'),
      i18n.global.t('settings.scope.everyone'),
    ])
    wrapper.unmount()
  })

  it('says that an address the paired server lends comes from there, not from this device', async () => {
    ;(window as unknown as { api: unknown }).api = {}
    try {
      vi.mocked(getAudioMuseSettings).mockResolvedValue(LENT)
      const wrapper = mountSection()
      await flushPromises()

      const marks = wrapper.findAll('.setting-scopes button').map((b) => b.attributes('aria-label'))
      expect(marks).toEqual([i18n.global.t('settings.scope.lent')])
      wrapper.unmount()
    } finally {
      delete (window as unknown as { api?: unknown }).api
    }
  })
})
