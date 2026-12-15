// Taking music in from a linked server: what it would bring is said before
// anything is queued, it is queued only where it can work, and a refusal is
// said in words.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import TakeInDialog from '../TakeInDialog.vue'
import type { AppEvents } from '@/types/events'
import { ConnectApiError } from '@/services/connect/http'
import { listMeasureLibraries, type MeasureLibrary } from '@/services/connect/ownLibrary'
import {
  checkTakeIn,
  getTakeInStatus,
  startTakeIn,
  type TakeInCheck,
} from '@/services/connect/takeIn'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { LinkedServer } from '@/services/connect/linkedServers'

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  listMeasureLibraries: vi.fn(),
}))
vi.mock('@/services/connect/takeIn', () => ({
  checkTakeIn: vi.fn(),
  startTakeIn: vi.fn(),
  getTakeInSources: vi.fn().mockResolvedValue({}),
  getTakeInStatus: vi.fn().mockResolvedValue({ counts: {} }),
  takeInRunning: () => false,
}))

const vuetify = createVuetify({ components, directives })

function library(id: number, writable = true): MeasureLibrary {
  const none = { done: 0, open: 0, partial: 0, unsure: 0 }
  return {
    id,
    name: `Lib ${id}`,
    writable,
    songs: 0,
    writableSongs: 0,
    loudness: none,
    tempo: none,
  }
}

function check(change: Partial<TakeInCheck> = {}): TakeInCheck {
  return {
    songs: 12,
    there: 2,
    queued: 0,
    bytes: 300_000_000,
    free: 2e12,
    fits: true,
    writable: true,
    ...change,
  }
}

function button(text: string): HTMLButtonElement | undefined {
  return [...document.body.querySelectorAll<HTMLButtonElement>('.v-overlay button')].find(
    (b) => b.textContent?.trim() === text,
  )
}

const confirmLabel = () => i18n.global.t('library.takeIn.confirm')
const mounted: { unmount(): void }[] = []

async function ask(request: AppEvents['takeIn']) {
  const wrapper = mount(TakeInDialog, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
  mounted.push(wrapper)
  emitter.emit('takeIn', request)
  await flushPromises()
  return wrapper
}

const album = { server: 'friend', albums: ['srv:friend:al'], name: 'Slow Return' }

describe('TakeInDialog', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    useLinkedServersStore().servers = [{ key: 'friend', name: "Ann's server" } as LinkedServer]
    vi.mocked(listMeasureLibraries)
      .mockReset()
      .mockResolvedValue([library(1, false), library(2), library(3)])
    vi.mocked(checkTakeIn).mockReset().mockResolvedValue(check())
    vi.mocked(startTakeIn).mockReset().mockResolvedValue(check())
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
    emitter.all.clear()
  })

  it('says what it would bring into the first writable library before queuing', async () => {
    await ask(album)
    const target = {
      server: 'friend',
      albums: ['srv:friend:al'],
      artists: undefined,
      songs: undefined,
    }
    expect(checkTakeIn).toHaveBeenCalledWith(target, 2)
    const text = document.body.textContent ?? ''
    expect(text).toContain('Take Slow Return into the library?')
    expect(text).toContain("Ann's server")
    expect(text).toContain('12 songs')
    expect(text).toContain('2 of them are in the library already')
    expect(startTakeIn).not.toHaveBeenCalled()
  })

  it('queues once confirmed and points to the tools page', async () => {
    const toasts = vi.fn()
    emitter.on('toast', toasts)
    const wrapper = await ask(album)

    button(confirmLabel())?.click()
    await flushPromises()

    expect(startTakeIn).toHaveBeenCalledWith(
      expect.objectContaining({ albums: ['srv:friend:al'] }),
      2,
    )
    // Followed from here on, to the scan after.
    expect(getTakeInStatus).toHaveBeenCalled()
    expect(toasts.mock.calls[0]?.[0].title).toBe('Taking in 10 songs')
    expect((wrapper.vm as unknown as { open: boolean }).open).toBe(false)
  })

  it('leaves out what is waiting already', async () => {
    const toasts = vi.fn()
    emitter.on('toast', toasts)
    vi.mocked(checkTakeIn).mockResolvedValue(check({ queued: 3 }))
    vi.mocked(startTakeIn).mockResolvedValue(check({ queued: 3 }))
    await ask(album)
    expect(document.body.textContent).toContain('3 of them are waiting to be taken in already')
    button(confirmLabel())?.click()
    await flushPromises()
    expect(toasts.mock.calls[0]?.[0].title).toBe('Taking in 7 songs')

    // Everything waiting or there: nothing to queue.
    vi.mocked(checkTakeIn).mockResolvedValue(check({ there: 2, queued: 10 }))
    await ask(album)
    expect(button(confirmLabel())?.disabled).toBe(true)
  })

  it('checks again for another library', async () => {
    const wrapper = await ask(album)
    ;(wrapper.vm as unknown as { library: number }).library = 3
    await flushPromises()
    expect(checkTakeIn).toHaveBeenLastCalledWith(expect.anything(), 3)
  })

  it.each([
    ['a disk too full', check({ fits: false }), 'not enough space'],
    ['a library mounted read-only', check({ writable: false }), 'read-only'],
    ['nothing new', check({ there: 12 }), 'has them all already'],
  ])('does not queue with %s', async (_, answer, said) => {
    vi.mocked(checkTakeIn).mockResolvedValue(answer)
    await ask(album)
    expect(document.body.textContent).toContain(said)
    expect(button(confirmLabel())?.disabled).toBe(true)
  })

  it('says so when no library can be written to', async () => {
    vi.mocked(listMeasureLibraries).mockResolvedValue([library(1, false)])
    await ask(album)
    expect(document.body.textContent).toContain('No library is mounted writable')
    expect(checkTakeIn).not.toHaveBeenCalled()
  })

  it('words a refusal of the server', async () => {
    vi.mocked(checkTakeIn).mockRejectedValue(
      new ConnectApiError('forbidden', { detail: 'downloads_not_allowed' }),
    )
    await ask(album)
    expect(document.body.textContent).toContain('does not let this account download')
    expect(button(confirmLabel())?.disabled).toBe(true)
  })
})
