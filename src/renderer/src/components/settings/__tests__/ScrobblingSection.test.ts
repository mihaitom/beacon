// Scrobble services of the own library: listed with what went wrong,
// removable, and added only once the service took the token.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import ScrobblingSection from '../ScrobblingSection.vue'
import ScrobbleTargetDialog from '../ScrobbleTargetDialog.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  addScrobbleTarget,
  listScrobbleTargets,
  removeScrobbleTarget,
  type ScrobbleTarget,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (original) => ({
  ...(await original<typeof import('@/services/connect/ownLibrary')>()),
  listScrobbleTargets: vi.fn(),
  removeScrobbleTarget: vi.fn(),
  addScrobbleTarget: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

const LISTENBRAINZ: ScrobbleTarget = {
  id: 'lb',
  kind: 'listenbrainz',
  url: 'https://api.listenbrainz.org',
  remoteUser: 'ann-lb',
  created: '2026-12-01T10:00:00Z',
  lastSent: '2026-12-13T10:00:00Z',
  problem: '',
  problemAt: null,
  waiting: 0,
}
const MALOJA: ScrobbleTarget = {
  ...LISTENBRAINZ,
  id: 'maloja',
  kind: 'custom',
  url: 'https://maloja.example/apis/listenbrainz',
  remoteUser: '',
  lastSent: null,
  problem: 'token',
  problemAt: '2026-12-13T10:00:00Z',
  waiting: 3,
}

function mountIt(component: unknown, props: Record<string, unknown> = {}) {
  const emit = vi.fn()
  const wrapper = mount(component as never, {
    props: props as never,
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
      stubs: { ScrobbleTargetDialog: true },
    },
  })
  return { wrapper, emit }
}

describe('ScrobblingSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(listScrobbleTargets).mockReset().mockResolvedValue([LISTENBRAINZ, MALOJA])
    vi.mocked(removeScrobbleTarget).mockReset().mockResolvedValue({})
  })

  it('says which service no longer takes its token, and what waits', async () => {
    const { wrapper } = mountIt(ScrobblingSection)
    await flushPromises()

    const rows = wrapper.findAll('.scrobbling__row')
    expect(rows).toHaveLength(2)
    expect(rows[0]!.find('.scrobbling__problem').exists()).toBe(false)
    expect(rows[1]!.text()).toContain('maloja.example')
    expect(rows[1]!.find('.scrobbling__problem').exists()).toBe(true)
    expect(rows[1]!.text()).toContain('3')
  })

  it('removes a service, and keeps one it could not remove', async () => {
    const { wrapper, emit } = mountIt(ScrobblingSection)
    await flushPromises()
    await wrapper.findAll('.scrobbling__remove')[1]!.trigger('click')
    await flushPromises()
    expect(removeScrobbleTarget).toHaveBeenCalledWith('maloja')
    expect(wrapper.findAll('.scrobbling__row')).toHaveLength(1)

    vi.mocked(removeScrobbleTarget).mockRejectedValue(new Error('gone'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await wrapper.find('.scrobbling__remove').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('.scrobbling__row')).toHaveLength(1)
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('takes a new token for the same address in place of the old entry', async () => {
    const { wrapper } = mountIt(ScrobblingSection)
    await flushPromises()
    const vm = wrapper.vm as unknown as { onSaved(t: ScrobbleTarget): void }
    vm.onSaved({ ...MALOJA, problem: '', waiting: 0 })
    await flushPromises()
    expect(wrapper.findAll('.scrobbling__row')).toHaveLength(2)
    expect(wrapper.find('.scrobbling__problem').exists()).toBe(false)
  })
})

type DialogVm = {
  kind: string
  url: string
  token: string
  urlError: string
  tokenError: string
  canSave: boolean
  save(): Promise<void>
}

describe('ScrobbleTargetDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(addScrobbleTarget).mockReset()
  })

  it('sends ListenBrainz without an address and hands the saved target on', async () => {
    vi.mocked(addScrobbleTarget).mockResolvedValue(LISTENBRAINZ)
    const { wrapper } = mountIt(ScrobbleTargetDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.url = 'https://left.over'
    vm.token = '  tok '
    await vm.save()

    expect(addScrobbleTarget).toHaveBeenCalledWith({
      kind: 'listenbrainz',
      url: undefined,
      token: 'tok',
    })
    expect(wrapper.emitted('saved')![0]).toEqual([LISTENBRAINZ])
    expect(wrapper.emitted('update:modelValue')![0]).toEqual([false])
    wrapper.unmount()
  })

  it('needs an address for another service', async () => {
    const { wrapper } = mountIt(ScrobbleTargetDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.kind = 'custom'
    vm.token = 'tok'
    expect(vm.canSave).toBe(false)
    vm.url = 'https://maloja.example'
    expect(vm.canSave).toBe(true)
    wrapper.unmount()
  })

  it('puts what the service said under the field it is about, and stays open', async () => {
    const { wrapper } = mountIt(ScrobbleTargetDialog, { modelValue: true })
    const vm = wrapper.vm as unknown as DialogVm
    vm.kind = 'custom'
    vm.url = 'https://maloja.example'
    vm.token = 'tok'

    vi.mocked(addScrobbleTarget).mockRejectedValueOnce(
      new ConnectApiError('422', { detail: 'scrobble_token' }),
    )
    await vm.save()
    expect(vm.tokenError).not.toBe('')
    expect(vm.urlError).toBe('')

    vi.mocked(addScrobbleTarget).mockRejectedValueOnce(
      new ConnectApiError('422', { detail: 'scrobble_unreachable' }),
    )
    await vm.save()
    expect(vm.urlError).not.toBe('')

    // ListenBrainz has no address field: said under the token.
    vm.kind = 'listenbrainz'
    vm.urlError = ''
    vi.mocked(addScrobbleTarget).mockRejectedValueOnce(
      new ConnectApiError('422', { detail: 'scrobble_unreachable' }),
    )
    await vm.save()
    expect(vm.urlError).toBe('')
    expect(vm.tokenError).not.toBe('')

    expect(wrapper.emitted('saved')).toBeUndefined()
    wrapper.unmount()
  })
})
