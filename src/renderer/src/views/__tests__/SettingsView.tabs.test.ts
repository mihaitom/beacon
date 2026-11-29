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
  return { router, view }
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

    await router.push('/settings/library')

    expect(view().tab).toBe('library')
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
