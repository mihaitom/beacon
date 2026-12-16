// The list of linked media servers in Settings.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import LinkedServersSection from '../LinkedServersSection.vue'
import { useLibraryStore } from '@/stores/library'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { useAuthStore } from '@/stores/auth'
import type { LinkedServer } from '@/services/connect/linkedServers'

const vuetify = createVuetify({ components, directives })
const ATTIC: LinkedServer = {
  key: 'k3f9',
  name: 'Attic',
  server_type: 'jellyfin',
  url: 'https://attic.example',
  username: 'sam',
  is_admin: false,
  software: null,
  has_access: false,
  moved_in: 0,
  state: 'ok',
}

function mountSection(state: { allowed?: boolean; confirmed?: boolean; servers?: LinkedServer[] }) {
  const store = useLinkedServersStore()
  store.allowed = state.allowed ?? true
  store.accountConfirmed = state.confirmed ?? true
  store.servers = state.servers ?? []
  vi.spyOn(store, 'load').mockResolvedValue()
  const emit = vi.fn()
  const open = vi.fn()
  const wrapper = mount(LinkedServersSection, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit } },
      stubs: {
        LinkServerDialog: { name: 'LinkServerDialog', template: '<i />', methods: { open } },
      },
    },
  })
  return { wrapper, store, emit, open }
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
})

afterEach(() => {
  delete (window as unknown as { api?: unknown }).api
})

/** Whether the server's menu, once open, offers to move it in. */
async function offersMoveIn(wrapper: ReturnType<typeof mountSection>['wrapper']): Promise<boolean> {
  await wrapper.get('.v-btn[aria-haspopup="menu"]').trigger('click')
  await flushPromises()
  const offered = document.body.textContent!.includes(i18n.global.t('settings.moveIn.menu'))
  wrapper.unmount()
  return offered
}

describe('LinkedServersSection', () => {
  it('is not there where this Beacon is kept to one server', () => {
    expect(mountSection({ allowed: false }).wrapper.find('section').exists()).toBe(false)
  })

  it('still lists a server linked before that, so it can be removed', () => {
    const { wrapper } = mountSection({ allowed: false, servers: [ATTIC] })
    expect(wrapper.text()).toContain('Attic')
    expect(wrapper.text()).not.toContain(i18n.global.t('settings.linkAdd'))
  })

  it('cannot add one for an account connect has not confirmed', () => {
    const { wrapper } = mountSection({ confirmed: false })
    expect(wrapper.get('.linked-servers__add').attributes('disabled')).toBeDefined()
  })

  it('offers to sign in again to a server that refuses the login', async () => {
    const expired = { ...ATTIC, state: 'sign_in' as const }
    const { wrapper, open } = mountSection({ servers: [expired] })
    const button = wrapper
      .findAll('li button')
      .find((entry) => entry.text() === i18n.global.t('settings.linkSignIn'))
    await button!.trigger('click')
    expect(open).toHaveBeenCalledWith(expired)
  })

  it('offers to move a server into the own library in the browser beside it', async () => {
    const auth = useAuthStore()
    auth.health = { session_server_software: 'beacon' } as typeof auth.health
    expect(await offersMoveIn(mountSection({ servers: [ATTIC] }).wrapper)).toBe(true)
  })

  it('leaves moving in to the server in the desktop app, a player that gets the data from there', async () => {
    ;(window as unknown as { api: unknown }).api = {}
    const auth = useAuthStore()
    auth.health = { session_server_software: 'beacon' } as typeof auth.health
    expect(await offersMoveIn(mountSection({ servers: [ATTIC] }).wrapper)).toBe(false)
  })

  it('removes a server only once that is confirmed, and reports a failure', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { wrapper, store, emit } = mountSection({ servers: [ATTIC] })
    const unlink = vi.spyOn(store, 'unlink').mockRejectedValue(new Error('down'))
    const vm = wrapper.vm as InstanceType<typeof LinkedServersSection>
    await vm.remove()
    expect(unlink).not.toHaveBeenCalled()
    vm.removing = ATTIC
    await vm.remove()
    expect(unlink).toHaveBeenCalledWith('k3f9')
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('lists what the paired server has, to sign in to', async () => {
    const { wrapper, store, open } = mountSection({})
    store.offered = [ATTIC]
    await flushPromises()
    expect(wrapper.text()).toContain('Attic')
    await wrapper.get('li button').trigger('click')
    expect(open).toHaveBeenCalledWith(ATTIC)
  })

  it.each([
    [9, true],
    [2, false],
  ])('with %i of 10 albums there already, asks: %s', async (known, asks) => {
    const { wrapper } = mountSection({ servers: [ATTIC] })
    vi.spyOn(useLibraryStore(), 'overlapWith').mockResolvedValue({ known, total: 10 })
    const leaveOut = vi.spyOn(useLibraryFoldersStore(), 'leaveOut').mockReturnValue()
    wrapper.getComponent({ name: 'LinkServerDialog' }).vm.$emit('linked', 'k3f9')
    await flushPromises()
    const label = i18n.global.t('settings.linkDoubledHide')
    const button = [...document.querySelectorAll('button')].find((b) => b.textContent === label)
    expect(!!button).toBe(asks)
    button?.click()
    expect(leaveOut.mock.calls).toEqual(asks ? [['k3f9']] : [])
    wrapper.unmount()
  })
})
