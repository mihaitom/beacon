// The setup summary: each part's checkbox sits beside its own lines. These
// cover what is copied, that the choice is kept, and that the summary works
// without connect - not the copy or the layout.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { getDiagnostics } from '@/services/connect/diagnostics'
import { copyToClipboard } from '@/services/clipboard'
import DiagnosticsSummaryDialog from '../DiagnosticsSummaryDialog.vue'

vi.mock('@/services/connect/diagnostics', () => ({ getDiagnostics: vi.fn() }))
vi.mock('@/services/clipboard', () => ({ copyToClipboard: vi.fn().mockResolvedValue(true) }))

const vuetify = createVuetify({ components, directives })

function mountDialog() {
  return mount(DiagnosticsSummaryDialog, {
    props: { modelValue: true },
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
}

type DialogVm = {
  chosen: string[]
  toggle: (section: string, included: boolean) => void
  copy: () => Promise<void>
}

async function copied(vm: DialogVm): Promise<string> {
  await vm.copy()
  return vi.mocked(copyToClipboard).mock.calls.at(-1)?.[0] ?? ''
}

describe('DiagnosticsSummaryDialog', () => {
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
    document.body.innerHTML = ''
  })

  it('copies what is ticked and leaves out what is not', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    expect(await copied(vm)).toContain('1 × Sonos One')

    vm.toggle('speakers', false)
    const text = await copied(vm)
    expect(text).not.toContain('Sonos One')
    expect(text).toContain('Main server')
  })

  it('keeps the parts in their order when one is ticked again', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    vm.toggle('servers', false)
    vm.toggle('servers', true)
    expect(vm.chosen).toEqual(['servers', 'device', 'speakers', 'playback', 'setup'])
  })

  it('remembers the choice on this device', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    vm.toggle('device', false)
    await flushPromises()

    const again = mountDialog().vm as unknown as DialogVm
    expect(again.chosen).not.toContain('device')
  })

  it('still offers the summary when connect cannot answer', async () => {
    vi.mocked(getDiagnostics).mockRejectedValue(new Error('down'))
    vi.spyOn(console, 'error').mockImplementation(() => {})

    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    expect(await copied(vm)).toContain('Main server')
  })
})
