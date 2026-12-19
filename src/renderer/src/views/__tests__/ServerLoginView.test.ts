import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { getHealth } from '@/services/connect/config'
import { internalAddressOf, rememberInternalAddress } from '@/services/internalAddresses'
import { ConnectApiError } from '@/services/connect/http'
import { emptyAccessFields, type AccessFields, type AccessKind } from '@/services/loginAccess'
import type { PlexServer } from '@/services/connect/types'
import ServerLoginView from '../ServerLoginView.vue'
import OwnLibrarySetup from '@/components/auth/OwnLibrarySetup.vue'
import { getOwnLibrarySetup } from '@/services/connect/ownLibrary'
import { pairServerLinkBySignIn } from '@/services/connect/serverLink'
import { syncWithAccount } from '@/services/accountScopedStores'
import { useServerLinkStore } from '@/stores/serverLink'

// created() calls this before the form is ever shown; a real one would try
// to reach the connect backend from jsdom.
vi.mock('@/services/connect/config', () => ({ getHealth: vi.fn() }))
vi.mock('@/services/connect/serverLink', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/serverLink')>()),
  pairServerLinkBySignIn: vi.fn(),
}))
vi.mock('@/services/accountScopedStores', () => ({ syncWithAccount: vi.fn() }))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  getOwnLibrarySetup: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const RECENT_KEY = 'beacon.recent-server-urls'

/** The parts of the component instance these tests read or drive. The view
 * is an options component, so its data/computed/methods all live directly
 * on the instance. */
interface LoginVm {
  serverUrl: string
  username: string
  password: string
  submitting: boolean
  internalUrl: string | null
  advancedOpen: boolean
  openOption: string | undefined
  accessKind: AccessKind
  accessFields: AccessFields
  certificateFiles: File[]
  recentServerUrls: string[]
  selectedServerType: 'subsonic' | 'jellyfin' | 'plex' | 'beacon'
  beaconTarget: 'here' | 'elsewhere'
  checkingLock: boolean
  serverLock: { url: string; server_type: string } | null
  authMode: 'password' | 'quickconnect'
  quickConnectCode: string | null
  quickConnectSecret: string | null
  quickConnectTimer: ReturnType<typeof setTimeout> | null
  plexCode: string | null
  plexPinId: number | null
  plexWaiting: boolean
  plexPickingServer: boolean
  plexServers: PlexServer[]
  plexUsername: string
  plexTimer: ReturnType<typeof setTimeout> | null
  readonly locked: boolean
  readonly quickConnectMode: boolean
  readonly plexMode: boolean
  readonly showSubmitButton: boolean
  submit(): Promise<void>
  selectServerType(type: string): void
  setAuthMode(mode: 'password' | 'quickconnect'): void
  rememberServerUrl(url: string): void
  forgetServerUrl(url: string): void
  startQuickConnect(): Promise<void>
  pollQuickConnect(): Promise<void>
  cancelQuickConnect(): void
  pollPlexLogin(): Promise<void>
  cancelPlexLogin(): void
}

type Health = Awaited<ReturnType<typeof getHealth>>

function makeRouter(): Router {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<div />' } },
      { path: '/login', component: { template: '<div />' } },
      { path: '/albums', component: { template: '<div />' } },
    ],
  })
}

async function mountLogin(
  opts: { health?: Partial<Health>; healthRejects?: boolean; route?: string } = {},
) {
  if (opts.healthRejects) {
    vi.mocked(getHealth).mockRejectedValue(new Error('connect unreachable'))
  } else {
    vi.mocked(getHealth).mockResolvedValue({ ...opts.health } as Health)
  }

  const auth = useAuthStore()
  // Every network-touching action the view can reach, neutralised up front;
  // each test re-stubs the one it actually exercises.
  auth.loadConnectDefaults = vi.fn().mockResolvedValue(undefined)
  auth.login = vi.fn().mockResolvedValue(undefined)
  auth.startJellyfinQuickConnect = vi.fn()
  auth.pollJellyfinQuickConnect = vi.fn()
  auth.startPlexAuth = vi.fn()
  auth.pollPlexAuth = vi.fn()
  auth.fetchPlexServers = vi.fn()
  auth.selectPlexServer = vi.fn().mockResolvedValue(undefined)

  const router = makeRouter()
  await router.push(opts.route ?? '/login')
  await router.isReady()
  // replace(), not push() — a signed-in session must not leave the login
  // form sitting behind it in the history (see goToRedirect()).
  const navigate = vi.spyOn(router, 'replace')

  const emit = vi.fn()
  const wrapper = mount(ServerLoginView, {
    global: { plugins: [vuetify, i18n, router], mocks: { $emitter: { emit } } },
  })
  await flushPromises()
  return { wrapper, auth, navigate, emit, vm: wrapper.vm as unknown as LoginVm }
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  vi.clearAllMocks()
  vi.mocked(getOwnLibrarySetup).mockResolvedValue('')
  vi.mocked(pairServerLinkBySignIn).mockResolvedValue({ available: true, linked: true })
})

afterEach(() => {
  vi.useRealTimers()
})

describe('ServerLoginView server-lock check', () => {
  it('adopts a locked server and hides the choice', async () => {
    const { vm } = await mountLogin({
      health: { server_lock: { url: 'https://only.example.com', server_type: 'jellyfin' } },
    })

    expect(vm.locked).toBe(true)
    expect(vm.serverUrl).toBe('https://only.example.com')
    expect(vm.selectedServerType).toBe('jellyfin')
  })

  it('falls back to the normal form when the check fails', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { vm } = await mountLogin({ healthRejects: true })

    // An unreachable connect backend must not leave the form stuck behind
    // its spinner: the lock check is a nice-to-have, not a precondition.
    expect(vm.checkingLock).toBe(false)
    expect(vm.locked).toBe(false)
  })
})

describe('ServerLoginView access through a login page', () => {
  const health: Partial<Health> = {}
  const failing = (reason: string) =>
    vi
      .fn()
      .mockRejectedValue(new ConnectApiError(reason, { error: 'login_failed', reason, detail: '' }))
  const sent = (auth: ReturnType<typeof useAuthStore>) => vi.mocked(auth.login).mock.lastCall![0]

  beforeEach(() => vi.stubGlobal('isSecureContext', true))
  afterEach(() => vi.unstubAllGlobals())

  async function fill(vm: LoginVm) {
    vm.serverUrl = 'https://music.example.com'
    vm.username = 'me'
    vm.password = 'secret'
    await flushPromises()
  }

  it('opens the fields when a login page answered, and sends them', async () => {
    const { vm, auth } = await mountLogin({ health })
    await fill(vm)
    auth.login = failing('login_page')
    await vm.submit()
    expect(vm.advancedOpen).toBe(true)
    expect(vm.openOption).toBe('access')
    expect(vm.accessKind).toBe('basic')

    vm.accessFields.username = 'me'
    vm.accessFields.password = 'app'
    await vm.submit()
    expect(sent(auth).access).toEqual({ kind: 'basic', username: 'me', password: 'app' })
  })

  it("does not take one server's access to another", async () => {
    const { vm, auth } = await mountLogin({ health })
    await fill(vm)
    vm.accessKind = 'basic'
    vm.accessFields.password = 'app'
    vm.serverUrl = 'https://other.example.com'
    await flushPromises()
    await vm.submit()
    expect(sent(auth).access).toBeUndefined()
  })

  it('opens the fields when a certificate is asked for, and sends it', async () => {
    const { vm, auth } = await mountLogin({ health: { ...health, own_certificate: true } })
    await fill(vm)
    auth.login = failing('certificate_required')
    await vm.submit()
    expect(vm.advancedOpen).toBe(true)
    expect(vm.openOption).toBe('certificate')

    vm.certificateFiles = [new File(['abc'], 'me.p12')]
    await vm.submit()
    expect(sent(auth).access).toEqual({
      kind: 'certificate',
      certificate: { files: [btoa('abc')], password: '' },
    })

    vm.serverUrl = 'https://other.example.com'
    await flushPromises()
    await vm.submit()
    expect(sent(auth).access).toBeUndefined()
  })

  it('sends none from an insecure page', async () => {
    vi.stubGlobal('isSecureContext', false)
    const { vm, auth } = await mountLogin({ health })
    await fill(vm)
    vm.accessKind = 'basic'
    vm.accessFields.password = 'app'
    await vm.submit()
    expect(sent(auth).access).toBeUndefined()
  })
})

describe('ServerLoginView submit button', () => {
  const filled = { serverUrl: 'https://music.example.com', username: 'me', password: 'secret' }

  async function canSubmit(given: Partial<LoginVm>) {
    const { wrapper, vm } = await mountLogin()
    const { serverUrl, ...rest } = { ...filled, ...given }
    vm.serverUrl = serverUrl
    await flushPromises()
    Object.assign(vm, rest)
    await flushPromises()
    return wrapper.find('button[type="submit"]').attributes('disabled') === undefined
  }

  it.each([
    ['everything is there', {}, true],
    ['the address is missing', { serverUrl: ' ' }, false],
    ['the user name is missing', { username: '' }, false],
    ['the password is missing', { password: '' }, false],
    ['a Jellyfin account has no password', { password: '', selectedServerType: 'jellyfin' }, true],
    [
      'Quick Connect needs the address only',
      { username: '', password: '', selectedServerType: 'jellyfin', authMode: 'quickconnect' },
      true,
    ],
    [
      'Plex asks for nothing here',
      { serverUrl: '', username: '', password: '', selectedServerType: 'plex' },
      true,
    ],
    ['the access is left empty', { accessKind: 'basic' }, true],
    [
      'the access is half filled in',
      { accessKind: 'basic', accessFields: { ...emptyAccessFields(), username: 'me' } },
      false,
    ],
  ] as [string, Partial<LoginVm>, boolean][])('when %s', async (_, given, expected) => {
    expect(await canSubmit(given)).toBe(expected)
  })

  it('works for a login the browser has filled in but not handed over', async () => {
    const { wrapper, vm } = await mountLogin()
    vm.serverUrl = filled.serverUrl
    await flushPromises()
    const event = new Event('animationstart', { bubbles: true })
    Object.assign(event, { animationName: 'login-autofill-1a2b' })
    wrapper.find('input[name="password"]').element.dispatchEvent(event)
    await flushPromises()
    expect(wrapper.find('button[type="submit"]').attributes('disabled')).toBeUndefined()
  })
})

describe('ServerLoginView for password managers', () => {
  it('keeps the ids of its fields, whichever server is chosen', async () => {
    const { wrapper, vm } = await mountLogin()
    for (const type of ['subsonic', 'jellyfin', 'beacon'] as const) {
      vm.selectedServerType = type
      await flushPromises()
      expect(wrapper.find('input#username').attributes('autocomplete')).toBe('username')
      expect(wrapper.find('input#password').attributes('autocomplete')).toBe('current-password')
    }
  })
})

describe('ServerLoginView internal address', () => {
  const URL = 'https://music.example.com'
  const health: Partial<Health> = {}

  function sent(auth: ReturnType<typeof useAuthStore>): string | undefined {
    return vi.mocked(auth.login).mock.lastCall![0].internalUrl
  }

  async function submitWith(vm: LoginVm, internalUrl: string | null) {
    vm.serverUrl = URL
    await flushPromises()
    vm.internalUrl = internalUrl
    await vm.submit()
  }

  it('sends the address that was entered', async () => {
    const { vm, auth } = await mountLogin({ health })
    await submitWith(vm, ' http://nd:4533 ')
    expect(sent(auth)).toBe('http://nd:4533')
  })

  it.each(['', null])('keeps the account its address when left empty (%s)', async (empty) => {
    const { vm, auth } = await mountLogin({ health })
    await submitWith(vm, empty)
    expect(sent(auth)).toBeUndefined()
  })

  it('shows a known address, and removes it when that is cleared', async () => {
    rememberInternalAddress(URL, 'http://nd:4533')
    const { vm, auth } = await mountLogin({ health })
    vm.serverUrl = `${URL}/`
    await flushPromises()
    expect(vm.internalUrl).toBe('http://nd:4533')
    expect(vm.advancedOpen).toBe(true)

    await submitWith(vm, null)
    expect(sent(auth)).toBe('')
  })

  it("does not carry one server's address over to another", async () => {
    rememberInternalAddress(URL, 'http://nd:4533')
    const { vm } = await mountLogin({ health })
    vm.serverUrl = URL
    await flushPromises()
    vm.serverUrl = 'https://other.example.com'
    await flushPromises()
    expect(vm.internalUrl).toBe('')
  })

  it('sends none to a locked server', async () => {
    const { vm, auth } = await mountLogin({
      health: { server_lock: { url: 'https://nd.example', server_type: 'subsonic' } },
    })
    await submitWith(vm, 'http://nd:4533')
    expect(sent(auth)).toBeUndefined()
  })

  it('goes along with Quick Connect', async () => {
    const { vm, auth } = await mountLogin({ health })
    vi.mocked(auth.pollJellyfinQuickConnect).mockResolvedValue(true)
    vm.selectedServerType = 'jellyfin'
    vm.internalUrl = 'http://jf:8096'
    vm.quickConnectSecret = 's'
    await vm.pollQuickConnect()
    expect(auth.pollJellyfinQuickConnect).toHaveBeenCalledWith('s', 'http://jf:8096', undefined)
  })

  it.each([
    ['a locked server', { server_lock: { url: URL, server_type: 'subsonic' } }, 'subsonic'],
    ['Plex', health, 'plex'],
  ] as const)('is not offered for %s', async (_, given, type) => {
    const { wrapper, vm } = await mountLogin({ health: given })
    vm.selectedServerType = type
    await flushPromises()
    expect(wrapper.find('.login-options').exists()).toBe(false)
  })

  it('offers its field once its row is opened', async () => {
    const { wrapper, vm } = await mountLogin({ health })
    vm.advancedOpen = true
    vm.openOption = 'internal'
    await flushPromises()
    await wrapper.find('input[name="internal-url"]').setValue('http://nd:4533')
    expect(vm.internalUrl).toBe('http://nd:4533')
  })

  it('is forgotten together with the server', async () => {
    rememberInternalAddress(URL, 'http://nd:4533')
    const { vm } = await mountLogin({ health })
    vm.forgetServerUrl(URL)
    expect(internalAddressOf(URL)).toBe('')
  })
})

describe('ServerLoginView remembered server URLs', () => {
  it('keeps the most recent first and never duplicates a server', async () => {
    const { vm } = await mountLogin()

    vm.rememberServerUrl('https://a.example.com')
    vm.rememberServerUrl('https://b.example.com')
    vm.rememberServerUrl('https://a.example.com')

    expect(vm.recentServerUrls).toEqual(['https://a.example.com', 'https://b.example.com'])
  })

  it('caps the list instead of growing it forever', async () => {
    const { vm } = await mountLogin()

    for (let i = 0; i < 12; i++) vm.rememberServerUrl(`https://s${i}.example.com`)

    expect(vm.recentServerUrls).toHaveLength(8)
    expect(vm.recentServerUrls[0]).toBe('https://s11.example.com')
  })

  it('ignores an empty URL', async () => {
    const { vm } = await mountLogin()

    vm.rememberServerUrl('')

    expect(vm.recentServerUrls).toEqual([])
  })

  it('persists across a remount', async () => {
    const first = await mountLogin()
    first.vm.rememberServerUrl('https://kept.example.com')

    setActivePinia(createPinia())
    const second = await mountLogin()

    expect(second.vm.recentServerUrls).toEqual(['https://kept.example.com'])
  })

  it('starts empty when the stored list is corrupt rather than failing to mount', async () => {
    localStorage.setItem(RECENT_KEY, '{not json')

    const { vm } = await mountLogin()

    expect(vm.recentServerUrls).toEqual([])
  })

  it('forgetting a suggestion leaves what is typed in the field alone', async () => {
    const { vm } = await mountLogin()
    vm.rememberServerUrl('https://a.example.com')
    vm.serverUrl = 'https://a.example.com'

    vm.forgetServerUrl('https://a.example.com')

    // Same as deleting a browser's saved-address suggestion: it drops the
    // suggestion, it does not clear the address bar.
    expect(vm.recentServerUrls).toEqual([])
    expect(vm.serverUrl).toBe('https://a.example.com')
  })
})

describe('ServerLoginView submit', () => {
  it('remembers the URL the store normalised, not the one typed', async () => {
    const { vm, auth } = await mountLogin()
    // login() strips the trailing slash before storing it. Remembering the
    // raw input instead would accumulate both forms as separate entries.
    auth.login = vi.fn().mockImplementation(async () => {
      auth.serverUrl = 'https://nav.example.com'
    })
    vm.serverUrl = 'https://nav.example.com/'

    await vm.submit()

    expect(vm.recentServerUrls).toEqual(['https://nav.example.com'])
  })

  it('neither remembers nor navigates when the login fails', async () => {
    const { vm, auth, navigate } = await mountLogin()
    auth.login = vi.fn().mockRejectedValue(new Error('bad credentials'))
    vm.serverUrl = 'https://nav.example.com'

    await vm.submit()

    expect(vm.recentServerUrls).toEqual([])
    expect(navigate).not.toHaveBeenCalled()
    // The button has to become usable again, or a mistyped password locks
    // the form for good.
    expect(vm.submitting).toBe(false)
  })

  it('returns to the redirect the route carried', async () => {
    const { vm, navigate } = await mountLogin({ route: '/login?redirect=/albums' })

    await vm.submit()

    expect(navigate).toHaveBeenCalledWith('/albums')
  })

  it('goes home when no redirect was given', async () => {
    const { vm, navigate } = await mountLogin()

    await vm.submit()

    expect(navigate).toHaveBeenCalledWith('/')
  })

  it('starts the Plex flow instead of a password login', async () => {
    const { vm, auth } = await mountLogin()
    auth.startPlexAuth = vi
      .fn()
      .mockResolvedValue({ code: 'ABCD', authUrl: 'https://plex.tv/link', pinId: 7 })
    auth.pollPlexAuth = vi.fn().mockResolvedValue(null)
    vi.stubGlobal('open', vi.fn())
    vm.selectedServerType = 'plex'

    await vm.submit()

    expect(auth.startPlexAuth).toHaveBeenCalled()
    expect(auth.login).not.toHaveBeenCalled()
    vi.unstubAllGlobals()
  })

  it('requests a Quick Connect code instead of a password login', async () => {
    const { vm, auth } = await mountLogin()
    auth.startJellyfinQuickConnect = vi.fn().mockResolvedValue({ code: '123456', secret: 's' })
    auth.pollJellyfinQuickConnect = vi.fn().mockResolvedValue(false)
    vm.selectedServerType = 'jellyfin'
    vm.authMode = 'quickconnect'

    await vm.submit()

    expect(auth.startJellyfinQuickConnect).toHaveBeenCalled()
    expect(auth.login).not.toHaveBeenCalled()
    expect(vm.quickConnectCode).toBe('123456')
    vm.cancelQuickConnect()
  })
})

describe('ServerLoginView switching server type', () => {
  it('drops Quick Connect when leaving Jellyfin', async () => {
    const { vm } = await mountLogin()
    vm.selectedServerType = 'jellyfin'
    vm.authMode = 'quickconnect'
    vm.quickConnectCode = '123456'
    vm.quickConnectSecret = 'secret'

    vm.selectServerType('subsonic')

    // Quick Connect exists only for Jellyfin — a code left showing under a
    // Subsonic form could never be approved.
    expect(vm.authMode).toBe('password')
    expect(vm.quickConnectCode).toBeNull()
  })

  it('cancels a pending Plex PIN when leaving Plex', async () => {
    const { vm } = await mountLogin()
    vm.selectedServerType = 'plex'
    vm.plexCode = 'ABCD'
    vm.plexPinId = 7
    vm.plexWaiting = true

    vm.selectServerType('subsonic')

    expect(vm.plexPinId).toBeNull()
    expect(vm.plexWaiting).toBe(false)
  })

  it('re-selecting the current auth mode leaves a showing code alone', async () => {
    const { vm } = await mountLogin()
    vm.selectedServerType = 'jellyfin'
    vm.authMode = 'quickconnect'
    vm.quickConnectCode = '123456'
    vm.quickConnectSecret = 'secret'

    vm.setAuthMode('quickconnect')

    // Without the early return this would cancel the very code the user is
    // in the middle of approving on another device.
    expect(vm.quickConnectCode).toBe('123456')
  })
})

describe('ServerLoginView Quick Connect polling', () => {
  it('stops polling when the user cancels while a poll is in flight', async () => {
    vi.useFakeTimers()
    const { vm, auth } = await mountLogin()
    let resolvePoll: (v: boolean) => void = () => {}
    auth.pollJellyfinQuickConnect = vi
      .fn()
      .mockReturnValue(new Promise<boolean>((r) => (resolvePoll = r)))
    vm.quickConnectSecret = 'secret'
    const before = vi.getTimerCount()

    const polling = vm.pollQuickConnect()
    vm.cancelQuickConnect()
    resolvePoll(false)
    await polling

    // The in-flight poll must not schedule another round after the user
    // backed out, or the code keeps being polled with nothing on screen.
    expect(vm.quickConnectTimer).toBeNull()
    expect(vi.getTimerCount()).toBe(before)
  })

  it('schedules the next poll while approval is still pending', async () => {
    vi.useFakeTimers()
    const { vm, auth } = await mountLogin()
    auth.pollJellyfinQuickConnect = vi.fn().mockResolvedValue(false)
    vm.quickConnectSecret = 'secret'
    // Counted as a delta: Vuetify keeps a timer of its own alive under the
    // mounted form, so the absolute count is not this view's to assert on.
    const before = vi.getTimerCount()

    await vm.pollQuickConnect()

    expect(vi.getTimerCount()).toBe(before + 1)
    expect(vm.quickConnectTimer).not.toBeNull()
    vm.cancelQuickConnect()
  })

  it('returns to the code screen when polling errors out', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { vm, auth } = await mountLogin()
    auth.pollJellyfinQuickConnect = vi.fn().mockRejectedValue(new Error('gone'))
    vm.quickConnectCode = '123456'
    vm.quickConnectSecret = 'secret'

    await vm.pollQuickConnect()

    // Leaving a now-dead code on screen would offer no way to retry.
    expect(vm.quickConnectCode).toBeNull()
    expect(vm.quickConnectSecret).toBeNull()
  })

  it('does nothing without a secret', async () => {
    const { vm, auth } = await mountLogin()

    await vm.pollQuickConnect()

    expect(auth.pollJellyfinQuickConnect).not.toHaveBeenCalled()
  })
})

describe('ServerLoginView Plex polling', () => {
  const server = (name: string): PlexServer =>
    ({ name, clientIdentifier: name, connections: [] }) as unknown as PlexServer

  it('discards a result the user already cancelled', async () => {
    const { vm, auth } = await mountLogin()
    let resolvePoll: (v: { accountToken: string; username: string } | null) => void = () => {}
    auth.pollPlexAuth = vi.fn().mockReturnValue(new Promise((r) => (resolvePoll = r)))
    vm.plexPinId = 7

    const polling = vm.pollPlexLogin()
    vm.cancelPlexLogin()
    resolvePoll({ accountToken: 't', username: 'someone' })
    await polling

    // An approval that lands after the user backed out must not sign them
    // in behind a screen they already left.
    expect(auth.fetchPlexServers).not.toHaveBeenCalled()
    expect(vm.plexUsername).toBe('')
  })

  it('signs straight in when the account has exactly one server', async () => {
    const { vm, auth, navigate } = await mountLogin()
    auth.pollPlexAuth = vi.fn().mockResolvedValue({ accountToken: 't', username: 'someone' })
    auth.fetchPlexServers = vi.fn().mockResolvedValue([server('home')])
    vm.plexPinId = 7

    await vm.pollPlexLogin()

    // The account token rides along so connect can confirm who this is.
    expect(auth.selectPlexServer).toHaveBeenCalledWith(expect.anything(), 'someone', 't')
    expect(navigate).toHaveBeenCalled()
    expect(vm.plexPickingServer).toBe(false)
  })

  it('asks which server when the account has several', async () => {
    const { vm, auth } = await mountLogin()
    auth.pollPlexAuth = vi.fn().mockResolvedValue({ accountToken: 't', username: 'someone' })
    auth.fetchPlexServers = vi.fn().mockResolvedValue([server('home'), server('work')])
    vm.plexPinId = 7

    await vm.pollPlexLogin()

    expect(vm.plexPickingServer).toBe(true)
    expect(vm.plexServers).toHaveLength(2)
    expect(auth.selectPlexServer).not.toHaveBeenCalled()
  })

  it('reports an account with no servers instead of hanging on the code', async () => {
    const { vm, auth } = await mountLogin()
    auth.pollPlexAuth = vi.fn().mockResolvedValue({ accountToken: 't', username: 'someone' })
    auth.fetchPlexServers = vi.fn().mockResolvedValue([])
    vm.plexPinId = 7

    await vm.pollPlexLogin()

    expect(auth.loginError).toBeTruthy()
    expect(vm.plexPinId).toBeNull()
  })
})

describe('ServerLoginView teardown', () => {
  it('stops both pollers when the view goes away', async () => {
    vi.useFakeTimers()
    const { wrapper, vm, auth } = await mountLogin()
    auth.pollJellyfinQuickConnect = vi.fn().mockResolvedValue(false)
    auth.pollPlexAuth = vi.fn().mockResolvedValue(null)
    vm.quickConnectSecret = 'secret'
    vm.plexPinId = 7
    const before = vi.getTimerCount()
    await vm.pollQuickConnect()
    await vm.pollPlexLogin()
    expect(vi.getTimerCount()).toBe(before + 2)

    wrapper.unmount()

    // Both timers re-arm themselves, so one left running would keep polling
    // a signed-out backend for the life of the app.
    expect(vm.quickConnectTimer).toBeNull()
    expect(vm.plexTimer).toBeNull()
    expect(vi.getTimerCount()).toBeLessThanOrEqual(before)
  })
})

describe('ServerLoginView and the own library', () => {
  const OWN = 'http://127.0.0.1:7072'
  const BESIDE: Partial<Health> = { own_library_url: OWN }
  const OTHER_LOCK = { server_lock: { url: 'https://music.example', server_type: 'subsonic' } }
  const SIGN_IN = { username: 'Owner', password: 'gen', admin: true }

  function tiles(wrapper: Awaited<ReturnType<typeof mountLogin>>['wrapper']) {
    return wrapper.findAll('.server-type-tile')
  }

  it('is a fourth server, first, signed in to at its own address', async () => {
    const { wrapper, vm, auth } = await mountLogin({ health: BESIDE })
    auth.login = vi.fn(async (params: { serverUrl: string }) => {
      auth.serverUrl = params.serverUrl
    }) as typeof auth.login
    expect(tiles(wrapper)).toHaveLength(4)
    expect(vm.selectedServerType).toBe('beacon')
    // Nothing to type: no address, nothing advanced.
    expect(wrapper.find('.login-server-url').exists()).toBe(false)
    expect(wrapper.text()).not.toContain(OWN)

    Object.assign(vm, { username: 'thomas', password: 'pw' })
    await vm.submit()
    expect(auth.login).toHaveBeenCalledWith(
      expect.objectContaining({ serverUrl: OWN, serverType: 'subsonic', internalUrl: undefined }),
    )
    // Nobody types it, so it is no suggestion either.
    expect(vm.recentServerUrls).toEqual([])
  })

  // The desktop app has no library beside it: a Beacon server's is signed
  // in to by its address, with the account's own password.
  it('is signed in to by its address in the desktop app', async () => {
    const w = window as unknown as { api?: unknown }
    w.api = {}
    try {
      const { wrapper, vm, auth } = await mountLogin({ health: {} })
      auth.login = vi.fn(async (params: { serverUrl: string }) => {
        auth.serverUrl = params.serverUrl
      }) as typeof auth.login
      await tiles(wrapper)[0]!.trigger('click')
      expect(vm.selectedServerType).toBe('beacon')
      expect(wrapper.find('.login-server-url').exists()).toBe(true)

      Object.assign(vm, { serverUrl: 'https://beacon.example', username: 'thomas', password: 'pw' })
      await vm.submit()
      expect(auth.login).toHaveBeenCalledWith(
        expect.objectContaining({ serverUrl: 'https://beacon.example', serverType: 'subsonic' }),
      )
      expect(vm.recentServerUrls).toContain('https://beacon.example')
    } finally {
      delete w.api
    }
  })

  it('leaves the other servers open beside it', async () => {
    const { wrapper, vm, auth } = await mountLogin({ health: BESIDE })
    await tiles(wrapper)[1]!.trigger('click')
    expect(vm.selectedServerType).toBe('subsonic')
    expect(wrapper.find('.login-server-url').exists()).toBe(true)

    Object.assign(vm, { serverUrl: 'https://nav.example', username: 'thomas', password: 'pw' })
    await vm.submit()
    expect(auth.login).toHaveBeenCalledWith(
      expect.objectContaining({ serverUrl: 'https://nav.example', serverType: 'subsonic' }),
    )
  })

  it('starts on the server signed in to last when that was another', async () => {
    useAuthStore().serverUrl = 'https://nav.example'
    const { vm } = await mountLogin({ health: BESIDE })
    expect(vm.selectedServerType).toBe('subsonic')
    expect(vm.serverUrl).toBe('https://nav.example')
  })

  it('shows the setup instead of the login before the first account', async () => {
    useAuthStore().serverUrl = 'https://nav.example'
    vi.mocked(getOwnLibrarySetup).mockResolvedValue('first')
    const { wrapper, auth, navigate } = await mountLogin({ health: BESIDE })

    expect(wrapper.findComponent(OwnLibrarySetup).exists()).toBe(true)
    expect(wrapper.find('input[name="password"]').exists()).toBe(false)

    wrapper.findComponent(OwnLibrarySetup).vm.$emit('done', SIGN_IN)
    await flushPromises()
    expect(auth.login).toHaveBeenCalledWith(
      expect.objectContaining({ serverUrl: OWN, signedIn: SIGN_IN }),
    )
    expect(navigate).toHaveBeenCalled()
  })

  it('leaves the setup for another server', async () => {
    vi.mocked(getOwnLibrarySetup).mockResolvedValue('first')
    const { wrapper } = await mountLogin({ health: BESIDE })
    await tiles(wrapper)[2]!.trigger('click')
    expect(wrapper.findComponent(OwnLibrarySetup).exists()).toBe(false)
    expect(wrapper.find('input[name="password"]').exists()).toBe(true)
  })

  it('offers the reset beside its login only while a reset code waits', async () => {
    vi.mocked(getOwnLibrarySetup).mockResolvedValue('reset')
    const { wrapper } = await mountLogin({ health: BESIDE })
    expect(wrapper.findComponent(OwnLibrarySetup).exists()).toBe(false)

    await wrapper.find('.login-reset').trigger('click')
    expect(wrapper.findComponent(OwnLibrarySetup).props('mode')).toBe('reset')

    wrapper.findComponent(OwnLibrarySetup).vm.$emit('cancel')
    await flushPromises()
    expect(wrapper.findComponent(OwnLibrarySetup).exists()).toBe(false)

    await tiles(wrapper)[1]!.trigger('click')
    expect(wrapper.find('.login-reset').exists()).toBe(false)
  })

  it('asks a locked server for no setup, which would hold the form up', async () => {
    const { wrapper } = await mountLogin({ health: OTHER_LOCK })
    expect(getOwnLibrarySetup).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('https://music.example')
  })

  // Without a library beside it, a Beacon signs in to another's by its
  // address, like a Navidrome, and says how it gets one of its own.
  it('signs in to another Beacon where none runs beside it', async () => {
    const { wrapper, vm, auth } = await mountLogin()
    expect(getOwnLibrarySetup).not.toHaveBeenCalled()
    expect(wrapper.find('.login-reset').exists()).toBe(false)
    await tiles(wrapper)[0]!.trigger('click')
    expect(wrapper.find('.login-server-url').exists()).toBe(true)
    expect(wrapper.text()).toContain(i18n.global.t('auth.beaconNoLibrary'))

    Object.assign(vm, { serverUrl: 'https://beacon.example', username: 'thomas', password: 'pw' })
    await vm.submit()
    expect(auth.login).toHaveBeenCalledWith(
      expect.objectContaining({ serverUrl: 'https://beacon.example', serverType: 'subsonic' }),
    )
  })

  it('offers what another Beacon may need under Advanced, not the one beside it', async () => {
    vi.stubGlobal('isSecureContext', true)
    const { wrapper, vm, auth } = await mountLogin({ health: BESIDE })
    expect(wrapper.find('.login-options').exists()).toBe(false)

    vm.beaconTarget = 'elsewhere'
    vm.serverUrl = 'https://beacon.example'
    await flushPromises()
    expect(wrapper.find('.login-options').exists()).toBe(true)

    Object.assign(vm, { username: 'thomas', password: 'pw', internalUrl: 'http://lan:7070' })
    vm.accessKind = 'basic'
    vm.accessFields.username = 'me'
    await flushPromises()
    const submit = () => wrapper.find('button[type="submit"]').attributes('disabled')
    expect(submit()).toBeDefined()
    vm.accessFields.password = 'app'
    await vm.submit()
    expect(auth.login).toHaveBeenCalledWith(
      expect.objectContaining({
        internalUrl: 'http://lan:7070',
        access: { kind: 'basic', username: 'me', password: 'app' },
      }),
    )

    // Left half filled in, it does not hold up the library beside it.
    vm.accessFields.password = ''
    vm.beaconTarget = 'here'
    await flushPromises()
    expect(submit()).toBeUndefined()
    vi.unstubAllGlobals()
  })

  it("signs in to another Beacon's library beside its own, without the setup", async () => {
    vi.mocked(getOwnLibrarySetup).mockResolvedValue('first')
    const { wrapper, vm, auth } = await mountLogin({ health: BESIDE })
    expect(wrapper.findComponent(OwnLibrarySetup).exists()).toBe(true)

    vm.beaconTarget = 'elsewhere'
    await flushPromises()
    expect(wrapper.findComponent(OwnLibrarySetup).exists()).toBe(false)
    expect(wrapper.find('.login-server-url').exists()).toBe(true)

    Object.assign(vm, { serverUrl: 'https://beacon.example', username: 'thomas', password: 'pw' })
    await vm.submit()
    expect(auth.login).toHaveBeenCalledWith(
      expect.objectContaining({ serverUrl: 'https://beacon.example', serverType: 'subsonic' }),
    )
  })
})

describe('ServerLoginView sharing with the Beacon signed in to', () => {
  const w = window as unknown as { api?: unknown }
  const PAIRED = { available: true, linked: true, url: 'https://beacon.example' }

  beforeEach(() => {
    w.api = {}
  })
  afterEach(() => {
    delete w.api
  })

  async function signInToABeacon(opts: { health?: Partial<Health> } = {}) {
    const mounted = await mountLogin({ health: opts.health ?? {} })
    await mounted.wrapper.findAll('.server-type-tile')[0]!.trigger('click')
    Object.assign(mounted.vm, {
      serverUrl: 'https://beacon.example',
      username: 'thomas',
      password: 'pw',
    })
    await flushPromises()
    return mounted
  }

  it('pairs with it in the same step, before the app opens', async () => {
    let answer!: (status: typeof PAIRED) => void
    vi.mocked(pairServerLinkBySignIn).mockReturnValue(new Promise((done) => (answer = done)))
    const { wrapper, vm, navigate } = await signInToABeacon()
    expect(wrapper.find('.login-share input').element).toHaveProperty('checked', true)

    const submitted = vm.submit()
    await flushPromises()
    // The server's settings replace these, so the app waits for them.
    expect(navigate).not.toHaveBeenCalled()
    answer(PAIRED)
    await submitted

    expect(pairServerLinkBySignIn).toHaveBeenCalledWith(expect.stringContaining('Beacon'))
    expect(useServerLinkStore().status).toEqual(PAIRED)
    expect(syncWithAccount).toHaveBeenCalled()
    expect(navigate).toHaveBeenCalled()
  })

  it("waits for the server's settings before the app opens", async () => {
    let synced!: () => void
    vi.mocked(syncWithAccount).mockReturnValue(new Promise<void>((done) => (synced = done)))
    const { vm, navigate } = await signInToABeacon()
    const submitted = vm.submit()
    await flushPromises()
    expect(navigate).not.toHaveBeenCalled()
    synced()
    await submitted
    expect(navigate).toHaveBeenCalled()
  })

  it('leaves the server alone when the box is cleared', async () => {
    const { wrapper, vm, navigate } = await signInToABeacon()
    await wrapper.find('.login-share input').setValue(false)
    await vm.submit()
    expect(pairServerLinkBySignIn).not.toHaveBeenCalled()
    expect(navigate).toHaveBeenCalled()
  })

  it('does not pair when the login itself fails', async () => {
    const { vm, auth } = await signInToABeacon()
    auth.login = vi.fn().mockRejectedValue(new Error('wrong password'))
    await vm.submit()
    expect(pairServerLinkBySignIn).not.toHaveBeenCalled()
  })

  it('says why when the server would not pair, and signs in anyway', async () => {
    vi.mocked(pairServerLinkBySignIn).mockResolvedValue({
      available: true,
      linked: false,
      error: 'unreachable',
    })
    const { vm, navigate, emit } = await signInToABeacon()
    await vm.submit()
    expect(navigate).toHaveBeenCalled()
    expect(useServerLinkStore().status).toBeNull()
    const [, toast] = emit.mock.lastCall!
    expect(toast.message).toContain(i18n.global.t('settings.serverLinkUnreachable'))
    expect(toast.message).toContain(i18n.global.t('auth.shareWithServerLater'))
  })

  it('says nothing when the desktop is paired already', async () => {
    vi.mocked(pairServerLinkBySignIn).mockRejectedValue(
      new ConnectApiError('409', { detail: 'already_paired' }),
    )
    const { vm, navigate, emit } = await signInToABeacon()
    await vm.submit()
    expect(navigate).toHaveBeenCalled()
    expect(emit).not.toHaveBeenCalledWith('toast', expect.anything())
  })

  it('still signs in when the pairing request fails outright', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.mocked(pairServerLinkBySignIn).mockRejectedValue(new Error('connect down'))
    const { vm, navigate, emit } = await signInToABeacon()
    await vm.submit()
    expect(navigate).toHaveBeenCalled()
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'information' }))
  })

  it('is not offered for a Navidrome, nor in a browser', async () => {
    const { wrapper, vm } = await signInToABeacon()
    await wrapper.findAll('.server-type-tile')[1]!.trigger('click')
    expect(wrapper.find('.login-share').exists()).toBe(false)
    await vm.submit()
    expect(pairServerLinkBySignIn).not.toHaveBeenCalled()

    delete w.api
    const browser = await signInToABeacon()
    expect(browser.wrapper.find('.login-share').exists()).toBe(false)
  })
})
