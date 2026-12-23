// The tools change the music files: only an administrator of the own
// library gets them, one tool at a time, picked in the tabs.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
// Before the service: it is imported by it, and mocked below.
import { useAuthStore } from '@/stores/auth'
import { getImportFolder, type ImportFolder } from '@/services/connect/importing'
import { useImportingStore } from '@/stores/importing'
import { HELP_PAGES } from '@/services/help/docs'
import ToolsView from '../ToolsView.vue'

vi.mock('@/services/connect/importing', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/importing')>()),
  getImportFolder: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const SECTIONS = [
  'MeasureSection',
  'DuplicatesSection',
  'MissingSection',
  'DeletedSection',
  'TagOverviewSection',
]

function mountAs(software: string, admin: boolean, tool?: string, beside = true) {
  const auth = useAuthStore()
  auth.isAdmin = admin
  auth.health = {
    session_server_software: software,
    session_library_beside: software === 'beacon' && beside,
  } as typeof auth.health
  const replace = vi.fn()
  const emit = vi.fn()
  const wrapper = mount(ToolsView, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      stubs: Object.fromEntries([...SECTIONS, 'ImportSection'].map((name) => [name, true])),
      mocks: { $route: { params: tool ? { tool } : {} }, $router: { replace }, $emitter: { emit } },
    },
  })
  return { wrapper, replace, emit }
}

function shown(wrapper: ReturnType<typeof mountAs>['wrapper']): string[] {
  return SECTIONS.filter((name) => {
    const section = wrapper.findComponent({ name })
    return section.exists() && section.isVisible()
  })
}

function folder(state: ImportFolder['state'], albums: object[] = []): ImportFolder {
  return { state, removes: true, kept: 0, albums, taken: [] } as unknown as ImportFolder
}

describe('ToolsView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getImportFolder).mockReset().mockResolvedValue(folder('off'))
  })

  it("offers every tool to the own library's administrators, tags first", () => {
    const { wrapper } = mountAs('beacon', true)
    for (const name of SECTIONS) expect(wrapper.findComponent({ name }).exists()).toBe(true)
    expect(shown(wrapper)).toEqual(['TagOverviewSection'])
    wrapper.unmount()
  })

  it('opens the tool the address names, and puts a picked one there', async () => {
    const { wrapper, replace } = mountAs('beacon', true, 'missing')
    expect(shown(wrapper)).toEqual(['MissingSection'])

    const tabs = wrapper.findAll('.v-tab')
    await tabs[2]!.trigger('click')
    expect(replace).toHaveBeenCalledWith({ name: 'tools', params: { tool: 'duplicates' } })
    wrapper.unmount()
  })

  it('falls back to the tags for an address it does not know', () => {
    const { wrapper } = mountAs('beacon', true, 'nothing')
    expect(shown(wrapper)).toEqual(['TagOverviewSection'])
    wrapper.unmount()
  })

  it.each([
    [undefined, 'faq/tagging'],
    ['import', 'faq/importing'],
    ['duplicates', 'faq/tools'],
  ])('opens the help on the tool %s', async (tool, page) => {
    const { wrapper, emit } = mountAs('beacon', true, tool)
    await wrapper.find(`button[title="${i18n.global.t('help.title')}"]`).trigger('click')
    expect(emit).toHaveBeenCalledWith('openHelp', page)
    expect(HELP_PAGES.map(({ id }) => id)).toContain(page)
    wrapper.unmount()
  })

  it('shows on its tab what waits on a tool', async () => {
    const { wrapper } = mountAs('beacon', true)
    expect(wrapper.find('.tools-tabs__count').exists()).toBe(false)
    wrapper.findComponent({ name: 'MissingSection' }).vm.$emit('count', 12)
    await flushPromises()
    const counts = wrapper.findAll('.tools-tabs__count')
    expect(counts).toHaveLength(1)
    expect(counts[0]!.text()).toBe('12')
    wrapper.unmount()
  })

  it.each([
    ['beacon', false],
    ['navidrome', true],
  ])('offers nothing on %s with admin %s', (software, admin) => {
    const { wrapper } = mountAs(software, admin)
    for (const name of SECTIONS) expect(wrapper.findComponent({ name }).exists()).toBe(false)
    expect(wrapper.text()).toContain(i18n.global.t('tools.notAllowed'))
    wrapper.unmount()
  })

  // The library lets its tools in only beside it, never from afar: not
  // from the desktop app, nor from another Beacon signed in to it.
  it("offers nothing to the administrator of another Beacon's library", () => {
    const { wrapper } = mountAs('beacon', true, undefined, false)
    for (const name of SECTIONS) expect(wrapper.findComponent({ name }).exists()).toBe(false)
    wrapper.unmount()
  })

  describe('the import folder', () => {
    const section = (wrapper: ReturnType<typeof mountAs>['wrapper']) =>
      wrapper.findComponent({ name: 'ImportSection' })

    it('has a tab only where there is one, with what is ready', async () => {
      const without = mountAs('beacon', true).wrapper
      await flushPromises()
      expect(section(without).exists()).toBe(false)
      without.unmount()

      setActivePinia(createPinia())
      const albums = [{ state: 'ready' }, { state: 'arriving' }]
      vi.mocked(getImportFolder).mockResolvedValue(folder('ok', albums))
      const { wrapper } = mountAs('beacon', true)
      await flushPromises()
      expect(section(wrapper).exists()).toBe(true)
      expect(wrapper.find('.tools-tabs__count').text()).toBe('1')
      wrapper.unmount()
    })

    it('is what its address opens, before and after it is known', async () => {
      vi.mocked(getImportFolder).mockResolvedValue(folder('unreachable'))
      const { wrapper } = mountAs('beacon', true, 'import')
      expect(section(wrapper).isVisible()).toBe(true)
      expect(shown(wrapper)).toEqual([])
      await flushPromises()
      expect(section(wrapper).isVisible()).toBe(true)
      wrapper.unmount()
    })

    it('gives way to the tags when there is none', async () => {
      const { wrapper, replace } = mountAs('beacon', true, 'import')
      await flushPromises()
      expect(shown(wrapper)).toEqual(['TagOverviewSection'])
      expect(replace.mock.calls.length).toBeLessThan(2)
      wrapper.unmount()
    })

    it('is not asked about for anybody but an administrator', () => {
      const { wrapper } = mountAs('beacon', false, 'import')
      expect(getImportFolder).not.toHaveBeenCalled()
      expect(useImportingStore().folder).toBeNull()
      wrapper.unmount()
    })
  })
})
