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
import { useListenbrainzStore } from '@/stores/listenbrainz'
import { useAuthStore } from '@/stores/auth'
import { useServerLinkStore } from '@/stores/serverLink'
import ServicesSection from '../ServicesSection.vue'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

vi.mock('@/services/connect/ownLibrary', () => ({
  getOwnLibrarySettings: vi.fn().mockResolvedValue({ externalInfo: true }),
  changeOwnLibrarySettings: vi.fn(),
}))

vi.mock('@/services/connect/apiKeys', () => ({
  getApiKeyStatuses: vi.fn().mockResolvedValue({
    fanart: { configured: false, fromServer: false },
  }),
  setApiKey: vi.fn(),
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

describe('ServicesSection Fanart.tv key', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  // The key holds for every account, so only who manages the installation
  // sees it; the switch above it is everyone's.
  it('offers the key to whoever manages the installation, and to nobody else', () => {
    expect(mountSection().findComponent({ name: 'FanartKeySetting' }).exists()).toBe(false)

    useAuthStore().isAdmin = true
    expect(mountSection().findComponent({ name: 'FanartKeySetting' }).exists()).toBe(true)
  })
})

/** The ListenBrainz name entered here is what Home's personalized shelf
 * reads and what the playlist builder starts from, so it has to reach the
 * store - see stores/listenbrainz.ts. */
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

    expect(nameField(mountSection()).listenbrainzUsername).toBe('listener')
  })

  it('saves the name to the store, and clears it when the field is emptied', () => {
    const field = nameField(mountSection())

    field.listenbrainzUsername = 'listener'
    field.saveListenbrainzUsername()
    expect(useListenbrainzStore().username).toBe('listener')

    field.listenbrainzUsername = ''
    field.saveListenbrainzUsername()
    expect(useListenbrainzStore().username).toBe('')
  })
})

describe('ServicesSection library lookups', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  // The library's own lookups serve every account and other apps, so they
  // sit under the account's switch only for whoever administers it.
  it('offers the library switch to its administrator, and to nobody else', () => {
    const auth = useAuthStore()
    auth.isAdmin = true
    expect(mountSection().findComponent({ name: 'ExternalInfoSetting' }).exists()).toBe(false)

    auth.health = { session_library_beside: true } as typeof auth.health
    expect(mountSection().findComponent({ name: 'ExternalInfoSetting' }).exists()).toBe(true)

    auth.isAdmin = false
    expect(mountSection().findComponent({ name: 'ExternalInfoSetting' }).exists()).toBe(false)
  })
})

describe('ServicesSection marks', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    useServerLinkStore().status = {
      available: true,
      linked: true,
      state: 'connected',
      shared_settings: [
        'fanartEnabled',
        'recommendationsEnabled',
        'listenbrainzUsername',
        'lyricsProviders',
      ],
    }
  })

  it("stand at the section while it only has the account's settings", () => {
    useAuthStore().isAdmin = false
    const wrapper = mountSection()
    expect(wrapper.findAll('.section-head .setting-scopes button')).toHaveLength(1)
    expect(wrapper.findAll('.beacon-panel .setting-scopes button')).toHaveLength(0)
  })

  it("stand at every setting beside the installation's key", () => {
    useAuthStore().isAdmin = true
    const wrapper = mountSection()
    expect(wrapper.findAll('.section-head .setting-scopes button')).toHaveLength(0)
    const marks = wrapper.findAll('.setting-scopes button').map((b) => b.attributes('aria-label'))
    expect(new Set(marks)).toEqual(
      new Set([i18n.global.t('settings.scope.shared'), i18n.global.t('settings.scope.everyone')]),
    )
  })
})
