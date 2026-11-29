// Real-browser test for the account strip — run via `pnpm test:layout`.
// Everything it checks is invisible to jsdom: the media query that keeps
// the row on one line and the layout that decides where the button lands.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { page } from 'vitest/browser'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
// Same order as main.ts: the app's own stylesheet first, which is what
// makes base.css's @layer declaration the authoritative one. Reversed,
// @layer base lands behind Vuetify's utility layer and its `* { margin: 0 }`
// reset silently cancels every mb-*/pa-* in the markup under test.
import '@/assets/main.css'
import 'vuetify/styles'
// The panel's hairlines are drawn with a custom property this app defines
// globally. Without it every `border: 1px solid var(--beacon-hairline)` is
// an invalid declaration and simply does not apply — the component would
// look untested-for reasons that have nothing to do with the component.
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { createRouter, createMemoryHistory } from 'vue-router'
import SettingsView from '../SettingsView.vue'

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []

/** On the General tab, where the account is: an inactive tab is not laid out, and a strip that
 * measures 0x0 would pass every comparison below without being checked. */
async function mountSettings() {
  // In the address: on a phone, Settings without a tab is the list of tabs.
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/settings/:tab?', name: 'settings', component: { template: '<div />' } }],
  })
  await router.push('/settings/general')
  await router.isReady()
  const wrapper = mount(SettingsView, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n, router],
      mocks: { $emitter: { emit: () => {}, on: () => {}, off: () => {} } },
      stubs: { ConnectButton: true, RemoteControlButton: true },
    },
  })
  wrappers.push(wrapper)
  await wrapper.vm.$nextTick()
  expect(wrapper.get('.account-strip').element.getBoundingClientRect().width).toBeGreaterThan(0)
  return wrapper
}

function boxes(wrapper: VueWrapper) {
  const strip = wrapper.get('.account-strip').element
  return {
    strip: strip.getBoundingClientRect(),
    info: wrapper.get('.account-info').element.getBoundingClientRect(),
    button: strip.querySelector('.v-btn')!.getBoundingClientRect(),
  }
}

describe('SettingsView account strip', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useAuthStore().$patch({
      serverUrl: 'https://music.example.com',
      username: 'thomas',
      serverType: 'subsonic',
    })
  })

  afterEach(async () => {
    while (wrappers.length) wrappers.pop()?.unmount()
    document.body.innerHTML = ''
    await page.viewport(1280, 900)
  })

  it('keeps the logout button on the identity row on a desktop width', async () => {
    await page.viewport(1280, 900)
    const { info, button } = boxes(await mountSettings())

    // Same line: their vertical centres line up.
    expect(Math.abs((info.top + info.bottom) / 2 - (button.top + button.bottom) / 2)).toBeLessThan(
      4,
    )
  })

  it.each([
    ['a narrow phone', 320, 700],
    ['a phone', 390, 844],
  ])('keeps the whole row on one line on %s', async (_, w, h) => {
    // Asserted on the rule and not only on the geometry, deliberately. The
    // row happens to fit at these widths anyway — with a longer name, a
    // larger text size or a browser zoom it need not, and "one line" is
    // the thing being promised, not "one line as long as it is easy".
    await page.viewport(w, h)
    const wrapper = await mountSettings()
    const { strip, info, button } = boxes(wrapper)

    expect(getComputedStyle(wrapper.get('.account-strip').element).flexWrap).toBe('nowrap')
    expect(Math.abs((info.top + info.bottom) / 2 - (button.top + button.bottom) / 2)).toBeLessThan(
      4,
    )
    expect(button.right).toBeLessThanOrEqual(strip.right + 1)
  })

  it('shortens the URL rather than pushing the button off the row', async () => {
    // The URL is the one part of this row that can lose its tail and still
    // say what it says.
    await page.viewport(390, 844)
    useAuthStore().$patch({
      serverUrl: 'https://a-really-quite-long-hostname.example.internal:8443/navidrome',
    })
    const wrapper = await mountSettings()
    const url = wrapper.get('.account-info__url').element
    const { strip, info, button } = boxes(wrapper)

    expect(url.scrollWidth).toBeGreaterThan(url.clientWidth)
    expect(getComputedStyle(url).textOverflow).toBe('ellipsis')
    expect(Math.abs((info.top + info.bottom) / 2 - (button.top + button.bottom) / 2)).toBeLessThan(
      4,
    )
    expect(button.right).toBeLessThanOrEqual(strip.right + 1)
    expect(button.width).toBeGreaterThan(40)
  })

  it('does not offer keyboard shortcuts on the phone layout', async () => {
    // There is no keyboard to press any of them with, and a list of key
    // combinations is the one thing a touch device can do nothing at all
    // with. The dialog itself stays — the "?" key still opens it on a
    // desktop, and that is where the button advertises it.
    await page.viewport(390, 844)
    expect((await mountSettings()).find('.mdi-keyboard-outline').exists()).toBe(false)
  })

  it('offers them on a desktop window', async () => {
    await page.viewport(1280, 900)
    expect((await mountSettings()).find('.mdi-keyboard-outline').exists()).toBe(true)
  })
})
