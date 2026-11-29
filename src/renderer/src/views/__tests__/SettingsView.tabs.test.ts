// The tab is part of the address, so a link can open the right one and the
// settings dot can lead straight to the update notice.
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useExternalSourceStore } from '@/stores/externalSource'
import { useUpdateStore } from '@/stores/update'
import SettingsView from '../SettingsView.vue'

const vuetify = createVuetify({ components, directives })

/** A connect that never answers; see SettingsView.scan.test.ts. */
const neverAnswers = () => new Promise<never>(() => {})

beforeAll(() => {
  vi.stubGlobal('fetch', vi.fn(neverAnswers))
})

afterAll(() => {
  vi.unstubAllGlobals()
})

async function mountAt(path: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/settings/:tab?', name: 'settings', component: SettingsView }],
  })
  const wrapper = mount(
    { template: '<router-view />' },
    {
      global: {
        plugins: [vuetify, i18n, router],
        mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
        stubs: { ConnectButton: true, RemoteControlButton: true },
      },
    },
  )
  // After mounting: installing the router starts a navigation of its own,
  // which would cancel one made before it.
  await router.push(path)
  await flushPromises()
  const view = () => wrapper.findComponent(SettingsView).vm as unknown as { tab: string }
  return { router, view, wrapper }
}

describe('SettingsView tabs in the address', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  it('opens the tab the address names', async () => {
    const { view } = await mountAt('/settings/casting')

    expect(view().tab).toBe('casting')
  })

  it('opens General for an address without a tab, or with one that does not exist', async () => {
    expect((await mountAt('/settings')).view().tab).toBe('general')
    expect((await mountAt('/settings/advanced')).view().tab).toBe('general')
  })

  it('puts a tab picked on the page into the address', async () => {
    const { router, view } = await mountAt('/settings')

    view().tab = 'system'

    // Waited for rather than flushed: every Vuetify overlay on the page
    // holds the navigation back by a timer (its back-button guard).
    await vi.waitFor(() => expect(router.currentRoute.value.params.tab).toBe('system'))
  })

  it('follows the address when it changes while the page is open', async () => {
    const { router, view } = await mountAt('/settings/general')

    await router.push('/settings/services')

    expect(view().tab).toBe('services')
  })

  it('opens About while it has an update nobody has seen', async () => {
    const update = useUpdateStore()
    update.available = true
    update.latestVersion = '2.0.0'

    const { view } = await mountAt('/settings')

    expect(view().tab).toBe('about')
    expect(update.unseen).toBe(false)
  })
})

/** A non-admin Navidrome account can neither scan nor refresh, and may not
 * set up external sources: the Library tab would be empty. */
describe('SettingsView Library tab', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  function asNavidromeUser(isAdmin: boolean) {
    const auth = useAuthStore()
    auth.serverType = 'subsonic'
    auth.isAdmin = isAdmin
  }

  const libraryTab = (wrapper: Awaited<ReturnType<typeof mountAt>>['wrapper']) =>
    wrapper.findAll('.v-tab').some((tab) => tab.text() === i18n.global.t('settings.libraryTitle'))

  it('is not offered when there is nothing in it', async () => {
    asNavidromeUser(false)

    expect(libraryTab((await mountAt('/settings')).wrapper)).toBe(false)
  })

  it('is offered to an account that may set up external sources', async () => {
    asNavidromeUser(false)
    const { wrapper } = await mountAt('/settings')

    useExternalSourceStore().mayConfigure = true
    await flushPromises()

    expect(libraryTab(wrapper)).toBe(true)
  })

  it('is offered to an account that can scan', async () => {
    asNavidromeUser(true)

    expect(libraryTab((await mountAt('/settings')).wrapper)).toBe(true)
  })

  it('opens General for a link to it while it is not offered', async () => {
    asNavidromeUser(false)

    const { view } = await mountAt('/settings/library')

    expect(view().tab).toBe('general')
  })
})
