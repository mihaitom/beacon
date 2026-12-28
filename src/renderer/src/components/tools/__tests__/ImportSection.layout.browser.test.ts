// Real-browser test: two libraries being joined are thousands of albums, and
// only those on screen may exist. jsdom has no heights to tell.
import { afterEach, expect, it } from 'vitest'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import type { ImportAlbum } from '@/services/connect/importing'
import { useImportingStore } from '@/stores/importing'
import ImportSection from '../ImportSection.vue'

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

it('keeps only the albums on screen, wherever the page is scrolled to', async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  const albums = Array.from({ length: 1500 }, (_, i) => ({
    id: `a${i}`,
    name: `Album ${i}`,
    artist: '',
    folder: '',
    songs: 10,
    size: 1000,
    formats: ['FLAC'],
    state: 'ready',
    there: {},
    better: {},
    unreadable: 0,
    untagged: 0,
    matching: 'none',
    match: null,
  })) as unknown as ImportAlbum[]
  const store = useImportingStore()
  store.loadLibraries = async () => {}
  store.folder = { state: 'ok', removes: true, kept: 0, albums, taken: [] }
  const page = document.createElement('div')
  page.style.cssText = 'height: 800px; overflow-y: auto'
  document.body.append(page)
  wrapper = mount(ImportSection, {
    attachTo: page,
    global: {
      plugins: [pinia, i18n, createVuetify({ components, directives })],
      stubs: { RouterLink: RouterLinkStub },
    },
  })
  await flushPromises()
  const names = () =>
    wrapper.findAll('.list-detail__list .name-and-artist__name').map((name) => name.text())
  await expect.poll(() => names()[0]).toBe('Album 0')
  expect(names().length).toBeLessThan(60)
  // Until the rows are measured the page ends after the first few.
  await expect.poll(() => page.scrollHeight).toBeGreaterThan(50_000)
  page.scrollTop = page.scrollHeight
  await expect.poll(() => names().at(-1)).toBe('Album 1499')
  expect(names().length).toBeLessThan(60)
})
