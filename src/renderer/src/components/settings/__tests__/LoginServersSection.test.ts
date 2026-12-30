// Who sees the list of servers people sign in at, and that nothing on it
// changes without a second question - allowing a server hands its
// administrators this Beacon.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  allowLoginServer,
  getLoginServers,
  removeLoginServer,
  type LoginServers,
} from '@/services/connect/loginServers'
import { useAuthStore } from '@/stores/auth'
import LoginServersSection from '../LoginServersSection.vue'

vi.mock('@/services/connect/loginServers', () => ({
  getLoginServers: vi.fn(),
  allowLoginServer: vi.fn(),
  removeLoginServer: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const server = (host: string) => ({
  server_type: 'subsonic' as const,
  server_url: `http://${host}`,
  address: `http://${host}`,
})
const LIST: LoginServers = {
  allowed: [
    { ...server('home'), mine: true },
    { ...server('friend'), mine: false },
  ],
  asked: [{ ...server('stranger'), at: 1_800_000_000 }],
}
const emit = vi.fn()

async function mountSection() {
  const wrapper = mount(LoginServersSection, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
  await flushPromises()
  return wrapper
}

type Section = Awaited<ReturnType<typeof mountSection>>

const rowOf = (wrapper: Section, host: string) =>
  wrapper.findAll('li').find((row) => row.text().includes(host))!

/** The dialog is teleported to the body; its last button is the one that
 * goes ahead. */
async function goAhead(): Promise<void> {
  const buttons = [...document.querySelectorAll<HTMLElement>('.v-dialog .v-card-actions button')]
  buttons.at(-1)!.click()
  await flushPromises()
}

describe('LoginServersSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    useAuthStore().isAdmin = true
    vi.mocked(getLoginServers).mockResolvedValue(LIST)
  })
  afterEach(() => {
    vi.useRealTimers()
    window.api = undefined as unknown as typeof window.api
    document.body.innerHTML = ''
  })

  it('is an administrator’s, and never the desktop app’s', async () => {
    useAuthStore().isAdmin = null
    expect((await mountSection()).find('section').exists()).toBe(false)
    useAuthStore().isAdmin = true
    window.api = {} as typeof window.api
    expect((await mountSection()).find('section').exists()).toBe(false)
    expect(getLoginServers).not.toHaveBeenCalled()
  })

  it('appears when the role arrives late', async () => {
    useAuthStore().isAdmin = null
    const wrapper = await mountSection()
    useAuthStore().isAdmin = true
    await flushPromises()
    expect(wrapper.find('section').exists()).toBe(true)
  })

  it('is not there where whoever runs Beacon has settled it', async () => {
    vi.mocked(getLoginServers).mockRejectedValue(new ConnectApiError('', {}, 404))
    expect((await mountSection()).find('section').exists()).toBe(false)
  })

  it('allows a server that was tried, once asked twice', async () => {
    const wrapper = await mountSection()
    vi.mocked(allowLoginServer).mockResolvedValue({
      allowed: [...LIST.allowed, { ...server('stranger'), mine: false }],
      asked: [],
    })
    await rowOf(wrapper, 'stranger').find('button').trigger('click')
    expect(allowLoginServer).not.toHaveBeenCalled()
    await goAhead()
    expect(allowLoginServer).toHaveBeenCalledWith(LIST.asked[0])
    expect(rowOf(wrapper, 'stranger').findAll('button')).toHaveLength(1)
  })

  it('removes any server but the one this account is on', async () => {
    const wrapper = await mountSection()
    expect(rowOf(wrapper, 'home').find('button').exists()).toBe(false)
    vi.mocked(removeLoginServer).mockResolvedValue({ allowed: [LIST.allowed[0]!], asked: [] })
    await rowOf(wrapper, 'friend').find('button').trigger('click')
    expect(removeLoginServer).not.toHaveBeenCalled()
    await goAhead()
    expect(removeLoginServer).toHaveBeenCalledWith(LIST.allowed[1])
    expect(rowOf(wrapper, 'friend')).toBeUndefined()
  })

  it('shows a sign-in that was refused while the list is open', async () => {
    vi.useFakeTimers()
    vi.mocked(getLoginServers).mockResolvedValue({ ...LIST, asked: [] })
    const wrapper = await mountSection()
    expect(rowOf(wrapper, 'stranger')).toBeUndefined()
    vi.mocked(getLoginServers).mockResolvedValue(LIST)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(rowOf(wrapper, 'stranger').exists()).toBe(true)

    wrapper.unmount()
    vi.mocked(getLoginServers).mockClear()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getLoginServers).not.toHaveBeenCalled()
  })

  it('does not bring a server back with a list from before the change', async () => {
    vi.useFakeTimers()
    const wrapper = await mountSection()
    let answerLate!: (list: LoginServers) => void
    vi.mocked(getLoginServers).mockReturnValue(new Promise((resolve) => (answerLate = resolve)))
    await vi.advanceTimersByTimeAsync(10_000)
    vi.mocked(removeLoginServer).mockResolvedValue({ ...LIST, asked: [] })
    await rowOf(wrapper, 'stranger').findAll('button')[1]!.trigger('click')
    await flushPromises()
    answerLate(LIST)
    await flushPromises()
    expect(rowOf(wrapper, 'stranger')).toBeUndefined()
  })

  it('says so when a change fails, and shows what is true now', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = await mountSection()
    vi.mocked(removeLoginServer).mockRejectedValue(new Error('gone'))
    await rowOf(wrapper, 'stranger').findAll('button')[1]!.trigger('click')
    await flushPromises()
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
    expect(getLoginServers).toHaveBeenCalledTimes(2)
  })
})
