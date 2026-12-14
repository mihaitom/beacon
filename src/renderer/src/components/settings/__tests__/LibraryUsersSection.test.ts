// The own library's accounts, for an administrator: what the library
// refuses is said in words, one's own account cannot be deleted from its
// own sign-in, and which libraries an account sees is chosen here too.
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
  listLibraries,
  listUsers,
  updateUser,
  type LibraryUser,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'
import { useAuthStore } from '@/stores/auth'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listUsers: vi.fn(),
  listLibraries: vi.fn(),
  createUser: vi.fn(),
  updateUser: vi.fn(),
  deleteUser: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const ME: LibraryUser = {
  id: 'me',
  username: 'Thomas',
  admin: true,
  libraries: [1, 2],
  download: true,
}
const GUEST: LibraryUser = {
  id: 'guest',
  username: 'guest',
  admin: false,
  libraries: [],
  download: true,
}
function library(id: number, name: string): OwnLibrary {
  return { id, name, folder: name, songs: 1, read: true, unavailable: false, users: [] }
}
const LIBRARIES = [library(1, 'Rock'), library(2, 'Kids')]

function refusal(key: string) {
  return new ConnectApiError(key, { detail: key })
}

function mountIt(
  component: unknown,
  props: Record<string, unknown> = {},
  options: { attachTo?: HTMLElement } = {},
) {
  const emit = vi.fn()
  const wrapper = mount(component as never, {
    ...options,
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
    vi.mocked(listLibraries).mockReset().mockResolvedValue(LIBRARIES)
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

  it('says which libraries each account sees', async () => {
    vi.mocked(listUsers).mockResolvedValue([ME, GUEST, { ...GUEST, id: 'k', libraries: [2] }])
    const { wrapper } = mountIt(LibraryUsersSection)
    await flushPromises()

    const rows = wrapper.findAll('.library-users__row').map((row) => row.text())
    expect(rows[0]).toContain(i18n.global.t('settings.ownLibrary.seesAll'))
    expect(rows[1]).toContain(i18n.global.t('settings.ownLibrary.seesNone'))
    expect(rows[2]).toContain('Kids')
    expect(rows[2]).not.toContain('Rock')
  })

  it('says which accounts may not download', async () => {
    vi.mocked(listUsers).mockResolvedValue([ME, { ...GUEST, download: false }])
    const { wrapper } = mountIt(LibraryUsersSection)
    await flushPromises()

    const rows = wrapper.findAll('.library-users__row').map((row) => row.text())
    expect(rows[0]).not.toContain(i18n.global.t('settings.ownLibrary.noDownloads'))
    expect(rows[1]).toContain(i18n.global.t('settings.ownLibrary.noDownloads'))
  })

  it('tells the libraries section when an account sees other libraries, and listens to it', async () => {
    const { wrapper, emit } = mountIt(LibraryUsersSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm & {
      onChanged(user: LibraryUser): void
      onAccessChanged(from: 'users' | 'libraries'): void
    }

    vm.onChanged({ ...GUEST, libraries: [1] })
    expect(vm.users[1]!.libraries).toEqual([1])
    expect(emit).toHaveBeenCalledWith('ownLibraryAccessChanged', 'users')

    vi.mocked(listUsers).mockClear()
    vm.onAccessChanged('users')
    expect(listUsers).not.toHaveBeenCalled()
    vm.onAccessChanged('libraries')
    await flushPromises()
    expect(listUsers).toHaveBeenCalledOnce()
  })
})

describe('LibraryUsersSection, loading', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useAuthStore().username = 'thomas'
  })

  it('shows the newest list when an older answer comes in last', async () => {
    let answerFirst!: (users: LibraryUser[]) => void
    vi.mocked(listLibraries).mockReset().mockResolvedValue(LIBRARIES)
    vi.mocked(listUsers)
      .mockReset()
      .mockReturnValueOnce(new Promise((resolve) => (answerFirst = resolve)))
      .mockResolvedValueOnce([ME, GUEST])
    const { wrapper } = mountIt(LibraryUsersSection)
    const vm = wrapper.vm as unknown as SectionVm & { load(): Promise<void> }

    await vm.load()
    answerFirst([ME])
    await flushPromises()

    expect(vm.users).toEqual([ME, GUEST])
  })
})

describe('LibraryUserDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(createUser).mockReset()
    vi.mocked(updateUser).mockReset()
  })

  type DialogVm = {
    username: string
    password: string
    seeing: number[]
    usernameError: string
    error: string
    save(): Promise<void>
  }

  it('says when the name is taken, and keeps the dialog open', async () => {
    vi.mocked(createUser).mockImplementation(async () => {
      throw refusal('user_exists')
    })
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.username = 'Guest'
    vm.password = 'pw'

    await vm.save()

    expect(vm.usernameError).toBe(i18n.global.t('settings.ownLibrary.userExists'))
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('hands the new account on and closes', async () => {
    vi.mocked(createUser).mockResolvedValue(GUEST)
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.username = ' guest '
    vm.password = 'pw'

    await vm.save()

    expect(createUser).toHaveBeenCalledWith({
      username: 'guest',
      password: 'pw',
      admin: false,
      libraries: [],
      download: true,
    })
    expect(wrapper.emitted('created')).toEqual([[GUEST]])
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })

  it('shows a new account every library unless unticked', async () => {
    vi.mocked(createUser).mockResolvedValue(GUEST)
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true, libraries: LIBRARIES })
    const vm = wrapper.vm as unknown as DialogVm
    expect(vm.seeing).toEqual([1, 2])
    // Opened again after one was unticked, all are ticked again.
    vm.seeing = [2]
    await wrapper.setProps({ modelValue: false } as never)
    await wrapper.setProps({ modelValue: true } as never)
    expect(vm.seeing).toEqual([1, 2])

    vm.seeing = [2]
    vm.username = 'kid'
    vm.password = 'pw'
    await vm.save()
    expect(createUser).toHaveBeenCalledWith(expect.objectContaining({ libraries: [2] }))
  })

  it("changes only an existing account's libraries", async () => {
    vi.mocked(updateUser).mockResolvedValue({ ...GUEST, libraries: [1] })
    const { wrapper } = mountIt(LibraryUserDialog, {
      modelValue: true,
      user: { ...GUEST, libraries: [2] },
      libraries: LIBRARIES,
    })
    const vm = wrapper.vm as unknown as DialogVm
    expect(vm.seeing).toEqual([2])
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)

    vm.seeing = [1]
    await vm.save()

    expect(updateUser).toHaveBeenCalledWith('guest', { libraries: [1], download: true })
    expect(createUser).not.toHaveBeenCalled()
    expect(wrapper.emitted('saved')).toEqual([[{ ...GUEST, libraries: [1] }]])
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })

  it("starts from the account's downloads and saves the change", async () => {
    vi.mocked(updateUser).mockResolvedValue({ ...GUEST, download: true })
    const { wrapper } = mountIt(LibraryUserDialog, {
      modelValue: false,
      user: { ...GUEST, download: false },
      libraries: LIBRARIES,
    })
    await wrapper.setProps({ modelValue: true } as never)
    const vm = wrapper.vm as unknown as DialogVm & { download: boolean }
    expect(vm.download).toBe(false)

    vm.download = true
    await vm.save()
    expect(updateUser).toHaveBeenCalledWith('guest', { libraries: [], download: true })
  })

  it('lets a new account download unless switched off', async () => {
    vi.mocked(createUser).mockResolvedValue(GUEST)
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true, libraries: LIBRARIES })
    const vm = wrapper.vm as unknown as DialogVm & { download: boolean }
    expect(vm.download).toBe(true)

    vm.download = false
    vm.username = 'kid'
    vm.password = 'pw'
    await vm.save()
    expect(createUser).toHaveBeenCalledWith(expect.objectContaining({ download: false }))
  })

  function checkbox(id: number): HTMLInputElement {
    const box = document.querySelector<HTMLInputElement>(`input[type="checkbox"][value="${id}"]`)
    if (!box) throw new Error(`no checkbox for library ${id}`)
    return box
  }

  it('ticks every library for a new account when the list arrives after opening', async () => {
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true, libraries: [] })
    const vm = wrapper.vm as unknown as DialogVm
    expect(vm.seeing).toEqual([])

    await wrapper.setProps({ libraries: LIBRARIES } as never)
    expect(vm.seeing).toEqual([1, 2])
    wrapper.unmount()
  })

  it('keeps what was ticked by hand when the list changes, less what is gone', async () => {
    const { wrapper } = mountIt(
      LibraryUserDialog,
      { modelValue: true, libraries: LIBRARIES },
      { attachTo: document.body },
    )
    const vm = wrapper.vm as unknown as DialogVm
    await flushPromises()
    checkbox(2).click()
    await flushPromises()
    expect(vm.seeing).toEqual([1])

    // Library 1 deleted elsewhere, a new one made: neither is ticked here.
    await wrapper.setProps({ libraries: [library(2, 'Kids'), library(3, 'Jazz')] } as never)
    expect(vm.seeing).toEqual([])
    wrapper.unmount()
  })

  it('says a library deleted meanwhile in the dialog and asks for the list again', async () => {
    vi.mocked(createUser).mockRejectedValue(refusal('unknown_library'))
    const { wrapper } = mountIt(LibraryUserDialog, { modelValue: true, libraries: LIBRARIES })
    const vm = wrapper.vm as unknown as DialogVm
    vm.username = 'kid'
    vm.password = 'pw'

    await vm.save()

    expect(vm.usernameError).toBe('')
    expect(vm.error).toBe(i18n.global.t('settings.ownLibrary.libraryGone'))
    expect(wrapper.emitted('stale')).toHaveLength(1)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('cannot be closed while saving, so a cancel never hides a change made', async () => {
    let answer!: (user: LibraryUser) => void
    vi.mocked(updateUser).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const { wrapper } = mountIt(LibraryUserDialog, {
      modelValue: true,
      user: GUEST,
      libraries: LIBRARIES,
    })
    const vm = wrapper.vm as unknown as DialogVm & { close(open: boolean): void }

    const saving = vm.save()
    vm.close(false)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()

    answer({ ...GUEST, libraries: [1] })
    await saving
    expect(wrapper.emitted('saved')).toHaveLength(1)
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })

  it('says a refused change of libraries in the dialog, not at the user name', async () => {
    vi.mocked(updateUser).mockRejectedValue(refusal('bad_request'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper } = mountIt(LibraryUserDialog, {
      modelValue: true,
      user: GUEST,
      libraries: LIBRARIES,
    })
    const vm = wrapper.vm as unknown as DialogVm

    await vm.save()

    expect(vm.usernameError).toBe('')
    expect(vm.error).toBe(i18n.global.t('settings.ownLibrary.failed'))
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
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
