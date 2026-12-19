// A music app's password exists on screen once, and an account that has as
// many as it may keep is told so.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import AppPasswordDialog from '../AppPasswordDialog.vue'
import { createAppPassword, type AppPassword } from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importOriginal) => ({
  ownLibraryErrorKey: (await importOriginal<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  createAppPassword: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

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
    },
  })
  return { wrapper, emit }
}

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

    expect(createAppPassword).toHaveBeenCalledWith('Phone', '')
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

  it('keeps a password the account chose, and says it is no API key', async () => {
    vi.mocked(createAppPassword).mockResolvedValue({ ...PHONE, password: 'handy-musik' })
    const { wrapper } = mountIt(AppPasswordDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as {
      name: string
      ownPassword: string
      create(): Promise<void>
    }
    vm.name = 'Phone'
    vm.ownPassword = 'handy-musik'
    await vm.create()
    await flushPromises()

    expect(createAppPassword).toHaveBeenCalledWith('Phone', 'handy-musik')
    // Its own last sentence: the start is the same as for a made one.
    const noKey = i18n.global
      .t('settings.ownLibrary.onceChosen', { username: 'x' })
      .split('(x). ')[1]!
    expect(document.body.textContent).toContain(noKey)
    wrapper.unmount()
  })

  it('does not send a chosen password shorter than the library takes', async () => {
    const { wrapper } = mountIt(AppPasswordDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as {
      name: string
      ownPassword: string
      create(): Promise<void>
    }
    vm.name = 'Phone'
    vm.ownPassword = 'short'
    await vm.create()

    expect(createAppPassword).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain(
      i18n.global.t('settings.ownLibrary.passwordOwnShort'),
    )
    wrapper.unmount()
  })

  it('says so when the chosen password is the account password', async () => {
    vi.mocked(createAppPassword).mockRejectedValue(
      new ConnectApiError('400', { detail: 'account_password' }),
    )
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper, emit } = mountIt(AppPasswordDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as {
      name: string
      ownPassword: string
      create(): Promise<void>
    }
    vm.name = 'Phone'
    vm.ownPassword = 'my account password'
    await vm.create()

    expect(emit).toHaveBeenCalledWith(
      'toast',
      expect.objectContaining({
        message: i18n.global.t('settings.ownLibrary.passwordIsAccount'),
      }),
    )
    wrapper.unmount()
  })
})
