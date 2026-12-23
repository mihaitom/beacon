// The tools change the music files: only an administrator of the own
// library gets them, one tool at a time, picked in the tabs.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import ToolsView from '../ToolsView.vue'

const vuetify = createVuetify({ components, directives })
const SECTIONS = [
  'MeasureSection',
  'DuplicatesSection',
  'MissingSection',
  'DeletedSection',
  'RenameFilesSection',
  'TagHistorySection',
]

function mountAs(software: string, admin: boolean, tool?: string, beside = true) {
  const auth = useAuthStore()
  auth.isAdmin = admin
  auth.health = {
    session_server_software: software,
    session_library_beside: software === 'beacon' && beside,
  } as typeof auth.health
  const replace = vi.fn()
  const wrapper = mount(ToolsView, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      stubs: Object.fromEntries(SECTIONS.map((name) => [name, true])),
      mocks: { $route: { params: tool ? { tool } : {} }, $router: { replace } },
    },
  })
  return { wrapper, replace }
}

function shown(wrapper: ReturnType<typeof mountAs>['wrapper']): string[] {
  return SECTIONS.filter((name) => {
    const section = wrapper.findComponent({ name })
    return section.exists() && section.isVisible()
  })
}

describe('ToolsView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it("offers every tool to the own library's administrators, measuring first", () => {
    const { wrapper } = mountAs('beacon', true)
    for (const name of SECTIONS) expect(wrapper.findComponent({ name }).exists()).toBe(true)
    expect(shown(wrapper)).toEqual(['MeasureSection'])
    wrapper.unmount()
  })

  it('opens the tool the address names, and puts a picked one there', async () => {
    const { wrapper, replace } = mountAs('beacon', true, 'missing')
    expect(shown(wrapper)).toEqual(['MissingSection'])

    const tabs = wrapper.findAll('.v-tab')
    await tabs[1]!.trigger('click')
    expect(replace).toHaveBeenCalledWith({ name: 'tools', params: { tool: 'duplicates' } })
    wrapper.unmount()
  })

  it('falls back to measuring for an address it does not know', () => {
    const { wrapper } = mountAs('beacon', true, 'nothing')
    expect(shown(wrapper)).toEqual(['MeasureSection'])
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
})
