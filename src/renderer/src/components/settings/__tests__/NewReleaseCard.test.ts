import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useUpdateStore } from '@/stores/update'
import NewReleaseCard from '../NewReleaseCard.vue'

const vuetify = createVuetify({ components, directives })

function mountCard() {
  const emit = vi.fn()
  const wrapper = mount(NewReleaseCard, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
  return { wrapper, emit }
}

function newer(latestVersion: string) {
  const update = useUpdateStore()
  update.available = true
  update.latestVersion = latestVersion
  update.releaseUrl = 'https://example.com/release'
  return update
}

describe('NewReleaseCard', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('names the new release and opens its notes', async () => {
    newer('99.0.0')
    const { wrapper, emit } = mountCard()

    expect(wrapper.text()).toContain(i18n.global.t('settings.updateTitle', { version: '99.0.0' }))
    const whatsNew = wrapper
      .findAll('button')
      .find((button) => button.text() === i18n.global.t('settings.whatsNew'))!
    await whatsNew.trigger('click')

    expect(emit).toHaveBeenCalledWith('openReleaseNotes', { version: '99.0.0' })
  })

  it('calls a new development build what it is', () => {
    newer('99.0.0-dev.4')

    expect(mountCard().wrapper.text()).toContain(i18n.global.t('settings.updateTitleDev'))
  })

  it('is not there while there is no newer version', () => {
    expect(mountCard().wrapper.find('.new-release').exists()).toBe(false)
  })

  it('puts the dot on the Settings button out by being shown', () => {
    const update = newer('99.0.0')

    mountCard()

    expect(update.unseen).toBe(false)
  })

  it('does so for an answer that only arrives while Settings is open', async () => {
    const update = useUpdateStore()
    const { wrapper } = mountCard()

    newer('99.0.0')
    await wrapper.vm.$nextTick()

    expect(update.unseen).toBe(false)
  })
})
