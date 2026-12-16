// Signing in to a further media server from Settings.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import LinkServerDialog from '../LinkServerDialog.vue'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { ConnectApiError } from '@/services/connect/http'
import { postPlexPinCheck, postPlexPinInitiate, postPlexResources } from '@/services/connect/plex'
import { signInToOwnLibrary } from '@/services/connect/ownLibrary'
import {
  checkLinkedQuickConnect,
  startLinkedQuickConnect,
  type LinkedServer,
} from '@/services/connect/linkedServers'

vi.mock('@/services/connect/linkedServers', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/linkedServers')>()),
  startLinkedQuickConnect: vi.fn(),
  checkLinkedQuickConnect: vi.fn(),
}))
vi.mock('@/services/connect/ownLibrary', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/services/connect/ownLibrary')>()),
  signInToOwnLibrary: vi.fn(),
}))
vi.mock('@/services/connect/plex', () => ({
  postPlexPinInitiate: vi.fn(),
  postPlexPinCheck: vi.fn(),
  postPlexResources: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

type Vm = InstanceType<typeof LinkServerDialog>

const PLEX = { name: 'Den', url: 'https://den', token: 'tok', machine_identifier: 'm1' }

function mountDialog() {
  const link = vi.spyOn(useLinkedServersStore(), 'link').mockResolvedValue('k3f9')
  const wrapper = mount(LinkServerDialog, {
    global: { plugins: [vuetify, i18n], mocks: { $emitter: { emit: vi.fn() } } },
  })
  const vm = wrapper.vm as Vm
  vm.open()
  return { wrapper, vm, link }
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  vi.useFakeTimers()
  vi.clearAllMocks()
  vi.spyOn(window, 'open').mockReturnValue(null)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('LinkServerDialog', () => {
  it('links a Subsonic server without handing over the password', async () => {
    const { vm, link } = mountDialog()
    Object.assign(vm, { url: ' https://nd.example ', username: 'sam', password: 'hunter2' })
    await vm.submit()

    const request = link.mock.calls[0]![0]
    expect(request).toMatchObject({ server_type: 'subsonic', url: 'https://nd.example' })
    expect(request.credential).toContain('u=sam')
    expect(JSON.stringify(request)).not.toContain('hunter2')
    expect(vm.visible).toBe(false)
  })

  // Another Beacon's library takes the account password once, for a sign-in
  // password of the link's own, as at the login.
  it("links another Beacon with a sign-in of the link's own", async () => {
    vi.mocked(signInToOwnLibrary).mockResolvedValue({
      id: 's1',
      username: 'Sam',
      password: 'generated',
      admin: false,
    } as Awaited<ReturnType<typeof signInToOwnLibrary>>)
    const { vm, link } = mountDialog()
    vm.setType('beacon')
    Object.assign(vm, { url: ' https://beacon.example ', username: 'sam', password: 'hunter2' })
    await vm.submit()

    expect(signInToOwnLibrary).toHaveBeenCalledWith(
      expect.objectContaining({
        url: 'https://beacon.example',
        username: 'sam',
        password: 'hunter2',
      }),
    )
    const request = link.mock.calls[0]![0]
    expect(request).toMatchObject({ server_type: 'subsonic', username: 'Sam', fresh_sign_in: true })
    expect(request.credential).toContain('u=Sam')
    expect(JSON.stringify(request)).not.toContain('hunter2')
    expect(vm.visible).toBe(false)
  })

  it('says so when no Beacon library answers at the address', async () => {
    vi.mocked(signInToOwnLibrary).mockResolvedValue(null)
    const { vm, link } = mountDialog()
    vm.setType('beacon')
    Object.assign(vm, { url: 'https://nd.example', username: 'sam', password: 'x' })
    await vm.submit()
    expect(link).not.toHaveBeenCalled()
    expect(vm.error).toBe(i18n.global.t('settings.linkNotBeacon'))
  })

  it('signs in to a linked Beacon again the way it was linked', () => {
    const { vm } = mountDialog()
    vm.open({ key: 'k1', server_type: 'subsonic', software: 'beacon' } as LinkedServer)
    expect(vm.serverType).toBe('beacon')
  })

  it('stays open and says why a server was refused', async () => {
    const { vm, link } = mountDialog()
    link.mockRejectedValue(
      new ConnectApiError('refused', { error: 'link_refused', reason: 'main_server' }),
    )
    Object.assign(vm, { url: 'https://nd.example', username: 'sam', password: 'x' })
    await vm.submit()
    expect(vm.visible).toBe(true)
    expect(vm.error).toBe(i18n.global.t('settings.linkRefused.main_server'))
  })

  it('signs in to a linked server again under its key', async () => {
    const { vm, link } = mountDialog()
    vm.open({
      key: 'k3f9',
      name: 'Attic',
      server_type: 'jellyfin',
      url: 'https://attic',
      username: 'sam',
    } as LinkedServer)
    vm.password = 'new'
    await vm.submit()
    expect(link).toHaveBeenCalledWith(
      expect.objectContaining({ replaces: 'k3f9', server_type: 'jellyfin', password: 'new' }),
    )
  })

  it('waits for Quick Connect to be approved', async () => {
    vi.mocked(startLinkedQuickConnect).mockResolvedValue({ code: '123', secret: 's' })
    vi.mocked(checkLinkedQuickConnect)
      .mockResolvedValueOnce({ authenticated: false } as never)
      .mockResolvedValue({
        authenticated: true,
        token: 't',
        user_id: 'u',
        username: 'sam',
      } as never)
    const { vm, link } = mountDialog()
    vm.setType('jellyfin')
    vm.setMode('quickconnect')
    vm.url = 'https://jf'
    await vm.submit()
    expect(vm.code).toBe('123')

    await vi.advanceTimersByTimeAsync(2000)
    expect(link).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(2000)
    expect(link).toHaveBeenCalledWith(expect.objectContaining({ credential: 't', user_id: 'u' }))
    await vi.advanceTimersByTimeAsync(10_000)
    expect(link).toHaveBeenCalledOnce()
  })

  it('names the server it signs in to again with Quick Connect', async () => {
    vi.mocked(startLinkedQuickConnect).mockResolvedValue({ code: '123', secret: 's' })
    vi.mocked(checkLinkedQuickConnect).mockResolvedValue({ authenticated: false })
    const { vm } = mountDialog()
    vm.open({ key: 'k3f9', server_type: 'jellyfin', url: 'https://attic' } as LinkedServer)
    vm.setMode('quickconnect')
    await vm.submit()
    await vi.advanceTimersByTimeAsync(2000)
    const named = expect.objectContaining({ replaces: 'k3f9', url: 'https://attic' })
    expect(startLinkedQuickConnect).toHaveBeenCalledWith(named)
    expect(checkLinkedQuickConnect).toHaveBeenCalledWith(named)
  })

  it('links nothing once the dialog was closed while waiting', async () => {
    let approve: (status: unknown) => void = () => {}
    vi.mocked(postPlexPinInitiate).mockResolvedValue({ id: 1, auth_url: 'https://plex' } as never)
    vi.mocked(postPlexPinCheck).mockReturnValue(new Promise((r) => (approve = r)) as never)
    vi.mocked(postPlexResources).mockResolvedValue({ servers: [PLEX] } as never)
    const { vm, link } = mountDialog()
    vm.setType('plex')
    await vm.submit()
    await vi.advanceTimersByTimeAsync(2000)
    vm.stopWaiting()
    approve({ authenticated: true, account_token: 'a' })
    await flushPromises()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(link).not.toHaveBeenCalled()
    expect(postPlexPinCheck).toHaveBeenCalledOnce()
  })

  it('lets a Plex account with several servers choose', async () => {
    vi.mocked(postPlexPinInitiate).mockResolvedValue({ id: 1, auth_url: 'https://plex' } as never)
    vi.mocked(postPlexPinCheck).mockResolvedValue({
      authenticated: true,
      account_token: 'a',
      username: 'sam',
    } as never)
    const second = { ...PLEX, name: 'Loft', token: 'tok2', machine_identifier: 'm2' }
    vi.mocked(postPlexResources).mockResolvedValue({ servers: [PLEX, second] } as never)
    const { vm, link } = mountDialog()
    vm.setType('plex')
    await vm.submit()
    await vi.advanceTimersByTimeAsync(2000)
    expect(link).not.toHaveBeenCalled()
    await vm.linkPlex(second)
    expect(link).toHaveBeenCalledWith(
      expect.objectContaining({
        machine_identifier: 'm2',
        credential: 'tok2',
        username: 'sam',
        // So that connect can ask plex.tv whose the server token is.
        plex_account_token: 'a',
      }),
    )
  })

  it('opens Advanced for an offered server that needs an access of its own', () => {
    const { vm } = mountDialog()
    const offered = {
      key: 'k3f9',
      name: 'Attic',
      server_type: 'subsonic' as const,
      url: 'https://attic.example',
      username: 'sam',
      has_access: true,
    }
    vm.open(offered)
    expect(vm.advancedOpen).toBe(true)
    vm.open({ ...offered, has_access: false })
    expect(vm.advancedOpen).toBe(false)
  })

  it.each([
    ['login_page', 'access'],
    ['certificate_required', 'certificate'],
  ])('opens what is missing after %s', async (reason, option) => {
    const { vm, link } = mountDialog()
    link.mockRejectedValue(new ConnectApiError('refused', { error: 'login_failed', reason }))
    Object.assign(vm, { url: 'https://nd', username: 'sam', password: 'x', accessPossible: true })
    await vm.submit()
    expect(vm.advancedOpen).toBe(true)
    expect(vm.openOption).toBe(option)
  })
})
