// The log view: the end of connect's log with warnings and errors a click
// away, a search, and the whole file to download. These cover the filters
// and the download - not the copy or the layout.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { getLog, getLogFile } from '@/services/connect/diagnostics'
import { saveBlob } from '@/services/download'
import DiagnosticsLogDialog from '../DiagnosticsLogDialog.vue'

vi.mock('@/services/connect/diagnostics', () => ({ getLog: vi.fn(), getLogFile: vi.fn() }))
vi.mock('@/services/download', () => ({ saveBlob: vi.fn() }))

const vuetify = createVuetify({ components, directives })
const emit = vi.fn()

function mountDialog() {
  return mount(DiagnosticsLogDialog, {
    props: { modelValue: true },
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
}

type DialogVm = {
  filter: string
  query: string | null
  failed: boolean
  shown: { entry: { message: string }; newDay: boolean }[]
  download: () => Promise<void>
}

const messages = (vm: DialogVm) => vm.shown.map((row) => row.entry.message)

describe('DiagnosticsLogDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getLog).mockResolvedValue({
      lines: [
        '2026-12-09 23:59:58 INFO    connect  Started',
        '2026-12-10 00:00:01 ERROR   delivery Kitchen stopped reading',
        'OSError: timed out',
        '2026-12-10 00:00:02 DEBUG   sonos    Polling',
      ],
      truncated: false,
      size: 2048,
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
    document.body.innerHTML = ''
  })

  it('shows every entry, with a line where a new day starts', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    expect(messages(vm)).toEqual(['Started', 'Kitchen stopped reading', 'Polling'])
    expect(vm.shown.map((row) => row.newDay)).toEqual([true, true, false])
  })

  it('narrows to warnings and errors', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    vm.filter = 'problems'
    expect(messages(vm)).toEqual(['Kitchen stopped reading'])
  })

  it('finds an entry by its traceback', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    vm.query = 'timed out'
    expect(messages(vm)).toEqual(['Kitchen stopped reading'])
    vm.query = null
    expect(messages(vm)).toHaveLength(3)
  })

  it('says so when the log cannot be loaded', async () => {
    vi.mocked(getLog).mockRejectedValue(new Error('403'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    expect(vm.failed).toBe(true)
  })

  it('saves the whole log as a .log file', async () => {
    const file = new Blob(['the log'])
    vi.mocked(getLogFile).mockResolvedValue(file)
    const vm = mountDialog().vm as unknown as DialogVm

    await vm.download()

    expect(saveBlob).toHaveBeenCalledWith(file, expect.stringMatching(/^beacon-\d{8}-\d{4}\.log$/))
  })

  it('reports a failed download instead of saving nothing quietly', async () => {
    vi.mocked(getLogFile).mockRejectedValue(new Error('down'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const vm = mountDialog().vm as unknown as DialogVm

    await vm.download()

    expect(saveBlob).not.toHaveBeenCalled()
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })
})
