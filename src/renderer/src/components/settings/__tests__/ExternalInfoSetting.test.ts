// The administrator's switch for asking Deezer and ListenBrainz: shows
// what the library says, and goes back when a change fails.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import ExternalInfoSetting from '../ExternalInfoSetting.vue'
import { changeOwnLibrarySettings, getOwnLibrarySettings } from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', () => ({
  getOwnLibrarySettings: vi.fn(),
  changeOwnLibrarySettings: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

function mountIt() {
  const emit = vi.fn()
  const wrapper = mount(ExternalInfoSetting, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
  return {
    wrapper,
    emit,
    vm: wrapper.vm as unknown as { on: boolean | null; change(on: boolean): Promise<void> },
  }
}

describe('ExternalInfoSetting', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getOwnLibrarySettings).mockReset().mockResolvedValue({ externalInfo: true })
    vi.mocked(changeOwnLibrarySettings).mockReset()
  })

  it('switches off and keeps what the library answered', async () => {
    vi.mocked(changeOwnLibrarySettings).mockResolvedValue({ externalInfo: false })
    const { vm } = mountIt()
    await flushPromises()
    expect(vm.on).toBe(true)
    await vm.change(false)
    expect(changeOwnLibrarySettings).toHaveBeenCalledWith({ externalInfo: false })
    expect(vm.on).toBe(false)
  })

  it('goes back and says so when the change fails', async () => {
    vi.mocked(changeOwnLibrarySettings).mockRejectedValue(new Error('gone'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { vm, emit } = mountIt()
    await flushPromises()
    await vm.change(false)
    expect(vm.on).toBe(true)
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })
})
