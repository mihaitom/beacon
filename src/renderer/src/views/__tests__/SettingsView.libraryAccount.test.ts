// What the own library keeps for an account - its password, the passwords
// for other apps, where plays are scrobbled to - is set in the browser on the
// server, as Navidrome's is set in Navidrome. The desktop app, or another
// Beacon, is a player signed in to it from afar and leaves it there.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import SettingsView from '../SettingsView.vue'

vi.mock('@/services/connect/ownLibrary', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/ownLibrary')>()),
  listScrobbleTargets: vi.fn().mockResolvedValue([]),
  listAppPasswords: vi.fn().mockResolvedValue([]),
}))

const vuetify = createVuetify({ components, directives })
const t = (key: string) => i18n.global.t(key)

async function mountSettings(beside: boolean, software = 'beacon') {
  const auth = useAuthStore()
  auth.serverUrl = 'https://beacon.example'
  auth.health = {
    session_server_software: software,
    session_library_beside: beside,
  } as typeof auth.health
  const wrapper = mount(SettingsView, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
      stubs: { ConnectButton: true, RemoteControlButton: true },
    },
  })
  await flushPromises()
  return {
    wrapper,
    titles: wrapper.findAll('.section-title').map((h) => h.text()),
    buttons: wrapper.findAll('button').map((b) => b.text()),
  }
}

describe("SettingsView, the account's settings in the own library", () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('are offered in the browser on the server', async () => {
    const { wrapper, titles, buttons } = await mountSettings(true)
    expect(titles).toContain(t('settings.ownLibrary.scrobbling.title'))
    expect(wrapper.findComponent({ name: 'DevicesAndAppsSection' }).props('withLibrary')).toBe(true)
    expect(buttons).toContain(t('settings.ownLibrary.changePassword'))
  })

  it('are left to the server from afar: the desktop app, another Beacon', async () => {
    const { wrapper, titles, buttons } = await mountSettings(false)
    expect(titles).not.toContain(t('settings.ownLibrary.scrobbling.title'))
    expect(wrapper.findComponent({ name: 'DevicesAndAppsSection' }).props('withLibrary')).toBe(
      false,
    )
    expect(buttons).not.toContain(t('settings.ownLibrary.changePassword'))
  })
})

describe('SettingsView, saying where the library is managed', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('points to the other Beacon when signed in to its library', async () => {
    const { wrapper } = await mountSettings(false)
    const hint = wrapper.find('.account-elsewhere')
    expect(hint.exists()).toBe(true)
    expect(hint.find('a').attributes('href')).toBe('https://beacon.example')
  })

  it('says nothing beside the library, where it is managed', async () => {
    const { wrapper } = await mountSettings(true)
    expect(wrapper.find('.account-elsewhere').exists()).toBe(false)
  })

  it('says nothing to an older connect that does not say where the library is', async () => {
    const { wrapper } = await mountSettings(undefined as unknown as boolean)
    expect(wrapper.find('.account-elsewhere').exists()).toBe(false)
  })

  it('says nothing for a Navidrome, whose accounts are plainly its own', async () => {
    const { wrapper } = await mountSettings(false, 'navidrome')
    expect(wrapper.find('.account-elsewhere').exists()).toBe(false)
  })
})
