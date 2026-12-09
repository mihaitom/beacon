// The setup summary in Settings > System: the user ticks which parts to
// share. These cover that the choice decides what is copied and is kept on
// this device - not the copy or the layout.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { getDiagnostics } from '@/services/connect/diagnostics'
import { copyToClipboard } from '@/services/clipboard'
import DiagnosticsSection from '../DiagnosticsSection.vue'

vi.mock('@/services/connect/diagnostics', () => ({ getDiagnostics: vi.fn() }))
vi.mock('@/services/connect/logLevel', () => ({
  getLogLevel: vi.fn().mockResolvedValue({ level: 'INFO', levels: [] }),
  setLogLevel: vi.fn(),
}))
vi.mock('@/services/clipboard', () => ({ copyToClipboard: vi.fn().mockResolvedValue(true) }))

const vuetify = createVuetify({ components, directives })

function mountSection() {
  return mount(DiagnosticsSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit: vi.fn(), on: vi.fn(), off: vi.fn() } },
    },
  })
}

type SectionVm = { chosen: string[]; copyReport: () => Promise<void> }

describe('DiagnosticsSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.mocked(getDiagnostics).mockResolvedValue({
      servers: { main_version: '0.58.0', linked_versions: {} },
      speakers: { sonos: ['Sonos One'], airplay: [], chromecast: [], dlna: [] },
      install: {
        docker: true,
        os: 'Linux x86_64',
        python: '3.13.1',
        ffmpeg: '7.1',
        log_level: 'INFO',
        trusted_proxies_custom: false,
        audiomuse: false,
        lastfm: false,
        fanart_key: false,
      },
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('copies only the parts that are ticked, and remembers the choice', async () => {
    const wrapper = mountSection()
    await flushPromises()
    const vm = wrapper.vm as unknown as SectionVm

    vm.chosen = ['servers']
    await flushPromises()
    await vm.copyReport()

    const copied = vi.mocked(copyToClipboard).mock.calls[0]?.[0] ?? ''
    expect(copied).toContain('Main server')
    expect(copied).not.toContain('Sonos One')
    expect(JSON.parse(localStorage.getItem('beacon.diagnosticsSections')!)).toEqual(['servers'])

    const again = mountSection()
    await flushPromises()
    expect((again.vm as unknown as SectionVm).chosen).toEqual(['servers'])
  })

  it('still offers the summary when connect cannot answer', async () => {
    vi.mocked(getDiagnostics).mockRejectedValue(new Error('down'))
    vi.spyOn(console, 'error').mockImplementation(() => {})

    const wrapper = mountSection()
    await flushPromises()

    expect(wrapper.find('.diagnostics-report').text()).toContain('Main server')
  })
})
