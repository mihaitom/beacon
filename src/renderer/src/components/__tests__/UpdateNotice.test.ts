import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import packageJson from '../../../../../package.json'
import UpdateNotice from '../UpdateNotice.vue'

const vuetify = createVuetify({ components, directives })

function mountNotice() {
  return mount(UpdateNotice, { global: { plugins: [vuetify, i18n] } })
}

describe('UpdateNotice', () => {
  afterEach(() => {
    emitter.all.clear()
    vi.unstubAllGlobals()
  })

  it('stays hidden until a newer build is announced', async () => {
    const wrapper = mountNotice()
    expect(wrapper.find('.update-notice').exists()).toBe(false)
    emitter.emit('buildUpdate', { version: null })
    await wrapper.vm.$nextTick()
    expect(wrapper.find('.update-notice').exists()).toBe(true)
  })

  it('names the new version only when it differs from the running one', async () => {
    const wrapper = mountNotice()
    emitter.emit('buildUpdate', { version: packageJson.version })
    await wrapper.vm.$nextTick()
    expect(wrapper.find('.update-notice-versions').exists()).toBe(false)

    emitter.emit('buildUpdate', { version: '999.0.0' })
    await wrapper.vm.$nextTick()
    expect(wrapper.find('.update-notice-versions').text()).toContain('v999.0.0')
  })

  it('goes away on "later" without reloading', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { ...window.location, reload })
    const wrapper = mountNotice()
    emitter.emit('buildUpdate', { version: null })
    await wrapper.vm.$nextTick()
    await wrapper.find('.update-notice-later').trigger('click')
    expect(wrapper.find('.update-notice').exists()).toBe(false)
    expect(reload).not.toHaveBeenCalled()
  })

  it('reloads the page on "reload"', async () => {
    const reload = vi.fn()
    vi.stubGlobal('location', { ...window.location, reload })
    const wrapper = mountNotice()
    emitter.emit('buildUpdate', { version: null })
    await wrapper.vm.$nextTick()
    await wrapper.find('.update-notice-reload').trigger('click')
    expect(reload).toHaveBeenCalledTimes(1)
  })
})
