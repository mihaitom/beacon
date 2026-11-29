import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useRecommendationsStore } from '@/stores/recommendations'
import { useLyricsProvidersStore } from '@/stores/lyricsProviders'
import { useFanartStore } from '@/stores/fanart'
import ServicesSection from '../ServicesSection.vue'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const vuetify = createVuetify({ components, directives })

function mountSection() {
  return mount(ServicesSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
    },
  })
}

describe('ServicesSection artist images toggle', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('turns Fanart.tv artist images off and on', async () => {
    const wrapper = mountSection()
    const label = wrapper.vm.$t('settings.fanartEnabled')
    const toggle = wrapper
      .findAllComponents({ name: 'VSwitch' })
      .find((c) => c.props('label') === label)
    expect(toggle).toBeDefined()

    await toggle!.vm.$emit('update:modelValue', false)

    expect(useFanartStore().enabled).toBe(false)
  })
})

describe('ServicesSection recommendations and lyrics', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('turns the personalized recommendations off', async () => {
    const wrapper = mountSection()
    const label = wrapper.vm.$t('settings.recommendations')
    const toggle = wrapper
      .findAllComponents({ name: 'VSwitch' })
      .find((c) => c.props('label') === label)

    await toggle!.vm.$emit('update:modelValue', false)

    expect(useRecommendationsStore().enabled).toBe(false)
  })

  it('takes a lyrics service out of the selection', async () => {
    const store = useLyricsProvidersStore()
    const [first, ...rest] = store.enabled
    const wrapper = mountSection()
    const select = wrapper
      .findAllComponents({ name: 'VSelect' })
      .find((c) => c.props('label') === wrapper.vm.$t('settings.lyricsProvidersTitle'))

    await select!.vm.$emit('update:modelValue', rest)

    expect(store.enabled).not.toContain(first)
  })
})
