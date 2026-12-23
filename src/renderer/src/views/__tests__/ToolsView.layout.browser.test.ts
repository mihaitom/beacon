// Real-browser test: the list of albums has to reach down to the end of the
// page, whatever stands above it. jsdom has no heights to tell.
import { afterEach, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import '@/assets/base.css'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import type { ImportAlbum } from '@/services/connect/importing'
import { useImportingStore } from '@/stores/importing'
import ToolsView from '../ToolsView.vue'

const ABOVE = 260

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

const album = (i: number) =>
  ({
    id: `a${i}`,
    name: `Album ${i}`,
    artist: '',
    folder: `Band ${i % 9}/Album ${i}`,
    songs: 1 + (i % 12),
    size: 31_000_000,
    formats: ['FLAC'],
    state: 'reading',
    there: {},
    better: {},
    unreadable: 0,
    untagged: 0,
    matching: 'waiting',
    match: null,
  }) as unknown as ImportAlbum

/** Whether rows cover the list, from its top on screen to the end of the page. */
function covered(): boolean {
  const rows = wrapper.findAll('.album-row').map(({ element }) => element.getBoundingClientRect())
  if (!rows.length) return false
  const list = wrapper.find('.beacon-panel--flush').element.getBoundingClientRect()
  const border = 2
  return (
    rows[0]!.top <= Math.max(list.top, 0) + border && rows.at(-1)!.bottom >= innerHeight - border
  )
}

it.each([
  ['beside the sidebar', 1300],
  ['in a narrow window', 700],
])('fills the page with albums %s', async (_, width) => {
  await page.viewport(width, 1300)
  const pinia = createPinia()
  setActivePinia(pinia)
  const auth = useAuthStore()
  auth.isAdmin = true
  auth.health = {
    session_server_software: 'beacon',
    session_library_beside: true,
  } as typeof auth.health
  const store = useImportingStore()
  store.watch = () => {}
  store.unwatch = vi.fn()
  store.loadLibraries = async () => {}
  const albums = Array.from({ length: 2000 }, (_, i) => album(i))
  store.folder = { state: 'ok', removes: true, kept: 0, read: 640, toRead: 9000, albums, taken: [] }
  // What the window has above the page.
  const above = document.createElement('div')
  above.style.height = `${ABOVE}px`
  const root = document.createElement('div')
  root.style.setProperty('--v-layout-top', `${ABOVE}px`)
  document.body.append(above, root)
  const stubs = [
    'MeasureSection',
    'DuplicatesSection',
    'MissingSection',
    'DeletedSection',
    'TagOverviewSection',
  ]
  wrapper = mount(ToolsView, {
    attachTo: root,
    global: {
      plugins: [pinia, i18n, createVuetify({ components, directives })],
      stubs: {
        RouterLink: RouterLinkStub,
        ...Object.fromEntries(stubs.map((name) => [name, true])),
      },
      mocks: { $route: { params: { tool: 'import' } }, $router: {}, $emitter: { emit() {} } },
    },
  })
  await flushPromises()
  await expect.poll(covered).toBe(true)
  await new Promise((done) => setTimeout(done, 400))
  expect(covered()).toBe(true)

  // The progress above it ends: the list moves up and still reaches down.
  store.folder = { ...store.folder, read: 0, toRead: 0 }
  await new Promise((done) => setTimeout(done, 400))
  expect(covered()).toBe(true)

  const pane = wrapper.find('.tools-view__pane:not([style*="none"])').element
  const scroller = pane.scrollHeight > pane.clientHeight + 5 ? pane : document.documentElement
  scroller.scrollTop = 20_000
  await new Promise((done) => setTimeout(done, 700))
  expect(covered()).toBe(true)
})
