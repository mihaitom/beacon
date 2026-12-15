// The library a download goes into, asked for only when there are several:
// the one picked is downloaded into, cancelling downloads nothing.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import TakeInDialog from '../TakeInDialog.vue'
import { useTakeInStore } from '@/stores/takeIn'

vi.mock('@/services/connect/takeIn', () => ({
  startTakeIn: vi.fn(),
  getTakeInSources: vi.fn().mockResolvedValue({}),
  getTakeInDownload: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const request = { server: 'friend', albums: ['srv:friend:al'], name: 'First' }
const libraries = [
  { id: 1, name: 'Music' },
  { id: 2, name: 'Vinyl' },
]

function button(text: string): HTMLButtonElement | undefined {
  return [...document.body.querySelectorAll<HTMLButtonElement>('.v-overlay button')].find(
    (b) => b.textContent?.trim() === text,
  )
}

describe('TakeInDialog', () => {
  let wrapper: ReturnType<typeof mount> | null = null

  beforeEach(async () => {
    setActivePinia(createPinia())
    wrapper = mount(TakeInDialog, { attachTo: document.body, global: { plugins: [vuetify, i18n] } })
    await flushPromises()
  })

  afterEach(() => {
    wrapper?.unmount()
    document.body.innerHTML = ''
  })

  it('downloads into the library picked', async () => {
    const store = useTakeInStore()
    const start = vi.spyOn(store, 'start').mockResolvedValue()
    store.picking = { request, libraries }
    await flushPromises()
    expect(document.body.textContent).toContain(
      i18n.global.t('library.takeIn.pickTitle', { name: 'First' }),
    )

    // The first is picked to begin with; another one chosen.
    ;(wrapper!.vm as unknown as { library: number }).library = 2
    button(i18n.global.t('library.takeIn.confirm'))?.click()
    await flushPromises()
    expect(start).toHaveBeenCalledWith(request, 2)
    expect(store.picking).toBeNull()
  })

  it('downloads nothing when cancelled', async () => {
    const store = useTakeInStore()
    const start = vi.spyOn(store, 'start').mockResolvedValue()
    store.picking = { request, libraries }
    await flushPromises()
    button(i18n.global.t('common.cancel'))?.click()
    await flushPromises()
    expect(start).not.toHaveBeenCalled()
    expect(store.picking).toBeNull()
  })
})
