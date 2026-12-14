// Where one is signed in: the own library has no address worth showing
// (127.0.0.1 beside connect), so it is named instead.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import AccountSection from '../AccountSection.vue'
import { useAuthStore } from '@/stores/auth'

vi.mock('@/services/connect/ownLibrary', () => ({ changeOwnPassword: vi.fn() }))

const vuetify = createVuetify({ components, directives })

function mountIt(software: string) {
  const auth = useAuthStore()
  auth.serverUrl = 'http://127.0.0.1:7072'
  auth.username = 'Thomas'
  auth.serverType = 'subsonic'
  auth.health = { session_server_software: software } as typeof auth.health
  return mount(AccountSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn() } },
      stubs: { LibraryPasswordDialog: true },
    },
  })
}

describe('AccountSection', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('names the own library instead of its loopback address', () => {
    const text = mountIt('beacon').find('.account-info__url').text()
    expect(text).toBe(i18n.global.t('settings.ownLibrary.accountServer'))
  })

  it('shows any other server by its address', () => {
    expect(mountIt('navidrome').find('.account-info__url').text()).toBe('http://127.0.0.1:7072')
  })

  it('shows a Beacon server reached from the desktop app by its address', () => {
    const w = window as unknown as { api?: unknown }
    w.api = {}
    try {
      expect(mountIt('beacon').find('.account-info__url').text()).toBe('http://127.0.0.1:7072')
    } finally {
      delete w.api
    }
  })
})
