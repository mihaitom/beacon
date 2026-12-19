// The log view: connect filters and counts (connect/core/log_reader.py, with
// its own tests); these cover what the dialog does with that - which
// filters it asks for, how following merges new lines in, the download.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import {
  getLog,
  getLogFile,
  getLogNames,
  getLogSince,
  type LogEntry,
  type LogView,
} from '@/services/connect/diagnostics'
import { saveBlob } from '@/services/download'
import DiagnosticsLogDialog from '../DiagnosticsLogDialog.vue'

vi.mock('@/services/connect/diagnostics', () => ({
  getLog: vi.fn(),
  getLogSince: vi.fn(),
  getLogFile: vi.fn(),
  getLogNames: vi.fn(async () => ({ speakers: ['Kitchen'], accounts: ['alice'], hosts: [] })),
  getLogSources: vi.fn(async () => ['connect']),
}))
vi.mock('@/services/download', () => ({ saveBlob: vi.fn() }))

const vuetify = createVuetify({ components, directives })
const emit = vi.fn()

function entry(pos: number, t: string, message: string, extra: Partial<LogEntry> = {}): LogEntry {
  return {
    key: `0:${pos}`,
    t,
    level: 'INFO',
    source: 'delivery',
    message,
    more: [],
    restart: false,
    live: true,
    pos,
    ...extra,
  }
}

function view(entries: LogEntry[], extra: Partial<LogView> = {}): LogView {
  return {
    entries,
    matched: entries.length,
    truncated: false,
    categories: { delivery: entries.length },
    problems: 1,
    first: '2026-12-09T23:58:02',
    last: '2026-12-10T00:00:03',
    size: 2048,
    cursor: '7:300',
    histogram: [],
    restarts: [],
    ...extra,
  }
}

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
  source: string
  query: string | null
  problems: boolean
  categories: string[]
  range: { start: string; end: string }
  failed: boolean
  atEnd: boolean
  unseen: number
  problemCount: number
  categoryCounts: Record<string, number>
  entries: LogEntry[]
  rows: { kind: string; label?: string; entry?: LogEntry }[]
  follow: () => Promise<void>
  download: () => Promise<void>
  resetFilters: () => void
}

const lastFilters = () => vi.mocked(getLog).mock.calls.at(-1)?.[1]

describe('DiagnosticsLogDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getLog).mockResolvedValue(
      view([
        entry(0, '2026-12-09T23:58:02', '[start] connect is starting', { restart: true }),
        entry(60, '2026-12-09T23:59:40', 'Polling'),
        entry(120, '2026-12-10T00:00:03', 'room B stopped', { level: 'ERROR' }),
      ]),
    )
  })

  afterEach(() => {
    vi.clearAllMocks()
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('marks each new day and each restart between the entries', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    expect(vm.rows.map((row) => row.kind)).toEqual(['day', 'restart', 'entry', 'day', 'entry'])
    expect(vm.rows[1]?.label).toBe('23:58:02')
  })

  it('asks connect again with every filter', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    vm.problems = true
    vm.categories = ['delivery', 'mix']
    vm.range = { start: '2026-12-10T00:00:00', end: '2026-12-10T23:59:59' }
    await flushPromises()

    expect(lastFilters()).toEqual({
      start: '2026-12-10T00:00:00',
      end: '2026-12-10T23:59:59',
      problems: true,
      categories: ['delivery', 'mix'],
      query: '',
    })

    vm.resetFilters()
    await flushPromises()
    expect(lastFilters()).toMatchObject({ problems: false, categories: [], start: '' })
  })

  it('narrows to warnings and errors from the rail', async () => {
    mountDialog()
    await flushPromises()

    const row = [...document.querySelectorAll<HTMLElement>('.log-rail .log-facet')].find((r) =>
      r.textContent?.includes(i18n.global.t('settings.logLevelProblems')),
    )
    row!.click()
    await flushPromises()

    expect(lastFilters()?.problems).toBe(true)
  })

  it('waits for the typing to stop before searching', async () => {
    vi.useFakeTimers()
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()
    const calls = vi.mocked(getLog).mock.calls.length

    vm.query = 'tim'
    await flushPromises()
    vm.query = 'timed out'
    await flushPromises()
    vi.advanceTimersByTime(300)
    await flushPromises()

    expect(vi.mocked(getLog).mock.calls.length).toBe(calls + 1)
    expect(lastFilters()?.query).toBe('timed out')
  })

  it('drops an answer that a newer question overtook', async () => {
    let answerSlow: (value: LogView) => void = () => {}
    vi.mocked(getLog)
      .mockResolvedValueOnce(view([]))
      .mockImplementationOnce(() => new Promise((resolve) => (answerSlow = resolve)))
      .mockResolvedValueOnce(view([entry(0, '2026-12-10T08:00:00', 'errors only')]))
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    vm.source = 'app'
    await flushPromises()
    vm.problems = true
    await flushPromises()
    answerSlow(view([entry(0, '2026-12-10T08:00:00', 'everything')]))
    await flushPromises()

    expect(vm.entries.map((e) => e.message)).toEqual(['errors only'])
  })

  it('replaces the entries still being written and adds what is new', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()
    vi.mocked(getLogSince).mockResolvedValue({
      from_pos: 120,
      entries: [
        entry(120, '2026-12-10T00:00:03', 'room B stopped', {
          level: 'ERROR',
          more: ['Traceback (most recent call last):'],
        }),
        entry(300, '2026-12-10T00:00:09', 'room B back'),
      ],
      categories: { delivery: 1 },
      problems: 0,
      cursor: '7:360',
      size: 2108,
    })

    await vm.follow()

    expect(vm.entries.map((e) => e.message)).toEqual([
      '[start] connect is starting',
      'Polling',
      'room B stopped',
      'room B back',
    ])
    expect(vm.entries[2]?.more).toEqual(['Traceback (most recent call last):'])
    expect(vm.categoryCounts.delivery).toBe(4)
    expect(vi.mocked(getLogSince).mock.calls[0]?.[2]).toBe('7:300')
  })

  it('counts what arrives onto the last bar of the timeline', async () => {
    vi.mocked(getLog).mockResolvedValue(
      view([entry(120, '2026-12-10T00:00:03', 'room B stopped', { level: 'ERROR' })], {
        histogram: [
          [1, 0, 0],
          [2, 0, 1],
        ],
      }),
    )
    const vm = mountDialog().vm as unknown as DialogVm & {
      histogram: number[][]
      restarts: string[]
    }
    await flushPromises()
    vi.mocked(getLogSince).mockResolvedValue({
      from_pos: 300,
      entries: [
        entry(300, '2026-12-10T00:00:09', 'room B slow', { level: 'WARNING' }),
        entry(340, '2026-12-10T00:00:11', '[start] connect is starting', { restart: true }),
      ],
      categories: {},
      problems: 1,
      cursor: '7:380',
      size: 2128,
    })

    await vm.follow()

    expect(vm.histogram).toEqual([
      [1, 0, 0],
      [3, 1, 1],
    ])
    expect(vm.restarts).toEqual(['2026-12-10T00:00:11'])
  })

  it('leaves the list alone when only the last entry came again unchanged', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()
    const before = vm.entries
    vi.mocked(getLogSince).mockResolvedValue({
      from_pos: 120,
      entries: [{ ...before[2]! }],
      categories: {},
      problems: 0,
      cursor: '7:300',
      size: 2048,
    })

    await vm.follow()

    // The same array: nothing to redraw, so nothing flickers.
    expect(vm.entries).toBe(before)
  })

  it('counts what arrives while the reader is further up, instead of jumping', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()
    vm.atEnd = false
    vi.mocked(getLogSince).mockResolvedValue({
      from_pos: 300,
      entries: [entry(300, '2026-12-10T00:00:09', 'one'), entry(360, '2026-12-10T00:00:10', 'two')],
      categories: {},
      problems: 1,
      cursor: '7:420',
      size: 2200,
    })

    await vm.follow()

    expect(vm.unseen).toBe(2)
    expect(vm.problemCount).toBe(2)
  })

  it('starts over when connect says the file was rotated', async () => {
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()
    const calls = vi.mocked(getLog).mock.calls.length
    vi.mocked(getLogSince).mockResolvedValue({ reset: true })

    await vm.follow()
    await flushPromises()

    expect(vi.mocked(getLog).mock.calls.length).toBe(calls + 1)
  })

  it('does not follow a log that no longer grows', async () => {
    vi.mocked(getLog).mockResolvedValue(view([], { cursor: null }))
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    await vm.follow()

    expect(getLogSince).not.toHaveBeenCalled()
  })

  it('says so when the log cannot be loaded', async () => {
    vi.mocked(getLog).mockRejectedValue(new Error('403'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    expect(vm.failed).toBe(true)
  })

  it('saves the chosen log as filtered, named after it', async () => {
    const file = new Blob(['the log'])
    vi.mocked(getLogFile).mockResolvedValue(file)
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()

    await vm.download()
    expect(saveBlob).toHaveBeenLastCalledWith(
      expect.any(Blob),
      expect.stringMatching(/^beacon-\d{8}-\d{4}\.log$/),
    )

    vm.source = 'app-previous'
    vm.problems = true
    await vm.download()
    expect(getLogFile).toHaveBeenLastCalledWith(
      'app-previous',
      expect.objectContaining({ problems: true }),
    )
    expect(saveBlob).toHaveBeenLastCalledWith(
      expect.any(Blob),
      expect.stringMatching(/^beacon-app-previous-\d{8}-\d{4}\.log$/),
    )
  })

  it('replaces a speaker found after it was opened, in the view and the download', async () => {
    vi.useFakeTimers()
    vi.mocked(getLog).mockResolvedValue(view([entry(0, '2026-12-10T00:00:01', 'Kitchen gone')]))
    vi.mocked(getLogNames).mockResolvedValueOnce({ speakers: [], accounts: [], hosts: [] })
    const vm = mountDialog().vm as unknown as DialogVm
    await flushPromises()
    const shown = () => vm.rows.find((r) => r.kind === 'entry')?.entry?.message
    expect(shown()).toBe('Kitchen gone')

    // connect's first scan is through by the next time it is asked.
    await vi.advanceTimersByTimeAsync(30_000)
    expect(shown()).toBe('room A gone')

    vi.mocked(getLogNames).mockResolvedValueOnce({
      speakers: ['Kitchen', 'Attic'],
      accounts: [],
      hosts: [],
    })
    vi.mocked(getLogFile).mockResolvedValue(new Blob(['Kitchen, Attic\n']))
    await vm.download()
    const saved = vi.mocked(saveBlob).mock.lastCall?.[0] as Blob
    expect(await saved.text()).toBe('room A, room B\n')
  })

  it('says when only addresses could be replaced', async () => {
    vi.mocked(getLogNames).mockRejectedValueOnce(new Error('connect too old'))
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    mountDialog()
    await flushPromises()

    expect(document.querySelector('.log-foot__privacy')?.textContent).toContain(
      i18n.global.t('settings.logHintAddressesOnly'),
    )
  })

  it('shows and saves the log anonymized, unless switched off', async () => {
    vi.mocked(getLog).mockResolvedValue(
      view([
        entry(0, '2026-12-10T00:00:01', 'Kitchen gone from 192.168.1.20', {
          more: ['alice was casting'],
        }),
      ]),
    )
    vi.mocked(getLogFile).mockResolvedValue(new Blob(['Kitchen at 192.168.1.20 for alice\n']))
    const vm = mountDialog().vm as unknown as DialogVm & { anonymize: boolean }
    await flushPromises()
    const shown = () => vm.rows.find((r) => r.kind === 'entry')?.entry

    expect(shown()?.message).toBe('room A gone from 10.0.0.1')
    expect(shown()?.more).toEqual(['user 1 was casting'])
    await vm.download()
    const saved = vi.mocked(saveBlob).mock.lastCall?.[0] as Blob
    expect(await saved.text()).toBe('room A at 10.0.0.1 for user 1\n')

    vm.anonymize = false
    expect(shown()?.message).toBe('Kitchen gone from 192.168.1.20')
    await vm.download()
    const real = vi.mocked(saveBlob).mock.lastCall?.[0] as Blob
    expect(await real.text()).toBe('Kitchen at 192.168.1.20 for alice\n')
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
