// The own library's accounts, for an administrator: what the library
// refuses is said in words, and one's own account cannot be deleted from
// its own sign-in.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import LibraryUsersSection from '../LibraryUsersSection.vue'
import LibraryUserDialog from '../LibraryUserDialog.vue'
import LibraryPasswordDialog from '../LibraryPasswordDialog.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  createUser,
  deleteUser,
  listUsers,
  updateUser,
  type LibraryUser,
} from '@/services/connect/ownLibrary'
import { useAuthStore } from '@/stores/auth'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listUsers: vi.fn(),
  createUser: vi.fn(),
  updateUser: vi.fn(),
  deleteUser: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const ME: LibraryUser = { id: 'me', username: 'Thomas', admin: true }
const GUEST: LibraryUser = { id: 'guest', username: 'guest', admin: false }

function refusal(key: string) {
  return new ConnectApiError(key, { detail: key })
}

function mountIt(component: unknown, props: Record<string, unknown> = {}) {
  const emit = vi.fn()
  const wrapper = mount(component as never, {
    props: props as never,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
      stubs: { LibraryUserDialog: true, LibraryPasswordDialog: true },
    },
  })
  return { wrapper, emit }
}

type SectionVm = {
  users: LibraryUser[]
  isSelf(user: LibraryUser): boolean
  toggleAdmin(user: LibraryUser): Promise<void>
  deleting: LibraryUser | null
  confirmDelete(): Promise<void>
}

describe('LibraryUsersSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useAuthStore().username = 'thomas'
    vi.mocked(listUsers).mockReset().mockResolvedValue([ME, GUEST])
    vi.mocked(updateUser).mockReset()
    vi.mocked(deleteUser).mockReset().mockResolvedValue({})
  })

  it('knows its own account whatever the case of the name', async () => {
    const { wrapper } = mountIt(LibraryUsersSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm
    expect(vm.isSelf(ME)).toBe(true)
    expect(vm.isSelf(GUEST)).toBe(false)
  })

  it('says why the last administrator stays one', async () => {
    vi.mocked(updateUser).mockImplementation(async () => {
      throw refusal('last_admin')
    })
    const { wrapper, emit } = mountIt(LibraryUsersSection)
    await flushPromises()

    await (wrapper.vm as unknown as SectionVm).toggleAdmin(ME)

    expect(emit).toHaveBeenCalledWith(
      'toast',
      expect.objectContaining({ message: i18n.global.t('settings.ownLibrary.lastAdmin') }),
    )
    expect((wrapper.vm as unknown as SectionVm).users[0]!.admin).toBe(true)
  })

  it('offers taking the rights away only while another administrator is left', async () => {
    const removeAdmin = i18n.global.t('settings.ownLibrary.removeAdmin')
    async function removeAdminItemFor(users: LibraryUser[]) {
      vi.mocked(listUsers).mockResolvedValue(users)
      const { wrapper } = mountIt(LibraryUsersSection)
      await flushPromises()
      await wrapper.find('.library-users__row button').trigger('click')
      await flushPromises()
      const items = [...document.querySelectorAll('.v-list-item')]
      const item = items.find((el) => el.textContent?.includes(removeAdmin))
      wrapper.unmount()
      return item
    }

    expect((await removeAdminItemFor([ME, GUEST]))?.classList).toContain('v-list-item--disabled')
    expect((await removeAdminItemFor([ME, { ...GUEST, admin: true }]))?.classList).not.toContain(
      'v-list-item--disabled',
    )
  })

  it('takes a deleted account off the list', async () => {
    const { wrapper } = mountIt(LibraryUsersSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm

    vm.deleting = GUEST
    await vm.confirmDelete()

    expect(deleteUser).toHaveBeenCalledWith('guest')
    expect(vm.users.map((u) => u.id)).toEqual(['me'])
    expect(vm.deleting).toBeNull()
  })

  it('keeps one stepping down in step with the rest of the app', async () => {
    vi.mocked(listUsers).mockResolvedValue([ME, { ...GUEST, admin: true }])
    vi.mocked(updateUser).mockResolvedValue({ ...ME, admin: false })
    const auth = useAuthStore()
    auth.isAdmin = true
    const { wrapper } = mountIt(LibraryUsersSection)
    await flushPromises()

    await (wrapper.vm as unknown as SectionVm).toggleAdmin(ME)

    expect(updateUser).toHaveBeenCalledWith('me', { admin: false })
    expect(auth.isAdmin).toBe(false)
  })
})

describe('LibraryUserDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(createUser).mockReset()
  })

  type DialogVm = {
    username: string
    password: string
    usernameError: string
    create(): Promise<void>
  }

  it('says when the name is taken, and keeps the dialog open', async () => {
    vi.mocked(createUser).mockImplementation(async () => {
      throw refusal('user_exists')
    })
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.username = 'Guest'
    vm.password = 'pw'

    await vm.create()

    expect(vm.usernameError).toBe(i18n.global.t('settings.ownLibrary.userExists'))
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('hands the new account on and closes', async () => {
    vi.mocked(createUser).mockResolvedValue(GUEST)
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.username = ' guest '
    vm.password = 'pw'

    await vm.create()

    expect(createUser).toHaveBeenCalledWith({ username: 'guest', password: 'pw', admin: false })
    expect(wrapper.emitted('created')).toEqual([[GUEST]])
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })
})

describe('LibraryPasswordDialog', () => {
  type Vm = {
    current: string
    password: string
    repeated: string
    canSave: boolean
    currentError: string
    submit(): Promise<void>
  }

  it('saves only two passwords that match, and the current one where asked', () => {
    const { wrapper } = mountIt(LibraryPasswordDialog, {
      modelValue: true,
      title: 'x',
      askCurrent: true,
      save: vi.fn(),
    })
    const vm = wrapper.vm as unknown as Vm
    vm.password = 'new'
    vm.repeated = 'new'
    expect(vm.canSave).toBe(false)
    vm.current = 'old'
    expect(vm.canSave).toBe(true)
    vm.repeated = 'nwe'
    expect(vm.canSave).toBe(false)
  })

  it.each([
    ['wrong_password', 'settings.ownLibrary.wrongPassword'],
    ['too_many_tries', 'settings.ownLibrary.tooManyTries'],
  ])('marks %s at the current password', async (key, message) => {
    const save = vi.fn(async () => {
      throw refusal(key)
    })
    const { wrapper } = mountIt(LibraryPasswordDialog, {
      modelValue: true,
      title: 'x',
      askCurrent: true,
      save,
    })
    const vm = wrapper.vm as unknown as Vm
    vm.current = 'old'
    vm.password = 'new'
    vm.repeated = 'new'

    await vm.submit()

    expect(save).toHaveBeenCalledWith('old', 'new')
    expect(vm.currentError).toBe(i18n.global.t(message))
    expect(wrapper.emitted('saved')).toBeUndefined()
  })
})
