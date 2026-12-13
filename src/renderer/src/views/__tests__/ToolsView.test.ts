// The tools change the music files: only an administrator of the own
// library gets them.
import { beforeEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import ToolsView from '../ToolsView.vue'

const vuetify = createVuetify({ components, directives })

function mountAs(software: string, admin: boolean) {
  const auth = useAuthStore()
  auth.isAdmin = admin
  auth.health = { session_server_software: software } as typeof auth.health
  return mount(ToolsView, {
    global: { plugins: [vuetify, i18n], stubs: { MeasureSection: true, DuplicatesSection: true } },
  })
}

describe('ToolsView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it("offers measuring and duplicates to the own library's administrators", () => {
    const wrapper = mountAs('beacon', true)
    expect(wrapper.findComponent({ name: 'MeasureSection' }).exists()).toBe(true)
    expect(wrapper.findComponent({ name: 'DuplicatesSection' }).exists()).toBe(true)
  })

  it.each([
    ['beacon', false],
    ['navidrome', true],
  ])('offers nothing on %s with admin %s', (software, admin) => {
    const wrapper = mountAs(software, admin)
    expect(wrapper.findComponent({ name: 'MeasureSection' }).exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'DuplicatesSection' }).exists()).toBe(false)
    expect(wrapper.text()).toContain(i18n.global.t('tools.notAllowed'))
  })
})
