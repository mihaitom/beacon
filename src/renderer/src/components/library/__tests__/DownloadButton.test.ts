// A linked server's album or artist offers both ways out through one
// button; with only one of them, the button does it straight away.
import { describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import DownloadButton from '../DownloadButton.vue'

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function mountIt(props: Record<string, boolean>) {
  return mount(DownloadButton, {
    props,
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
}

describe('DownloadButton', () => {
  it('opens a menu of both when both are possible', async () => {
    const wrapper = mountIt({ takeIn: true, save: true })
    expect(wrapper.findAll('button')).toHaveLength(1)

    await wrapper.get('button').trigger('click')
    await flushPromises()
    const items = [...document.querySelectorAll<HTMLElement>('.v-list-item')]
    const byText = (text: string) => items.find((item) => item.textContent?.includes(text))!

    byText(t('library.saveToDevice.menu')).click()
    expect(wrapper.emitted('save')).toHaveLength(1)
    await wrapper.get('button').trigger('click')
    await flushPromises()
    ;[...document.querySelectorAll<HTMLElement>('.v-list-item')]
      .find((item) => item.textContent?.includes(t('library.takeIn.hint')))!
      .click()
    expect(wrapper.emitted('take-in')).toHaveLength(1)
    wrapper.unmount()
  })

  it.each([
    [{ takeIn: true }, 'take-in'],
    [{ save: true }, 'save'],
  ])('does the only one there is at a click (%o)', async (props, event) => {
    const wrapper = mountIt(props)
    await wrapper.get('button').trigger('click')

    expect(wrapper.emitted(event)).toHaveLength(1)
    wrapper.unmount()
  })

  it('is not there when neither is possible', () => {
    const wrapper = mountIt({})
    expect(wrapper.find('button').exists()).toBe(false)
    wrapper.unmount()
  })
})
