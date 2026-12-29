// The way into the two bug report dialogs. Covers who is offered the
// log, and who the log level.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import DiagnosticsSection from '../DiagnosticsSection.vue'

vi.mock('@/services/connect/logLevel', () => ({
  getLogLevel: vi.fn().mockResolvedValue({ level: 'INFO', levels: [] }),
  setLogLevel: vi.fn(),
}))
vi.mock('@/services/connect/diagnostics', () => ({
  getDiagnostics: vi.fn().mockRejectedValue(new Error('not here')),
  getLog: vi.fn(),
  getLogFile: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

function mountSection() {
  return mount(DiagnosticsSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
    },
  })
}

function mayReadLog(): boolean {
  return (mountSection().vm as unknown as { mayReadLog: boolean }).mayReadLog
}

describe('DiagnosticsSection', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('offers the log to a server admin and to nobody else on a server', () => {
    useAuthStore().isAdmin = false
    expect(mayReadLog()).toBe(false)
    useAuthStore().isAdmin = null
    expect(mayReadLog()).toBe(false)
    useAuthStore().isAdmin = true
    expect(mayReadLog()).toBe(true)
  })

  it('shows the log level to an admin only', () => {
    useAuthStore().isAdmin = false
    expect(mountSection().find('.v-select').exists()).toBe(false)
    useAuthStore().isAdmin = true
    expect(mountSection().find('.v-select').exists()).toBe(true)
  })

  it('always offers it in the desktop app, whose backend is its own', () => {
    useAuthStore().isAdmin = false
    window.api = {} as typeof window.api
    try {
      expect(mayReadLog()).toBe(true)
    } finally {
      window.api = undefined as unknown as typeof window.api
    }
  })
})
