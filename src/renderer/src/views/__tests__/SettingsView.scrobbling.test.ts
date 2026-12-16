// Scrobbling is the own library's, for the account: set in the browser on
// the server, as Navidrome's is set in Navidrome, and not in a desktop app
// signed in to it from afar.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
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

async function sectionTitles(): Promise<string[]> {
  const auth = useAuthStore()
  auth.health = { session_server_software: 'beacon' } as typeof auth.health
  const wrapper = mount(SettingsView, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
      stubs: { ConnectButton: true, RemoteControlButton: true },
    },
  })
  await flushPromises()
  return wrapper.findAll('.section-title').map((h) => h.text())
}

describe('SettingsView scrobbling', () => {
  const title = i18n.global.t('settings.ownLibrary.scrobbling.title')

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  afterEach(() => {
    delete (window as unknown as { api?: unknown }).api
  })

  it('is set on the server, signed in to its own library', async () => {
    expect(await sectionTitles()).toContain(title)
  })

  it('is left to the server in the desktop app', async () => {
    ;(window as unknown as { api: unknown }).api = {}
    expect(await sectionTitles()).not.toContain(title)
  })
})
