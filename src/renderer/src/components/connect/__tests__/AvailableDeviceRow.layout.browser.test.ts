// Real-browser test for the speaker list in both cast menus - run via
// `pnpm test:layout`. The + that adds a speaker has to line up down the
// list, also on a row that carries the unpair button next to it; jsdom has
// no layout to measure that against.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import '@/assets/main.css'
import 'vuetify/styles'
import '@mdi/font/css/materialdesignicons.css'
import { h } from 'vue'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useConnectStore } from '@/stores/connect'
import ConnectDevicePicker from '../ConnectDevicePicker.vue'
import MobileDevicePicker from '@/components/mobile/MobileDevicePicker.vue'

const vuetify = createVuetify({ components, directives })
let wrapper: VueWrapper | null = null

async function mountWithSpeakers(picker: 'desktop' | 'phone') {
  setActivePinia(createPinia())
  useAuthStore().isAdmin = true
  const connect = useConnectStore()
  // Nothing may ask connect while the list is measured.
  vi.spyOn(connect, 'refreshDevices').mockResolvedValue()
  connect.devices = {
    sonos: [],
    airplay: [
      { name: 'Living room', paired: true },
      { name: 'Office', paired: false },
    ],
    chromecast: [],
    dlna: [{ name: 'Receiver' }],
  }
  const child =
    picker === 'desktop' ? h(ConnectDevicePicker) : h(MobileDevicePicker, { modelValue: true })
  wrapper = mount(
    { render: () => h(components.VApp, null, { default: () => child }) },
    {
      attachTo: document.body,
      global: {
        plugins: [vuetify, i18n],
        stubs: { AirplayPairingDialog: true, transition: false },
        mocks: { $emitter: { emit: () => {}, on: () => {}, off: () => {} } },
      },
    },
  )
  await new Promise((resolve) => setTimeout(resolve, 400))
}

function plusRights(): number[] {
  return [...document.querySelectorAll('.available__add')].map((el) =>
    Math.round(el.getBoundingClientRect().right),
  )
}

describe('the + in the speaker list', () => {
  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
    vi.restoreAllMocks()
  })

  it.each([
    ['desktop', 1280, 900],
    ['phone', 390, 844],
  ] as const)('lines up down the list beside an unpair button (%s)', async (picker, w, h) => {
    await page.viewport(w, h)
    await mountWithSpeakers(picker)

    // The paired row really has its unpair button, and every row its +.
    expect(document.querySelectorAll('.available__unpair')).toHaveLength(1)
    const rights = plusRights()
    expect(rights).toHaveLength(3)
    expect(new Set(rights).size).toBe(1)
    // After the unpair button, not before it.
    const unpair = document.querySelector('.available__unpair')!.getBoundingClientRect()
    expect(rights[0]!).toBeGreaterThan(unpair.right)
  })
})
