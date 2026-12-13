// The tools page's measuring: what a start asks the library for, following
// a run until it ends, and what each library still lacks.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import MeasureSection from '../MeasureSection.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  controlMeasuring,
  getMeasureStatus,
  listMeasureLibraries,
  startMeasuring,
  type MeasureLibrary,
  type MeasureStatus,
} from '@/services/connect/ownLibrary'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listMeasureLibraries: vi.fn(),
  getMeasureStatus: vi.fn(),
  startMeasuring: vi.fn(),
  controlMeasuring: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

const IDLE: MeasureStatus = {
  running: false,
  paused: false,
  albums: 0,
  albumsDone: 0,
  written: 0,
  unchanged: 0,
  readOnly: [],
  problems: [],
  problemCount: 0,
  started: null,
  finished: null,
}

const RUNNING: MeasureStatus = { ...IDLE, running: true, albums: 10, albumsDone: 3 }

function library(change: Partial<MeasureLibrary> = {}): MeasureLibrary {
  return {
    id: 1,
    name: 'Music',
    writable: true,
    songs: 100,
    writableSongs: 90,
    loudness: { done: 60, open: 25, unsure: 5 },
    tempo: { done: 90, open: 0, unsure: 0 },
    ...change,
  }
}

function mountIt() {
  const emit = vi.fn()
  const wrapper = mount(MeasureSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
    },
  })
  return { wrapper, emit }
}

function button(wrapper: ReturnType<typeof mountIt>['wrapper'], text: string) {
  const found = wrapper.findAll('button').find((b) => b.text() === text)
  if (!found) throw new Error(`no button "${text}"`)
  return found
}

describe('MeasureSection', () => {
  beforeEach(() => {
    vi.mocked(listMeasureLibraries).mockReset().mockResolvedValue([library()])
    vi.mocked(getMeasureStatus).mockReset().mockResolvedValue(IDLE)
    vi.mocked(startMeasuring).mockReset().mockResolvedValue(RUNNING)
    vi.mocked(controlMeasuring).mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('starts with what is missing, both kinds, no hardlinks', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Start measuring').trigger('click')
    expect(startMeasuring).toHaveBeenCalledWith({
      loudness: true,
      tempo: true,
      hardlinks: false,
      overwrite: false,
    })
  })

  it('overwrites when everything is to be measured again', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Everything again' + 'Overwrites the values already there').trigger(
      'click',
    )
    await button(wrapper, 'Start measuring').trigger('click')
    expect(startMeasuring).toHaveBeenCalledWith(expect.objectContaining({ overwrite: true }))
  })

  it('cannot start with nothing to measure, or with every library read-only', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    const vm = wrapper.vm as unknown as { request: { loudness: boolean; tempo: boolean } }
    vm.request.loudness = false
    vm.request.tempo = false
    await flushPromises()
    expect(button(wrapper, 'Start measuring').attributes('disabled')).toBeDefined()

    vi.mocked(listMeasureLibraries).mockResolvedValue([library({ writable: false })])
    const readOnly = mountIt().wrapper
    await flushPromises()
    expect(button(readOnly, 'Start measuring').attributes('disabled')).toBeDefined()
    expect(readOnly.text()).toContain('Every library is mounted read-only.')
  })

  it('follows a run until it ends, then counts the libraries again', async () => {
    vi.useFakeTimers()
    vi.mocked(getMeasureStatus).mockResolvedValue(RUNNING)
    const { wrapper } = mountIt()
    await flushPromises()
    expect(wrapper.text()).toContain('Album 3 of 10')
    expect(listMeasureLibraries).toHaveBeenCalledTimes(1)

    vi.mocked(getMeasureStatus).mockResolvedValue({ ...IDLE, albums: 10, albumsDone: 10 })
    await vi.advanceTimersByTimeAsync(2000)
    expect(listMeasureLibraries).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('Start measuring')

    // Nothing more is asked once it has ended.
    await vi.advanceTimersByTimeAsync(10000)
    expect(getMeasureStatus).toHaveBeenCalledTimes(2)
  })

  it('pauses and stops the run', async () => {
    vi.mocked(getMeasureStatus).mockResolvedValue(RUNNING)
    vi.mocked(controlMeasuring).mockResolvedValue({ ...RUNNING, paused: true })
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Pause').trigger('click')
    await flushPromises()
    expect(controlMeasuring).toHaveBeenCalledWith('pause')
    expect(wrapper.text()).toContain('Paused')

    await button(wrapper, 'Stop').trigger('click')
    expect(controlMeasuring).toHaveBeenLastCalledWith('stop')
    wrapper.unmount()
  })

  it("shows someone else's run when one is going already", async () => {
    vi.mocked(startMeasuring).mockRejectedValue(
      new ConnectApiError('running', { detail: 'running' }),
    )
    const { wrapper, emit } = mountIt()
    await flushPromises()
    vi.mocked(getMeasureStatus).mockResolvedValue(RUNNING)
    await button(wrapper, 'Start measuring').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Album 3 of 10')
    expect(emit).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('says when the library does not answer', async () => {
    vi.mocked(getMeasureStatus).mockRejectedValue(new Error('down'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const { emit } = mountIt()
    await flushPromises()
    expect(emit).toHaveBeenCalledWith('toast', expect.objectContaining({ level: 'error' }))
  })

  it('says what each library still lacks', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    // Loudness: 25 open, 5 too short, 10 in a format not written.
    expect(wrapper.text()).toContain(
      '25 to measure · 5 too short · 10 in formats Beacon does not write',
    )
    // Tempo: everything that is written has one; the rest is not written.
    expect(wrapper.text()).toContain('10 in formats Beacon does not write')
  })

  it('lists what a run left alone, and how many more the log has', async () => {
    vi.mocked(getMeasureStatus).mockResolvedValue({
      ...IDLE,
      finished: '2026-12-13T10:00:00Z',
      albums: 4,
      problemCount: 3,
      problems: [
        { library: 'Music', path: 'A/1.flac', kind: 'hardlinked' },
        { library: 'Music', path: 'A/2.flac', kind: 'failed', detail: 'disk full' },
      ],
    })
    const { wrapper } = mountIt()
    await flushPromises()
    expect(wrapper.text()).toContain('Has several names (hardlink)')
    expect(wrapper.text()).toContain('Failed: disk full')
    expect(wrapper.text()).toContain('And 1 more, listed in the log.')
  })
})
