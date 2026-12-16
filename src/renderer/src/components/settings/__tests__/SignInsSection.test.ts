// Beacon's sign-ins of the own library: any but this one can be signed out.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import SignInsSection from '../SignInsSection.vue'
import {
  listAppPasswords,
  revokeAppPassword,
  type AppPassword,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', () => ({
  listAppPasswords: vi.fn(),
  revokeAppPassword: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

const THIS_ONE: AppPassword = {
  id: 'mine',
  kind: 'sign_in',
  name: 'Beacon, Firefox on Linux',
  created: '2026-12-13T10:00:00Z',
  lastUsed: '2026-12-13T10:00:00Z',
  current: true,
  streamFormat: '',
  streamMaxBitRate: 0,
  forBeacon: false,
}
const OTHER: AppPassword = {
  ...THIS_ONE,
  id: 'other',
  name: 'Beacon, Safari on iOS',
  current: false,
}
const APP: AppPassword = { ...THIS_ONE, id: 'app', kind: 'app', name: 'Amperfy', current: false }

function mountIt() {
  const emit = vi.fn()
  const wrapper = mount(SignInsSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
  return { wrapper, emit }
}

describe('SignInsSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(listAppPasswords)
      .mockReset()
      .mockResolvedValue([{ ...APP }, { ...OTHER }, { ...THIS_ONE }])
    vi.mocked(revokeAppPassword).mockReset().mockResolvedValue({})
  })

  it('lists the sign-ins, not the apps, and signs out another, never this one', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    expect(wrapper.text()).toContain('Firefox on Linux')
    expect(wrapper.text()).not.toContain('Amperfy')

    const buttons = wrapper.findAll('.sign-ins__sign-out')
    expect(buttons).toHaveLength(1)
    await buttons[0]!.trigger('click')
    await flushPromises()

    expect(revokeAppPassword).toHaveBeenCalledWith('other')
    expect(wrapper.text()).not.toContain('Safari on iOS')
  })

  it('keeps a sign-in it could not sign out, and says so', async () => {
    vi.mocked(revokeAppPassword).mockRejectedValue(new Error('gone'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper, emit } = mountIt()
    await flushPromises()

    await wrapper.find('.sign-ins__sign-out').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Safari on iOS')
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('folds away the sign-ins used longest ago in a long list, and opens them on request', async () => {
    const others = Array.from({ length: 6 }, (_, i) => ({
      ...OTHER,
      id: `other-${i}`,
      name: `Device ${i}`,
      lastUsed: `2026-12-0${i + 1}T10:00:00Z`,
    }))
    vi.mocked(listAppPasswords).mockResolvedValue([...others, { ...THIS_ONE }])
    const { wrapper } = mountIt()
    await flushPromises()

    expect(wrapper.text()).toContain('Firefox on Linux')
    expect(wrapper.text()).toContain('Device 5')
    expect(wrapper.text()).not.toContain('Device 0')

    await wrapper.find('.sign-ins__more button').trigger('click')

    expect(wrapper.text()).toContain('Device 0')
  })
})
