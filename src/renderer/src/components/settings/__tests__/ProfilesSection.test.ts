import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useListenbrainzStore } from '@/stores/listenbrainz'
import ProfilesSection from '../ProfilesSection.vue'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const vuetify = createVuetify({ components, directives })

function mountSection() {
  return mount(ProfilesSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
    },
  })
}

/** The ListenBrainz name entered here is what Home's personalized shelf
 * reads and what the playlist builder starts from, so it has to reach the
 * store — see stores/listenbrainz.ts. */
describe('ProfilesSection ListenBrainz name', () => {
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
