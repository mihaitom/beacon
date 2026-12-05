import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useUpdateStore } from '@/stores/update'
import AboutSection from '../AboutSection.vue'

const vuetify = createVuetify({ components, directives })

describe('AboutSection and the help', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('opens the FAQ on what Beacon can do, its first entry', async () => {
    const emit = vi.fn()
    const wrapper = mount(AboutSection, {
      global: {
        plugins: [vuetify, i18n],
        stubs: { PrivacyDialog: true },
        mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
      },
    })
    const faq = wrapper
      .findAll('button')
      .find((button) => button.text() === i18n.global.t('help.faq'))!
    await faq.trigger('click')
    expect(emit).toHaveBeenCalledWith('openHelp', 'features')
  })
})

describe('AboutSection and the update channel', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  afterEach(() => {
    delete window.api
  })

  function mountSection() {
    return mount(AboutSection, {
      global: {
        plugins: [vuetify, i18n],
        stubs: { PrivacyDialog: true },
        mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
      },
    })
  }

  it('lets the desktop app switch to development builds', async () => {
    window.api = { updater: { download: vi.fn() } } as unknown as Window['api']
    const setChannel = vi.spyOn(useUpdateStore(), 'setChannel').mockResolvedValue()

    await mountSection().findComponent({ name: 'VSelect' }).setValue('dev')

    expect(setChannel).toHaveBeenCalledWith('dev')
  })

  it('offers no channel in the web build, which is updated where it runs', () => {
    expect(mountSection().findComponent({ name: 'VSelect' }).exists()).toBe(false)
  })
})
