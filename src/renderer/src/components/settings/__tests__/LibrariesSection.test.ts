// The own library's libraries, for an administrator: a new one is shown to
// everyone unless unticked, only free folders are offered, and what the
// library refuses is said in words.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import LibrariesSection from '../LibrariesSection.vue'
import LibraryDialog from '../LibraryDialog.vue'
import { ConnectApiError } from '@/services/connect/http'
import LibrariesApartSetting from '../LibrariesApartSetting.vue'
import {
  changeOwnLibrarySettings,
  createLibrary,
  deleteLibrary,
  getOwnLibrarySettings,
  listLibraries,
  listLibraryFolders,
  listUsers,
  updateLibrary,
  type LibraryUser,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listLibraries: vi.fn(),
  listLibraryFolders: vi.fn(),
  listUsers: vi.fn(),
  createLibrary: vi.fn(),
  updateLibrary: vi.fn(),
  deleteLibrary: vi.fn(),
  getOwnLibrarySettings: vi.fn(),
  changeOwnLibrarySettings: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const USERS: LibraryUser[] = [
  { id: 'u1', username: 'Thomas', admin: true, libraries: [1], download: true },
  { id: 'u2', username: 'kids', admin: false, libraries: [], download: true },
]
const ROCK: OwnLibrary = {
  id: 1,
  name: 'Rock',
  folder: 'Rock',
  songs: 12,
  read: true,
  unavailable: false,
  users: ['u1'],
}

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
      stubs: { LibraryDialog: true },
    },
  })
  return { wrapper, emit }
}

type DialogVm = {
  name: string
  folder: string | null
  seenBy: string[]
  error: string
  folderItems: { title: string; value: string }[]
  canSave: boolean
  save(): Promise<void>
}

describe('LibraryDialog', () => {
  beforeEach(() => vi.clearAllMocks())

  async function open(props: Record<string, unknown>) {
    const { wrapper } = mountIt(LibraryDialog, { modelValue: false, users: USERS, ...props })
    await wrapper.setProps({ modelValue: true } as never)
    return { wrapper, vm: wrapper.vm as unknown as DialogVm }
  }

  it('offers only free folders and shows a new library to everyone', async () => {
    vi.mocked(createLibrary).mockResolvedValue({ ...ROCK, id: 2, folder: 'Jazz' })
    const { wrapper, vm } = await open({
      folders: [
        { folder: '', free: false },
        { folder: 'Jazz', free: true },
        { folder: 'Rock', free: false },
      ],
    })
    expect(vm.folderItems.map((f) => f.value)).toEqual(['Jazz'])
    expect(vm.seenBy).toEqual(['u1', 'u2'])
    expect(vm.canSave).toBe(false)

    vm.folder = 'Jazz'
    vm.seenBy = ['u1']
    await vm.save()

    expect(createLibrary).toHaveBeenCalledWith({ name: '', folder: 'Jazz', users: ['u1'] })
    expect(wrapper.emitted('saved')).toHaveLength(1)
  })

  it('changes name and accounts of an existing library, never its folder', async () => {
    vi.mocked(updateLibrary).mockRejectedValueOnce(refusal('overlap'))
    const { wrapper, vm } = await open({ library: ROCK })
    expect(vm.name).toBe('Rock')
    expect(vm.seenBy).toEqual(['u1'])

    await vm.save()
    expect(vm.error).toBe(i18n.global.t('settings.ownLibrary.overlap'))

    vi.mocked(updateLibrary).mockResolvedValueOnce({ ...ROCK, name: 'Loud' })
    vm.name = ' Loud '
    await vm.save()
    expect(updateLibrary).toHaveBeenLastCalledWith(1, { name: 'Loud', users: ['u1'] })
    expect(wrapper.emitted('saved')).toHaveLength(1)
    expect(createLibrary).not.toHaveBeenCalled()
  })

  it('shows a new library to every account even when they arrive after opening', async () => {
    const { wrapper, vm } = await open({ users: [] })
    expect(vm.seenBy).toEqual([])
    await wrapper.setProps({ users: USERS } as never)
    expect(vm.seenBy).toEqual(['u1', 'u2'])
  })

  it('says an account deleted meanwhile in the dialog and asks for the list again', async () => {
    vi.mocked(updateLibrary).mockRejectedValue(refusal('unknown_user'))
    const { wrapper, vm } = await open({ library: ROCK })

    await vm.save()

    expect(vm.error).toBe(i18n.global.t('settings.ownLibrary.accountGone'))
    expect(wrapper.emitted('stale')).toHaveLength(1)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()
  })

  it('cannot be closed while saving', async () => {
    let answer!: (library: OwnLibrary) => void
    vi.mocked(updateLibrary).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    const { wrapper, vm } = await open({ library: ROCK })

    const saving = vm.save()
    ;(vm as unknown as { close(open: boolean): void }).close(false)
    expect(wrapper.emitted('update:modelValue')).toBeUndefined()

    answer(ROCK)
    await saving
    expect(wrapper.emitted('update:modelValue')).toEqual([[false]])
  })
})

type SectionVm = {
  libraries: OwnLibrary[]
  deleting: OwnLibrary | null
  detailsOf(library: OwnLibrary): string
  confirmDelete(): Promise<void>
  onSaved(library: OwnLibrary): Promise<void>
}

describe('LibrariesSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    vi.mocked(listLibraries).mockResolvedValue([ROCK])
    vi.mocked(listUsers).mockResolvedValue(USERS)
    vi.mocked(listLibraryFolders).mockResolvedValue([{ folder: 'Jazz', free: true }])
    vi.mocked(getOwnLibrarySettings).mockResolvedValue({
      externalInfo: true,
      librariesApart: true,
    })
  })

  it('asks whether libraries are kept apart once there are two', async () => {
    const { wrapper, emit } = mountIt(LibrariesSection)
    await flushPromises()
    expect(wrapper.findComponent(LibrariesApartSetting).exists()).toBe(false)
    await (wrapper.vm as unknown as SectionVm).onSaved({ ...ROCK, id: 2, name: 'Kids' })
    await flushPromises()
    const tick = wrapper.findComponent(LibrariesApartSetting).find('input')
    expect((tick.element as HTMLInputElement).checked).toBe(true)

    vi.mocked(changeOwnLibrarySettings).mockResolvedValueOnce({
      externalInfo: true,
      librariesApart: false,
    })
    await tick.setValue(false)
    await flushPromises()
    expect(changeOwnLibrarySettings).toHaveBeenCalledWith({ librariesApart: false })
    expect(emit).toHaveBeenCalledWith('duplicatesChanged')

    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(changeOwnLibrarySettings).mockRejectedValueOnce(new Error('gone'))
    await tick.setValue(true)
    await flushPromises()
    expect((tick.element as HTMLInputElement).checked).toBe(false)
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('says where a library is and who sees it', async () => {
    const { wrapper } = mountIt(LibrariesSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm
    expect(vm.detailsOf(ROCK)).toContain('Thomas')
    expect(vm.detailsOf(ROCK)).not.toContain('kids')
    expect(vm.detailsOf({ ...ROCK, users: [] })).toContain(
      i18n.global.t('settings.ownLibrary.librarySeenByNobody'),
    )
  })

  it('a new library joins the list and takes its folder off the offer', async () => {
    const { wrapper } = mountIt(LibrariesSection)
    await flushPromises()
    vi.mocked(listLibraryFolders).mockResolvedValue([{ folder: 'Jazz', free: false }])
    await (wrapper.vm as unknown as SectionVm).onSaved({ ...ROCK, id: 2, name: 'Jazz' })

    expect((wrapper.vm as unknown as SectionVm).libraries.map((l) => l.id)).toEqual([1, 2])
    expect(wrapper.findComponent(LibraryDialog).props('folders')).toEqual([
      { folder: 'Jazz', free: false },
    ])
  })

  it('tells the accounts section about a change, and reloads on one from there', async () => {
    const { wrapper, emit } = mountIt(LibrariesSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm & {
      onAccessChanged(from: 'users' | 'libraries'): void
    }

    await vm.onSaved({ ...ROCK, users: [] })
    expect(emit).toHaveBeenCalledWith('ownLibraryAccessChanged', 'libraries')

    vi.mocked(listUsers).mockClear()
    vm.onAccessChanged('libraries')
    expect(listUsers).not.toHaveBeenCalled()
    // An account made on the General tab is offered here at once.
    vi.mocked(listUsers).mockResolvedValue([...USERS, { ...USERS[1]!, id: 'u3', username: 'new' }])
    vm.onAccessChanged('users')
    await flushPromises()
    expect(wrapper.findComponent(LibraryDialog).props('users')).toHaveLength(3)
  })

  it('shows the newest list when an older answer comes in last', async () => {
    let answerFirst!: (users: LibraryUser[]) => void
    vi.mocked(listUsers)
      .mockReturnValueOnce(new Promise((resolve) => (answerFirst = resolve)))
      .mockResolvedValueOnce(USERS)
    const { wrapper } = mountIt(LibrariesSection)
    const vm = wrapper.vm as unknown as SectionVm & { load(): Promise<void> }

    await vm.load()
    answerFirst([USERS[0]!])
    await flushPromises()

    expect(wrapper.findComponent(LibraryDialog).props('users')).toEqual(USERS)
  })

  it('says a new library is being read, and looks again until it is', async () => {
    vi.useFakeTimers()
    try {
      const fresh = { ...ROCK, id: 2, name: 'Jazz', songs: 0, read: false }
      const { wrapper } = mountIt(LibrariesSection)
      await flushPromises()
      const vm = wrapper.vm as unknown as SectionVm
      expect(vm.detailsOf(fresh)).toContain(i18n.global.t('settings.ownLibrary.libraryReading'))
      await vm.onSaved(fresh)

      vi.mocked(listLibraries).mockResolvedValue([ROCK, { ...fresh, songs: 40, read: true }])
      await vi.advanceTimersByTimeAsync(5000)
      expect(vm.libraries[1]?.songs).toBe(40)

      const calls = vi.mocked(listLibraries).mock.calls.length
      await vi.advanceTimersByTimeAsync(20000)
      expect(vi.mocked(listLibraries).mock.calls.length).toBe(calls)
    } finally {
      vi.useRealTimers()
    }
  })

  it('says when a library has no folder to read, and stops looking', async () => {
    vi.useFakeTimers()
    try {
      const gone = { ...ROCK, id: 2, name: 'Old', folder: 'old', songs: 0, read: false }
      const { wrapper } = mountIt(LibrariesSection)
      await flushPromises()
      const vm = wrapper.vm as unknown as SectionVm
      await vm.onSaved(gone)

      vi.mocked(listLibraries).mockResolvedValue([ROCK, { ...gone, unavailable: true }])
      await vi.advanceTimersByTimeAsync(5000)
      expect(vm.detailsOf(vm.libraries[1]!)).toContain(
        i18n.global.t('settings.ownLibrary.libraryUnavailable'),
      )
      const calls = vi.mocked(listLibraries).mock.calls.length
      await vi.advanceTimersByTimeAsync(20000)
      expect(vi.mocked(listLibraries).mock.calls.length).toBe(calls)
    } finally {
      vi.useRealTimers()
    }
  })

  it('deletes after the question, and says when that failed', async () => {
    const { wrapper, emit } = mountIt(LibrariesSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm

    vi.mocked(deleteLibrary).mockRejectedValueOnce(refusal('x'))
    vm.deleting = ROCK
    await vm.confirmDelete()
    expect(vm.libraries).toHaveLength(1)
    expect(emit).toHaveBeenCalledWith(
      'toast',
      expect.objectContaining({ message: i18n.global.t('settings.ownLibrary.failed') }),
    )

    vi.mocked(deleteLibrary).mockResolvedValueOnce({})
    vm.deleting = ROCK
    await vm.confirmDelete()
    expect(deleteLibrary).toHaveBeenLastCalledWith(1, expect.anything())
    expect(vm.libraries).toHaveLength(0)
  })
})
