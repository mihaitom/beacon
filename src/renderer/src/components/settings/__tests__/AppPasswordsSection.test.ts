// The music apps' passwords of the own library are listed and can be
// revoked; sign-ins and paired desktops' passwords are managed elsewhere.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import AppPasswordsSection from '../AppPasswordsSection.vue'
import AppPasswordDialog from '../AppPasswordDialog.vue'
import {
  createAppPassword,
  listAppPasswords,
  revokeAppPassword,
  setAppStream,
  type AppPassword,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importOriginal) => ({
  ownLibraryErrorKey: (await importOriginal<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listAppPasswords: vi.fn(),
  revokeAppPassword: vi.fn(),
  createAppPassword: vi.fn(),
  setAppStream: vi.fn(),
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
const PHONE: AppPassword = {
  id: 'phone',
  kind: 'app',
  name: 'Phone',
  created: '2026-12-01T10:00:00Z',
  lastUsed: null,
  current: false,
  streamFormat: '',
  streamMaxBitRate: 0,
  forBeacon: false,
}

function mountIt(component: unknown, props: Record<string, unknown> = {}) {
  const emit = vi.fn()
  const wrapper = mount(component as never, {
    props: props as never,
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
      stubs: { AppPasswordDialog: true },
    },
  })
  return { wrapper, emit }
}

describe('AppPasswordsSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(listAppPasswords)
      .mockReset()
      .mockResolvedValue([{ ...THIS_ONE }, { ...PHONE }])
    vi.mocked(revokeAppPassword).mockReset().mockResolvedValue({})
    vi.mocked(setAppStream).mockReset().mockResolvedValue({})
  })

  type Section = {
    passwords: AppPassword[]
    setStream(entry: AppPassword, key: string): Promise<void>
    streamChoices(entry: AppPassword): { title: string; value: string }[]
  }

  it("lists only music apps: not the sign-ins, not a paired desktop's password", async () => {
    // A desktop's password goes with its device key; revoked here, the key
    // would lose the music without a word.
    vi.mocked(listAppPasswords).mockResolvedValue([
      { ...THIS_ONE },
      { ...PHONE },
      { ...PHONE, id: 'key', name: 'Beacon key: desk', forBeacon: true },
    ])
    const { wrapper } = mountIt(AppPasswordsSection)
    await flushPromises()
    expect(wrapper.text()).toContain('Phone')
    expect(wrapper.text()).not.toContain('Firefox on Linux')
    expect(wrapper.text()).not.toContain('Beacon key: desk')
  })

  it("sets an app's stream", async () => {
    const { wrapper } = mountIt(AppPasswordsSection)
    await flushPromises()

    const vm = wrapper.vm as unknown as Section
    const phone = vm.passwords.find((p) => p.id === 'phone')!
    await vm.setStream(phone, 'opus:96')
    expect(setAppStream).toHaveBeenCalledWith('phone', 'opus', 96)
    expect(phone).toMatchObject({ streamFormat: 'opus', streamMaxBitRate: 96 })
  })

  it('keeps the setting it could not change, and says so', async () => {
    vi.mocked(setAppStream).mockRejectedValue(new Error('gone'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper, emit } = mountIt(AppPasswordsSection)
    await flushPromises()

    const vm = wrapper.vm as unknown as Section
    const phone = vm.passwords.find((p) => p.id === 'phone')!
    await vm.setStream(phone, 'mp3:128')
    expect(phone.streamFormat).toBe('')
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('lists a setting made elsewhere among the choices', async () => {
    const { wrapper } = mountIt(AppPasswordsSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as Section
    const odd = { ...PHONE, streamFormat: '' as const, streamMaxBitRate: 200 }
    expect(vm.streamChoices(odd).map((c) => c.value)).toContain(':200')
    expect(vm.streamChoices(PHONE).filter((c) => c.value === ':0')).toHaveLength(1)
  })

  it("revokes an app's password", async () => {
    const { wrapper } = mountIt(AppPasswordsSection)
    await flushPromises()

    await wrapper.find('.app-passwords__revoke').trigger('click')
    await flushPromises()

    expect(revokeAppPassword).toHaveBeenCalledWith('phone')
    expect(wrapper.text()).not.toContain('Phone')
  })

  it('keeps an entry it could not revoke, and says so', async () => {
    vi.mocked(revokeAppPassword).mockRejectedValue(new Error('gone'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper, emit } = mountIt(AppPasswordsSection)
    await flushPromises()

    await wrapper.find('.app-passwords__revoke').trigger('click')
    await flushPromises()

    expect(wrapper.text()).toContain('Phone')
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })
})

describe('AppPasswordDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(createAppPassword).mockReset()
  })

  it('shows the new password once and hands the entry on without it', async () => {
    vi.mocked(createAppPassword).mockResolvedValue({ ...PHONE, password: 'abcde-fghij' })
    const { wrapper } = mountIt(AppPasswordDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as { name: string; create(): Promise<void>; secret: string }
    vm.name = '  Phone '
    await vm.create()
    await flushPromises()

    expect(createAppPassword).toHaveBeenCalledWith('Phone')
    expect(document.body.textContent).toContain('abcde-fghij')
    const [created] = wrapper.emitted('created')![0] as [Record<string, unknown>]
    expect(created).not.toHaveProperty('password')
    wrapper.unmount()
  })

  it('says why when the account has as many as it may keep', async () => {
    vi.mocked(createAppPassword).mockRejectedValue(
      new ConnectApiError('409', { detail: 'too_many_passwords' }),
    )
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper, emit } = mountIt(AppPasswordDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as { name: string; create(): Promise<void> }
    vm.name = 'Phone'
    await vm.create()

    expect(emit).toHaveBeenCalledWith(
      'toast',
      expect.objectContaining({ message: i18n.global.t('settings.ownLibrary.tooManyPasswords') }),
    )
    expect(i18n.global.t('settings.ownLibrary.tooManyPasswords')).not.toBe(
      i18n.global.t('settings.ownLibrary.failed'),
    )
    wrapper.unmount()
  })
})
