// The tools page's take-in queue: followed while songs are coming, stopped
// and cleared on request, and why a song failed in words.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import TakeInSection from '../TakeInSection.vue'
import {
  clearTakeIn,
  getTakeInStatus,
  stopTakeIn,
  type TakeInItem,
  type TakeInStatus,
} from '@/services/connect/takeIn'

vi.mock('@/services/connect/takeIn', async (importActual) => ({
  takeInRunning: (await importActual<typeof import('@/services/connect/takeIn')>()).takeInRunning,
  getTakeInStatus: vi.fn(),
  stopTakeIn: vi.fn(),
  clearTakeIn: vi.fn(),
}))

const library = {
  scanning: false,
  reloadAfterScan: vi.fn(),
  resumeScanIfRunning: vi.fn(),
}
vi.mock('@/stores/library', () => ({ useLibraryStore: () => library }))

const vuetify = createVuetify({ components, directives })

function item(id: string, change: Partial<TakeInItem> = {}): TakeInItem {
  return {
    id,
    server: 'friend',
    serverName: "Ann's server",
    library: 'Music',
    song: { ref: id, title: `Song ${id}`, artist: 'Band', album: 'Album' },
    state: 'done',
    path: `Band/Album/${id}.flac`,
    ...change,
  }
}

function status(change: Partial<TakeInStatus> = {}): TakeInStatus {
  return { available: true, counts: {}, current: null, failed: [], recent: [], ...change }
}

const mounted: { unmount(): void }[] = []

async function mountSection() {
  const wrapper = mount(TakeInSection, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  mounted.push(wrapper)
  await flushPromises()
  return wrapper
}

function button(text: string): HTMLButtonElement | undefined {
  return [...document.body.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.textContent?.trim() === text,
  )
}

describe('TakeInSection', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(getTakeInStatus).mockReset().mockResolvedValue(status())
    vi.mocked(stopTakeIn)
      .mockReset()
      .mockResolvedValue(status({ counts: { stopped: 3 } }))
    vi.mocked(clearTakeIn).mockReset().mockResolvedValue(status())
    library.scanning = false
    library.reloadAfterScan.mockReset()
    library.resumeScanIfRunning.mockReset().mockImplementation(async () => {})
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
    vi.useRealTimers()
    document.body.innerHTML = ''
  })

  it('follows the queue and its scan, then lets the library catch up', async () => {
    vi.mocked(getTakeInStatus)
      .mockResolvedValueOnce(
        status({
          counts: { waiting: 2, writing: 1, done: 4 },
          current: item('now', { state: 'writing' }),
        }),
      )
      // Through, the scan still to come.
      .mockResolvedValueOnce(status({ counts: { done: 7 }, unscanned: true }))
      .mockResolvedValueOnce(status({ counts: { done: 7 } }))
    const wrapper = await mountSection()

    expect(document.body.textContent).toContain('3 songs to come')
    expect(document.body.textContent).toContain("Now: Song now - Band, from Ann's server")
    expect(wrapper.emitted('count')?.at(-1)).toEqual([3])

    await vi.advanceTimersByTimeAsync(2000)
    expect(wrapper.emitted('count')?.at(-1)).toEqual([0])
    expect(library.resumeScanIfRunning).not.toHaveBeenCalled()
    expect(button(i18n.global.t('tools.takeIn.stop'))).toBeUndefined()

    await vi.advanceTimersByTimeAsync(2000)
    expect(getTakeInStatus).toHaveBeenCalledTimes(3)
    expect(library.resumeScanIfRunning).toHaveBeenCalled()
    // The scan was through already: the lists are read now.
    expect(library.reloadAfterScan).toHaveBeenCalled()

    // Through: no more asking.
    await vi.advanceTimersByTimeAsync(10_000)
    expect(getTakeInStatus).toHaveBeenCalledTimes(3)
  })

  it('leaves a scan still running to the library store, which reloads after it', async () => {
    vi.mocked(getTakeInStatus)
      .mockResolvedValueOnce(status({ counts: { waiting: 1 } }))
      .mockResolvedValueOnce(status({ counts: { done: 1 } }))
    library.resumeScanIfRunning.mockImplementation(async () => {
      library.scanning = true
    })
    await mountSection()
    await vi.advanceTimersByTimeAsync(2000)
    expect(library.resumeScanIfRunning).toHaveBeenCalled()
    expect(library.reloadAfterScan).not.toHaveBeenCalled()
  })

  it('reloads when songs were queued elsewhere', async () => {
    await mountSection()
    emitter.emit('takeInStarted')
    await flushPromises()
    expect(getTakeInStatus).toHaveBeenCalledTimes(2)
  })

  it('stops what is waiting and clears what is through', async () => {
    vi.mocked(getTakeInStatus).mockResolvedValue(status({ counts: { waiting: 3, done: 1 } }))
    await mountSection()

    button(i18n.global.t('tools.takeIn.stop'))?.click()
    await flushPromises()
    expect(stopTakeIn).toHaveBeenCalled()
    expect(document.body.textContent).toContain('3 stopped')

    button(i18n.global.t('tools.takeIn.clear'))?.click()
    await flushPromises()
    expect(clearTakeIn).toHaveBeenCalled()
    expect(document.body.textContent).toContain('Nothing taken in yet')
  })

  it('says why a song failed and where the others went', async () => {
    vi.mocked(getTakeInStatus).mockResolvedValue(
      status({
        counts: { failed: 1, there: 1, done: 1 },
        failed: [item('f', { state: 'failed', detail: 'length', path: '' })],
        recent: [item('d'), item('t', { state: 'there', path: 'Mine/t.flac' })],
      }),
    )
    await mountSection()
    const text = document.body.textContent ?? ''
    expect(text).toContain('not the length announced')
    expect(text).toContain('Music: Band/Album/d.flac')
    expect(text).toContain('Already there: Mine/t.flac')
  })
})
