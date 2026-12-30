// Real-browser test: a whole library can be thousands of albums, and only
// those on screen may exist. jsdom has no heights to tell.
import { afterEach, expect, it } from 'vitest'
import { page as browser } from 'vitest/browser'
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

async function show(width: number) {
  await browser.viewport(width, 800)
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
  await expect.poll(() => names()[0]).toBe('Album 0')
  return wrapper.find('.tag-bulk').element
}
const names = () =>
  wrapper.findAll('.list-detail__list .name-and-artist__name').map((name) => name.text())
const row = (name: string) =>
  wrapper.findAll<HTMLElement>('[data-list-row]').find((one) => one.text().startsWith(name))!
const detail = () => wrapper.find<HTMLElement>('.list-detail__detail').element

it('keeps only the albums on screen, wherever the page is scrolled to', async () => {
  const page = await show(1300)
  expect(names().length).toBeLessThan(60)
  page.scrollTop = page.scrollHeight
  await expect.poll(() => names().at(-1)).toBe('Album 1499')
  expect(names().length).toBeLessThan(60)
})

it('keeps the way back at the foot of the window, wherever the page is scrolled to', async () => {
  const page = await show(1300)
  const foot = () => wrapper.find('.page-foot').element.getBoundingClientRect()
  for (const top of [0, 60_000, page.scrollHeight]) {
    page.scrollTop = top
    await expect.poll(() => Math.round(foot().bottom)).toBe(window.innerHeight)
    // As wide as the page: a list shows through nowhere beside it.
    expect(foot().left).toBe(0)
    expect(foot().right).toBe(page.clientWidth)
  }
})

it('has the detail in sight beside the end of a long list', async () => {
  const page = await show(1300)
  page.scrollTop = page.scrollHeight
  await expect.poll(() => names().at(-1)).toBe('Album 1499')
  await row('Album 1499').trigger('click')
  await expect.poll(() => detail().textContent).toContain('Album 1499')
  const { top, bottom } = detail().getBoundingClientRect()
  expect(top).toBeGreaterThanOrEqual(0)
  expect(top).toBeLessThan(40)
  expect(bottom).toBeLessThanOrEqual(wrapper.find('.page-foot').element.getBoundingClientRect().top)
})

it('comes back to the row in the middle of a long list where only one fits', async () => {
  const page = await show(700)
  page.scrollTop = 60_000
  await expect.poll(() => row('Album 835')?.exists()).toBe(true)
  await row('Album 835').trigger('click')
  await expect.poll(() => getComputedStyle(detail()).display).not.toBe('none')
  expect(wrapper.find<HTMLElement>('.list-detail__list').element.offsetHeight).toBe(0)
  // Long enough for the list to notice that it is gone.
  await new Promise((done) => setTimeout(done, 600))
  await wrapper.find('.list-detail__back button').trigger('click')
  await expect.poll(() => row('Album 835')?.element === document.activeElement).toBe(true)
  const { top, bottom } = row('Album 835').element.getBoundingClientRect()
  expect(top).toBeGreaterThanOrEqual(0)
  expect(bottom).toBeLessThanOrEqual(window.innerHeight)
})
