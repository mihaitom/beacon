import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { useLastfmStore } from '@/stores/lastfm'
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

/** The ListenBrainz name entered here is what Home's personalized shelf
 * reads and what the playlist builder starts from, so it has to reach the
 * store — see stores/listenbrainz.ts. */
describe('ServicesSection ListenBrainz name', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  function nameField(wrapper: ReturnType<typeof mountSection>) {
    return wrapper.vm as unknown as {
      listenbrainzUsername: string
      saveListenbrainzUsername: () => void
    }
  }

  it('starts from what the store already holds', () => {
    useListenbrainzStore().setUsername('listener')
    const wrapper = mountSection()

    expect(nameField(wrapper).listenbrainzUsername).toBe('listener')
  })

  it('saves the name to the store', () => {
    const wrapper = mountSection()
    const field = nameField(wrapper)

    field.listenbrainzUsername = 'listener'
    field.saveListenbrainzUsername()

    expect(useListenbrainzStore().username).toBe('listener')
  })

  it('clears the name when the field is emptied', () => {
    useListenbrainzStore().setUsername('listener')
    const wrapper = mountSection()
    const field = nameField(wrapper)

    field.listenbrainzUsername = ''
    field.saveListenbrainzUsername()

    expect(useListenbrainzStore().username).toBe('')
  })
})

/** Without this the Stats page cannot offer a Last.fm import on an install
 * where the name was never typed into the playlist builder. */
describe('ServicesSection Last.fm name', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  const hint = () => i18n.global.t('settings.lastfmUsernameHint')

  function nameField(wrapper: ReturnType<typeof mountSection>) {
    return wrapper.vm as unknown as { lastfmUsername: string; saveLastfmUsername: () => void }
  }

  it('is offered once the installation has a key', () => {
    useLastfmStore().configured = true

    expect(mountSection().text()).toContain(hint())
  })

  it('is not offered without a key', () => {
    useLastfmStore().configured = false

    expect(mountSection().text()).not.toContain(hint())
  })

  it('asks whether the installation has a key', () => {
    const asked = vi.spyOn(useLastfmStore(), 'checkConfigured').mockResolvedValue(true)

    mountSection()

    expect(asked).toHaveBeenCalled()
  })

  it('starts from the name the store holds and saves a new one', () => {
    useLastfmStore().configured = true
    useLastfmStore().setUsername('listener')
    const wrapper = mountSection()
    const field = nameField(wrapper)
    expect(field.lastfmUsername).toBe('listener')

    field.lastfmUsername = 'someone'
    field.saveLastfmUsername()

    expect(useLastfmStore().username).toBe('someone')
  })
})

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
