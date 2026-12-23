// Real-browser test: a whole library can be thousands of albums, and only
// those on screen may exist. jsdom has no heights to tell.
import { afterEach, expect, it } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import { bulkAlbum, bulkRun } from '@/services/connect/__tests__/bulkFixtures'
import { useAuthStore } from '@/stores/auth'
import { useTagBulkStore } from '@/stores/tagBulk'
import TagBulkView from '../TagBulkView.vue'

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

it('keeps only the albums on screen, wherever the page is scrolled to', async () => {
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  const store = useTagBulkStore()
  store.watch = () => {}
  store.unwatch = () => {}
  store.$patch({ loaded: true, supported: true })
  store.run = bulkRun(Array.from({ length: 1500 }, (_, i) => bulkAlbum(String(i))))
  const blank = { template: '<div />' }
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: blank },
      { path: '/tools/:tool?', name: 'tools', component: blank },
      { path: '/tools/albums/:id', name: 'tag-album', component: blank },
    ],
  })
  await router.push('/')
  wrapper = mount(TagBulkView, {
    attachTo: document.body,
    global: {
      plugins: [pinia, i18n, router, createVuetify({ components, directives })],
      stubs: { CoverArt: true },
    },
  })
  await flushPromises()
  const names = () => wrapper.findAll('.album-row__name').map((name) => name.text())
  await expect.poll(() => names()[0]).toBe('Album 0')
  expect(names().length).toBeLessThan(60)
  const page = wrapper.find('.tag-bulk').element
  page.scrollTop = page.scrollHeight
  await expect.poll(() => names().at(-1)).toBe('Album 1499')
  expect(names().length).toBeLessThan(60)
})
