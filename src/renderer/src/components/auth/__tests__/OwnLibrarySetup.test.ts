// The first start of the own library and an administrator's way back: the
// code is checked before anything else is asked, and what the library
// refuses is said in words.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import OwnLibrarySetup from '../OwnLibrarySetup.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  getSetupFolders,
  resetOwnLibraryAdmin,
  setUpOwnLibrary,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => {
  const actual = await importActual<typeof import('@/services/connect/ownLibrary')>()
  return {
    ownLibraryErrorKey: actual.ownLibraryErrorKey,
    signInName: actual.signInName,
    getSetupFolders: vi.fn(),
    setUpOwnLibrary: vi.fn(),
    resetOwnLibraryAdmin: vi.fn(),
  }
})

const vuetify = createVuetify({ components, directives })
const SIGN_IN = { username: 'Owner', password: 'gen', admin: true }

type SetupVm = {
  code: string
  username: string
  password: string
  repeat: string
  folder: string
  folders: string[] | null
  error: string
  canSubmit: boolean
  submit(): Promise<void>
}

function mountIt(mode: 'first' | 'reset') {
  const wrapper = mount(OwnLibrarySetup, {
    props: { mode },
    global: { plugins: [vuetify, i18n] },
  })
  return { wrapper, vm: wrapper.vm as unknown as SetupVm }
}

describe('OwnLibrarySetup', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('checks the code first, then sets up with the chosen folder', async () => {
    vi.mocked(getSetupFolders).mockResolvedValue(['', 'Jazz', 'Rock'])
    vi.mocked(setUpOwnLibrary).mockResolvedValue(SIGN_IN)
    const { wrapper, vm } = mountIt('first')
    expect(wrapper.find('input[name="username"]').exists()).toBe(false)

    vm.code = 'abcd-efgh'
    await vm.submit()
    expect(getSetupFolders).toHaveBeenCalledWith('abcd-efgh')
    expect(setUpOwnLibrary).not.toHaveBeenCalled()
    await flushPromises()
    expect(wrapper.find('input[name="username"]').exists()).toBe(true)

    Object.assign(vm, { username: ' Owner ', password: 'pw', repeat: 'other', folder: 'Rock' })
    expect(vm.canSubmit).toBe(false)
    vm.repeat = 'pw'
    await vm.submit()

    expect(setUpOwnLibrary).toHaveBeenCalledWith(
      expect.objectContaining({
        code: 'abcd-efgh',
        username: 'Owner',
        password: 'pw',
        folder: 'Rock',
      }),
    )
    expect(wrapper.emitted('done')).toEqual([[SIGN_IN]])
  })

  it('says a wrong code in words and asks nothing further', async () => {
    vi.mocked(getSetupFolders).mockRejectedValue(
      new ConnectApiError('wrong_code', { detail: 'wrong_code' }),
    )
    const { wrapper, vm } = mountIt('first')
    vm.code = 'nope'
    await vm.submit()

    expect(vm.folders).toBeNull()
    expect(vm.error).toBe(i18n.global.t('auth.setup.wrongCode'))
    expect(wrapper.emitted('done')).toBeUndefined()
  })

  it('resets an administrator with code, name and password in one go', async () => {
    vi.mocked(resetOwnLibraryAdmin)
      .mockRejectedValueOnce(new ConnectApiError('x', { detail: 'no_such_admin' }))
      .mockResolvedValueOnce(SIGN_IN)
    const { wrapper, vm } = mountIt('reset')
    Object.assign(vm, { code: 'c', username: 'member', password: 'pw', repeat: 'pw' })

    await vm.submit()
    expect(vm.error).toBe(i18n.global.t('auth.setup.noSuchAdmin'))

    vm.username = 'Owner'
    await vm.submit()
    expect(resetOwnLibraryAdmin).toHaveBeenLastCalledWith(
      expect.objectContaining({ code: 'c', username: 'Owner', password: 'pw' }),
    )
    expect(wrapper.emitted('done')).toEqual([[SIGN_IN]])
    expect(getSetupFolders).not.toHaveBeenCalled()
  })
})
