// Where the sections sit relative to each other. The controls themselves
// are tested where they live (components/settings/__tests__/); what this
// page owns is the order and the gating — which section a toggle ends up
// in, and which one disappears for an account that may not see it.
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import SettingsView from '../SettingsView.vue'

const vuetify = createVuetify({ components, directives })

/** A connect that never answers. The sections ask it for their state as
 * they are created, and a real request fails a moment later with a
 * console.error - under a loaded full run, after this file's environment
 * is already torn down, which surfaces as an unhandled error beside the
 * suite. Placement does not depend on any of those answers. Unmounting
 * matters too: some sections are only created after a test has finished. */
const neverAnswers = () => new Promise<never>(() => {})

beforeAll(() => {
  vi.stubGlobal('fetch', vi.fn(neverAnswers))
})

afterAll(() => {
  vi.unstubAllGlobals()
})

/** The recommendations toggle lives in the Library section, because its
 * seed artists come out of the library. That section also carries the
 * scan/refresh control, which not every account has — a non-admin
 * Navidrome account gets neither (capabilitiesFor()'s isAdmin) — so the
 * section as a whole must not be gated on those, or the toggle silently
 * disappears along with them. */
describe('SettingsView recommendations toggle placement', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  // isAdmin, not capabilities: the latter is a getter derived from this
  // and serverType (capabilitiesFor()), so driving it from the real input
  // is what actually exercises the non-admin case.
  function mountWith(isAdmin: boolean, serverType: 'subsonic' | 'jellyfin') {
    const auth = useAuthStore()
    auth.isAdmin = isAdmin
    auth.serverType = serverType
    return mount(SettingsView, {
      global: {
        plugins: [vuetify, i18n],
        mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
        stubs: { ConnectButton: true, RemoteControlButton: true },
      },
    })
  }

  const label = () => i18n.global.t('settings.recommendations')

  it('shows it to an account that can trigger a library scan', () => {
    expect(mountWith(true, 'subsonic').text()).toContain(label())
  })

  it('still shows it to an account that cannot scan or refresh anything', () => {
    const wrapper = mountWith(false, 'subsonic')

    // The scan button is gone for this account …
    expect(wrapper.text()).not.toContain(i18n.global.t('settings.rescanLibrary'))
    // … but the toggle, which has nothing to do with scanning, is not.
    expect(wrapper.text()).toContain(label())
  })

  it('keeps it in the library section, out of the diagnostics one', () => {
    const wrapper = mountWith(true, 'subsonic')
    const sections = wrapper.findAll('section')
    const diagnostics = sections.find((s) =>
      s.text().includes(i18n.global.t('settings.diagnosticsTitle')),
    )
    const library = sections.find((s) => s.text().includes(i18n.global.t('settings.libraryTitle')))

    expect(diagnostics?.text()).not.toContain(label())
    expect(library?.text()).toContain(label())
  })
})

/** What is shared by everyone using this Beacon - the log level, the API
 * keys, AudioMuse, the AirPlay pairings - sits in the tabs it belongs to
 * rather than in one admin-only tab, so each of them has to keep itself out
 * of a non-admin's way on a shared web/Docker deployment. */
describe('SettingsView installation-wide settings', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  function mountWith(isAdmin: boolean) {
    const auth = useAuthStore()
    auth.isAdmin = isAdmin
    auth.serverType = 'subsonic'
    return mount(SettingsView, {
      global: {
        plugins: [vuetify, i18n],
        mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
        stubs: { ConnectButton: true, RemoteControlButton: true },
      },
    })
  }

  const installationWide = () => [
    i18n.global.t('settings.logLevel'),
    i18n.global.t('settings.apiKeysTitle'),
    i18n.global.t('settings.audiomuseTitle'),
    i18n.global.t('settings.resetAirplay'),
  ]

  it('shows them to an admin', () => {
    const text = mountWith(true).text()

    for (const label of installationWide()) expect(text).toContain(label)
  })

  it('hides every one of them from a non-admin in the web build', () => {
    const text = mountWith(false).text()

    for (const label of installationWide()) expect(text).not.toContain(label)
  })

  it('keeps what is per user in front of a non-admin', () => {
    const text = mountWith(false).text()

    expect(text).toContain(i18n.global.t('settings.castQuality'))
    expect(text).toContain(i18n.global.t('settings.clearCache'))
    expect(text).toContain(i18n.global.t('settings.lyricsProviders'))
  })

  it('shows them in the desktop app whatever the admin flag says', () => {
    // The desktop build runs its own single-user backend — there is nobody
    // to keep these settings from, so the media account's own admin flag
    // must not hide them.
    window.api = {
      appConfig: { getConnectPort: vi.fn(neverAnswers) },
    } as unknown as typeof window.api
    try {
      const text = mountWith(false).text()

      for (const label of installationWide().slice(1)) expect(text).toContain(label)
    } finally {
      window.api = undefined as unknown as typeof window.api
    }
  })
})
