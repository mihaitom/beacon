// The tab is part of the address, so a link can open the right one.
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useExternalSourceStore } from '@/stores/externalSource'
import { useLinkedServersStore } from '@/stores/linkedServers'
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

  it('shows a newer version above the tabs, wherever Settings opens', async () => {
    const update = useUpdateStore()
    update.available = true
    update.latestVersion = '2.0.0'

    const { view, wrapper } = await mountAt('/settings/casting')

    expect(view().tab).toBe('casting')
    expect(wrapper.find('.new-release').exists()).toBe(true)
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

  it('is offered to an account that may add more media servers', async () => {
    asNavidromeUser(false)
    const { wrapper } = await mountAt('/settings')

    useLinkedServersStore().allowed = true
    await flushPromises()

    expect(libraryTab(wrapper)).toBe(true)
  })

  it('is offered to an account that is lent servers it may not add itself', async () => {
    asNavidromeUser(false)
    const { wrapper } = await mountAt('/settings')

    const linked = useLinkedServersStore()
    linked.allowed = false
    linked.servers = [{ key: 'k1' } as (typeof linked.servers)[number]]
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

/** What writes into the files of Beacon's own library. */
describe('SettingsView Tags & files tab', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
  })

  const offered = (wrapper: Awaited<ReturnType<typeof mountAt>>['wrapper']) => ({
    tab: wrapper.findAll('.v-tab').some((tab) => tab.text() === i18n.global.t('settings.tabTags')),
    // Mounted, it asks the library for what others may not see.
    content: wrapper.findComponent({ name: 'FilePathsSection' }).exists(),
  })

  it('is for whoever edits tags in the own library', async () => {
    const auth = useAuthStore()
    auth.isAdmin = true
    const { wrapper } = await mountAt('/settings')
    expect(offered(wrapper)).toEqual({ tab: false, content: false })

    auth.health = { session_library_beside: true } as typeof auth.health
    await flushPromises()
    expect(offered(wrapper)).toEqual({ tab: true, content: true })

    auth.isAdmin = false
    await flushPromises()
    expect(offered(wrapper)).toEqual({ tab: false, content: false })
  })
})

/** On a phone, Settings is a list of its tabs and each opens as a page. */
describe('SettingsView on a phone', () => {
  const realMatchMedia = window.matchMedia

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    // A spread would drop MediaQueryList's methods, which live on its prototype.
    window.matchMedia = (query: string) =>
      Object.defineProperty(realMatchMedia(query), 'matches', { value: true })
  })

  afterEach(() => {
    window.matchMedia = realMatchMedia
  })

  const rows = (wrapper: Awaited<ReturnType<typeof mountAt>>['wrapper']) =>
    wrapper.findAll('.settings-list__row')
  const label = (key: string) => i18n.global.t(key)
  // v-show's display:none; isVisible() would need the page in a document.
  const contentShown = (wrapper: Awaited<ReturnType<typeof mountAt>>['wrapper']) =>
    !wrapper.get('.settings-layout__content').element.closest('[style*="display: none"]')

  it('lists the tabs instead of a tab bar', async () => {
    const { wrapper } = await mountAt('/settings')

    expect(wrapper.find('.v-tabs').exists()).toBe(false)
    expect(rows(wrapper).map((row) => row.text())).toContain(label('settings.playbackTitle'))
    // The list alone, not General's settings under it.
    expect(contentShown(wrapper)).toBe(false)
  })

  it('opens a tab as a page Back returns from', async () => {
    const { router, view, wrapper } = await mountAt('/settings')

    await rows(wrapper)
      .find((row) => row.text() === label('settings.castingTitle'))!
      .trigger('click')
    await vi.waitFor(() => expect(router.currentRoute.value.params.tab).toBe('casting'))
    await flushPromises()
    expect(view().tab).toBe('casting')
    expect(rows(wrapper)).toHaveLength(0)
    expect(contentShown(wrapper)).toBe(true)

    const back = vi.spyOn(router, 'back')
    await wrapper.get('.settings-back').trigger('click')
    // Back, not a new entry: the phone's own back gesture would otherwise
    // land on the page that was just left.
    expect(back).toHaveBeenCalled()
    await vi.waitFor(() => expect(router.currentRoute.value.params.tab).toBeFalsy())
    await flushPromises()
    expect(rows(wrapper).length).toBeGreaterThan(0)
  })

  it('goes to the list from a page a link opened, rather than out of Settings', async () => {
    const { router, wrapper } = await mountAt('/settings/system')
    const back = vi.spyOn(router, 'back')

    await wrapper.get('.settings-back').trigger('click')

    expect(back).not.toHaveBeenCalled()
    await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/settings'))
  })

  it('shows a newer version above the list, without opening a tab', async () => {
    const update = useUpdateStore()
    update.available = true
    update.latestVersion = '2.0.0'

    const { router, wrapper } = await mountAt('/settings')
    await flushPromises()

    expect(router.currentRoute.value.params.tab).toBeFalsy()
    expect(wrapper.find('.new-release').exists()).toBe(true)
    expect(update.unseen).toBe(false)
  })

  it('shows the list for a link to a tab this account is not offered', async () => {
    const auth = useAuthStore()
    auth.serverType = 'subsonic'
    auth.isAdmin = false

    const { wrapper } = await mountAt('/settings/library')

    const labels = rows(wrapper).map((row) => row.text())
    expect(labels).toContain(label('settings.tabGeneral'))
    expect(labels).not.toContain(label('settings.libraryTitle'))
  })
})
