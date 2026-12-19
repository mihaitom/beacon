// Everything that reaches the account in one list: each row is revoked where
// it lives (the library's passwords, connect's device keys), this sign-in
// never, and Add opens the dialog for the kind asked for.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import AppPasswordDialog from '../AppPasswordDialog.vue'
import DeviceKeyDialog from '../DeviceKeyDialog.vue'
import DevicesAndAppsSection from '../DevicesAndAppsSection.vue'
import {
  listAppPasswords,
  revokeAppPassword,
  setAppStream,
  type AppPassword,
} from '@/services/connect/ownLibrary'
import { listDeviceKeys, revokeDeviceKey, type DeviceKey } from '@/services/connect/serverLink'
import { useRemoteControlStore } from '@/stores/remoteControl'

vi.mock('@/services/connect/ownLibrary', () => ({
  listAppPasswords: vi.fn(),
  revokeAppPassword: vi.fn(),
  setAppStream: vi.fn(),
}))
vi.mock('@/services/connect/serverLink', () => ({
  APP_SCOPES: ['history', 'stats', 'now_playing', 'lyrics', 'control', 'library'],
  listDeviceKeys: vi.fn(),
  revokeDeviceKey: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = (key: string) => i18n.global.t(key)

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
  lastUsed: '2026-12-10T10:00:00Z',
  current: false,
}
const PHONE: AppPassword = {
  ...THIS_ONE,
  id: 'phone',
  kind: 'app',
  name: 'Amperfy',
  created: '2026-12-01T10:00:00Z',
  lastUsed: '2026-12-12T10:00:00Z',
  current: false,
}
const LAPTOP: DeviceKey = {
  id: 'laptop',
  label: 'Old laptop',
  created_at: Date.parse('2026-11-01T10:00:00Z') / 1000,
  last_used_at: null,
  active: false,
  scopes: ['sync'],
}

type Vm = {
  keys: DeviceKey[]
  passwords: AppPassword[]
  load(): Promise<void>
  setStream(entry: AppPassword, key: string): Promise<void>
  streamChoices(entry: AppPassword): { title: string; value: string }[]
}

async function mountSection(withLibrary = true) {
  const emit = vi.fn()
  const wrapper = mount(DevicesAndAppsSection, {
    props: { withLibrary },
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
      stubs: { AppPasswordDialog: true, DeviceKeyDialog: true, ConnectPortSetting: true },
    },
  })
  await flushPromises()
  return { wrapper, emit, vm: wrapper.vm as unknown as Vm }
}

const names = (wrapper: Awaited<ReturnType<typeof mountSection>>['wrapper']) =>
  wrapper.findAll('.devices__name').map((n) => n.text())

function rowOf(wrapper: Awaited<ReturnType<typeof mountSection>>['wrapper'], name: string) {
  return wrapper.findAll('.devices__row').find((row) => row.text().includes(name))!
}

describe('DevicesAndAppsSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(listAppPasswords)
      .mockReset()
      .mockResolvedValue([{ ...PHONE }, { ...OTHER }, { ...THIS_ONE }])
    vi.mocked(listDeviceKeys)
      .mockReset()
      .mockResolvedValue([{ ...LAPTOP }])
    vi.mocked(revokeAppPassword).mockReset().mockResolvedValue({})
    vi.mocked(revokeDeviceKey).mockReset().mockResolvedValue({})
    vi.mocked(setAppStream).mockReset().mockResolvedValue({})
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    delete (window as unknown as { api?: unknown }).api
  })

  it('lists both kinds in one, this sign-in first, then the most recently used', async () => {
    // This one used longest ago, so only being this one puts it first.
    vi.mocked(listAppPasswords).mockResolvedValue([
      { ...PHONE },
      { ...OTHER },
      { ...THIS_ONE, lastUsed: '2026-11-20T10:00:00Z' },
    ])
    const { wrapper } = await mountSection()
    expect(names(wrapper)).toEqual([
      'Beacon, Firefox on Linux',
      'Amperfy',
      'Beacon, Safari on iOS',
      'Old laptop',
    ])
  })

  it("does not list a paired desktop's password: it goes with its key", async () => {
    // Revoked here, the key would lose the music without a word.
    vi.mocked(listAppPasswords).mockResolvedValue([
      { ...PHONE, id: 'key', name: 'Beacon key: desk', forBeacon: true },
    ])
    const { wrapper } = await mountSection()
    expect(wrapper.text()).not.toContain('Beacon key: desk')
  })

  it('lists only the device keys where the library is not beside', async () => {
    const { wrapper } = await mountSection(false)
    expect(listAppPasswords).not.toHaveBeenCalled()
    expect(names(wrapper)).toEqual(['Old laptop'])
  })

  it('keeps the keys when the library does not answer', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(listAppPasswords).mockRejectedValue(new Error('down'))
    const { wrapper } = await mountSection()
    expect(names(wrapper)).toEqual(['Old laptop'])
  })

  it('offers no way to revoke this sign-in', async () => {
    const { wrapper } = await mountSection()
    expect(rowOf(wrapper, 'Firefox on Linux').find('.devices__revoke').exists()).toBe(false)
    expect(rowOf(wrapper, 'Safari on iOS').find('.devices__revoke').exists()).toBe(true)
  })

  it('revokes a password in the library and a key in connect', async () => {
    const { wrapper } = await mountSection()

    await rowOf(wrapper, 'Safari on iOS').find('.devices__revoke').trigger('click')
    await flushPromises()
    expect(revokeAppPassword).toHaveBeenCalledWith('other')
    expect(revokeDeviceKey).not.toHaveBeenCalled()

    await rowOf(wrapper, 'Old laptop').find('.devices__revoke').trigger('click')
    await flushPromises()
    expect(revokeDeviceKey).toHaveBeenCalledWith('laptop')
    expect(names(wrapper)).toEqual(['Beacon, Firefox on Linux', 'Amperfy'])
  })

  it('keeps a row it could not revoke, and says so', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(revokeDeviceKey).mockRejectedValue(new Error('offline'))
    const { wrapper, emit } = await mountSection()

    await rowOf(wrapper, 'Old laptop').find('.devices__revoke').trigger('click')
    await flushPromises()

    expect(names(wrapper)).toContain('Old laptop')
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('does not bring a revoked row back from a list asked for earlier', async () => {
    const { wrapper, vm } = await mountSection()
    let answer: (keys: DeviceKey[]) => void = () => {}
    vi.mocked(listDeviceKeys).mockReturnValue(
      new Promise((resolve) => {
        answer = resolve
      }),
    )
    const refresh = vm.load()
    await rowOf(wrapper, 'Old laptop').find('.devices__revoke').trigger('click')
    await flushPromises()
    answer([{ ...LAPTOP }])
    await refresh
    expect(vm.keys).toEqual([])
  })

  it('shows a device connecting without a reload, and stops asking once gone', async () => {
    vi.useFakeTimers()
    const { wrapper } = await mountSection()
    expect(wrapper.text()).not.toContain(t('settings.deviceKeysConnected'))

    vi.mocked(listDeviceKeys).mockResolvedValue([{ ...LAPTOP, last_used_at: 5, active: true }])
    await vi.advanceTimersByTimeAsync(10_000)
    await flushPromises()
    expect(rowOf(wrapper, 'Old laptop').text()).toContain(t('settings.deviceKeysConnected'))

    wrapper.unmount()
    vi.mocked(listDeviceKeys).mockClear()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(listDeviceKeys).not.toHaveBeenCalled()
  })

  it('says what each key may do', async () => {
    vi.mocked(listDeviceKeys).mockResolvedValue([
      { ...LAPTOP, id: 'a', scopes: ['sync', 'api_keys'] },
      { ...LAPTOP, id: 'b', label: 'Display', scopes: ['history'] },
    ])
    const { wrapper } = await mountSection()
    expect(wrapper.text()).toContain(t('settings.deviceKeysSharesApi'))
    expect(wrapper.text()).toContain(t('settings.deviceKeysScope_history'))
  })

  it('says so when nothing is connected', async () => {
    vi.mocked(listAppPasswords).mockResolvedValue([])
    vi.mocked(listDeviceKeys).mockResolvedValue([])
    const { wrapper } = await mountSection()
    expect(wrapper.text()).toContain(t('settings.deviceKeysEmpty'))
  })

  it('folds away the rows used longest ago in a long list, and opens them on request', async () => {
    const others = Array.from({ length: 7 }, (_, i) => ({
      ...OTHER,
      id: `other-${i}`,
      name: `Device ${i}`,
      lastUsed: `2026-12-0${i + 1}T10:00:00Z`,
    }))
    vi.mocked(listAppPasswords).mockResolvedValue([...others, { ...THIS_ONE }])
    vi.mocked(listDeviceKeys).mockResolvedValue([])
    const { wrapper } = await mountSection()

    expect(names(wrapper)).toContain('Beacon, Firefox on Linux')
    expect(names(wrapper)).toContain('Device 6')
    expect(names(wrapper)).not.toContain('Device 0')

    await wrapper.find('.devices__more button').trigger('click')
    expect(names(wrapper)).toContain('Device 0')
  })

  describe("a music app's stream", () => {
    it('is set', async () => {
      const { vm } = await mountSection()
      const phone = vm.passwords.find((p) => p.id === 'phone')!
      await vm.setStream(phone, 'opus:96')
      expect(setAppStream).toHaveBeenCalledWith('phone', 'opus', 96)
      expect(phone).toMatchObject({ streamFormat: 'opus', streamMaxBitRate: 96 })
    })

    it('keeps the setting it could not change, and says so', async () => {
      vi.mocked(setAppStream).mockRejectedValue(new Error('gone'))
      vi.spyOn(console, 'error').mockImplementation(() => {})
      const { vm, emit } = await mountSection()
      const phone = vm.passwords.find((p) => p.id === 'phone')!
      await vm.setStream(phone, 'mp3:128')
      expect(phone.streamFormat).toBe('')
      expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
    })

    it('lists a setting made elsewhere among the choices', async () => {
      const { vm } = await mountSection()
      const odd = { ...PHONE, streamMaxBitRate: 200 }
      expect(vm.streamChoices(odd).map((c) => c.value)).toContain(':200')
      expect(vm.streamChoices(PHONE).filter((c) => c.value === ':0')).toHaveLength(1)
    })

    it('is offered for a music app only', async () => {
      const { wrapper } = await mountSection()
      expect(rowOf(wrapper, 'Amperfy').find('.devices__stream').exists()).toBe(true)
      expect(rowOf(wrapper, 'Safari on iOS').find('.devices__stream').exists()).toBe(false)
    })
  })

  describe('Add', () => {
    async function choose(
      wrapper: Awaited<ReturnType<typeof mountSection>>['wrapper'],
      name: string,
    ) {
      await wrapper.find('.devices__add').trigger('click')
      await flushPromises()
      const item = [...document.querySelectorAll('.devices__kinds .v-list-item')].find((el) =>
        el.textContent?.includes(name),
      ) as HTMLElement
      item.click()
      await flushPromises()
    }

    it('opens the dialog for the kind asked for', async () => {
      const { wrapper } = await mountSection()
      const passwordDialog = wrapper.findComponent(AppPasswordDialog)
      const keyDialog = wrapper.findComponent(DeviceKeyDialog)

      await choose(wrapper, t('settings.devicesKindMusicApp'))
      expect(passwordDialog.props('modelValue')).toBe(true)
      expect(keyDialog.props('modelValue')).toBe(false)

      await choose(wrapper, t('settings.deviceKeysKindDesktop'))
      expect(keyDialog.props('modelValue')).toBe(true)
      expect(keyDialog.props('kind')).toBe('desktop')
      wrapper.unmount()
    })

    it('offers no music app where the library is not beside', async () => {
      const { wrapper } = await mountSection(false)
      await wrapper.find('.devices__add').trigger('click')
      await flushPromises()
      const offered = document.querySelector('.devices__kinds')!.textContent
      expect(offered).not.toContain(t('settings.devicesKindMusicApp'))
      expect(offered).toContain(t('settings.deviceKeysKindDesktop'))
      wrapper.unmount()
    })

    it('lists a new row at once, and an older answer does not take it away', async () => {
      const { wrapper, vm } = await mountSection()
      let answer: (keys: DeviceKey[]) => void = () => {}
      vi.mocked(listDeviceKeys).mockReturnValue(
        new Promise((resolve) => {
          answer = resolve
        }),
      )
      const refresh = vm.load()

      wrapper.findComponent(DeviceKeyDialog).vm.$emit('created', { ...LAPTOP, id: 'two' })
      wrapper.findComponent(AppPasswordDialog).vm.$emit('created', { ...PHONE, id: 'tablet' })
      answer([{ ...LAPTOP }])
      await refresh

      expect(vm.keys.map((key) => key.id)).toEqual(['laptop', 'two'])
      expect(vm.passwords.map((p) => p.id)).toContain('tablet')
    })
  })

  describe('in the desktop app', () => {
    beforeEach(() => {
      ;(window as unknown as { api: unknown }).api = {}
    })

    // A desktop app does not pair with another desktop app.
    it('makes only app keys, without asking which kind', async () => {
      const { wrapper } = await mountSection(false)
      await wrapper.find('.devices__add').trigger('click')
      const keyDialog = wrapper.findComponent(DeviceKeyDialog)
      expect(keyDialog.props('modelValue')).toBe(true)
      expect(keyDialog.props('kind')).toBe('app')
    })

    // Apps on the network reach a desktop by its port, so it is set here.
    it('has the port the keys need', async () => {
      const { wrapper } = await mountSection(false)
      expect(wrapper.findComponent({ name: 'ConnectPortSetting' }).exists()).toBe(true)
    })

    // An app that steers playback goes through the window's relay.
    it('has the window look again whether its relay is needed', async () => {
      const changed = vi.spyOn(useRemoteControlStore(), 'deviceKeysChanged').mockResolvedValue()
      const { wrapper } = await mountSection(false)

      wrapper.findComponent(DeviceKeyDialog).vm.$emit('created', { ...LAPTOP, id: 'two' })
      expect(changed).toHaveBeenCalledTimes(1)
      await rowOf(wrapper, 'Old laptop').find('.devices__revoke').trigger('click')
      await flushPromises()
      expect(changed).toHaveBeenCalledTimes(2)
    })
  })

  it('has no port setting on a server', async () => {
    const { wrapper } = await mountSection()
    expect(wrapper.findComponent({ name: 'ConnectPortSetting' }).exists()).toBe(false)
  })
})
