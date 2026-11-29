import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useUpdateStore } from '@/stores/update'
import AboutSection from '../AboutSection.vue'

const vuetify = createVuetify({ components, directives })

function mountSection(shown = true) {
  return mount(AboutSection, {
    props: { shown },
    global: { plugins: [vuetify, i18n], stubs: { PrivacyDialog: true } },
  })
}

/** Showing the update notice is what puts the dot on the settings button
 * out. Every Settings tab stays mounted, so only the tab in front counts. */
describe('AboutSection and the settings dot', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('puts the dot out when it shows an update', () => {
    const update = useUpdateStore()
    update.available = true
    update.latestVersion = '2.0.0'

    mountSection()

    expect(update.unseen).toBe(false)
  })

  it('puts it out for an answer that only arrives while it is open', async () => {
    const update = useUpdateStore()
    const wrapper = mountSection()

    update.available = true
    update.latestVersion = '2.0.0'
    await wrapper.vm.$nextTick()

    expect(update.unseen).toBe(false)
  })

  it('leaves the dot on while another tab is in front', () => {
    const update = useUpdateStore()
    update.available = true
    update.latestVersion = '2.0.0'

    mountSection(false)

    expect(update.unseen).toBe(true)
  })

  it('puts it out once its tab comes to the front', async () => {
    const update = useUpdateStore()
    update.available = true
    update.latestVersion = '2.0.0'
    const wrapper = mountSection(false)

    await wrapper.setProps({ shown: true })

    expect(update.unseen).toBe(false)
  })
})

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
