// Real-browser test: whether the list and its detail are beside each other or
// one at a time is decided by the width of the page, which jsdom has not.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { page as browser, userEvent } from 'vitest/browser'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import '@/assets/base.css'
import { i18n } from '@/i18n'
import type { SortRun, SortSong, SortTarget } from '@/services/connect/artistSort'
import { useArtistSortStore } from '@/stores/artistSort'
import { useAuthStore } from '@/stores/auth'
import SortArtistView from '../SortArtistView.vue'

vi.mock('@/services/library/editionCovers', () => ({ editionCover: vi.fn(async () => '') }))

let wrapper: VueWrapper

const target: SortTarget = {
  release: 'r',
  track: 't',
  title: 'x',
  length: 300,
  album: 'Showcase',
  albumArtist: 'Patsy',
  date: '1961',
  types: ['Album'],
  of: 12,
  have: 5,
}
const songs = Array.from({ length: 40 }, (_, i) => ({
  id: `s${i}`,
  title: `Song ${i}`,
  artist: 'Patsy',
  albumId: 'h',
  album: 'Hits',
  coverArt: '',
  duration: 200,
  why: 'best',
  maybe: { ...target, track: `t${i}` },
  choice: '',
  state: '',
  error: '',
  detail: '',
})) as SortSong[]

beforeEach(async () => {
  // The page is not for phones; it is narrow beside the queue.
  await browser.viewport(1300, 800)
  setActivePinia(createPinia())
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  const store = useArtistSortStore()
  store.watch = vi.fn()
  store.unwatch = vi.fn()
  store.choose = vi.fn(async () => {})
  store.$patch({ loaded: true, supported: true })
  store.run = {
    id: 'r',
    artists: [{ id: 'a', name: 'Patsy' }],
    artistId: 'a',
    artist: 'Patsy',
    options: { compilations: '', whole: false, alone: '' },
    compilations: 'dissolve',
    state: 'ready',
    looked: 40,
    total: 40,
    done: 0,
    doing: 0,
    waiting: false,
    rev: 'x',
    full: true,
    songs,
  } as SortRun
})
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

async function show(width: number) {
  const page = document.createElement('div')
  page.style.width = `${width}px`
  document.body.append(page)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'home', component: { template: '<i />' } },
      { path: '/a/:id', name: 'album-detail', component: { template: '<i />' } },
      { path: '/settings/:tab?', name: 'settings', component: { template: '<i />' } },
    ],
  })
  await router.push('/')
  wrapper = mount(SortArtistView, {
    attachTo: page,
    global: { plugins: [createVuetify({ components, directives }), i18n, router] },
  })
  await flushPromises()
}
const list = () => wrapper.find<HTMLElement>('.list-detail__list').element
const detail = () => wrapper.find<HTMLElement>('.list-detail__detail').element
const row = (n: number) => wrapper.findAll<HTMLElement>('[data-list-row]')[n]!
const seen = (element: Element): boolean => {
  const { top, bottom } = element.getBoundingClientRect()
  return bottom > 0 && top < window.innerHeight
}

it('has the detail beside the list where there is room', async () => {
  await show(1200)
  await row(3).trigger('click')
  expect(list().offsetHeight).toBeGreaterThan(0)
  expect(detail().getBoundingClientRect().left).toBeGreaterThan(
    list().getBoundingClientRect().right,
  )
  expect(detail().textContent).toContain('Song 3')
})

it('shows one of them at a time where there is not, and comes back to the row', async () => {
  await show(520)
  expect(detail().offsetHeight).toBe(0)
  row(30).element.scrollIntoView()
  await row(30).trigger('click')
  await flushPromises()
  expect(list().offsetHeight).toBe(0)
  expect(detail().textContent).toContain('Song 30')
  await expect.poll(() => seen(detail())).toBe(true)
  await wrapper.find('.list-detail__back button').trigger('click')
  await flushPromises()
  expect(detail().offsetHeight).toBe(0)
  await expect.poll(() => seen(row(30).element)).toBe(true)
  const page = wrapper.find('.sort-artist').element
  expect(page.scrollWidth).toBeLessThanOrEqual(page.clientWidth)
})

it('shows the headphones only on the row pointed at', async () => {
  await show(1200)
  const shown = (n: number) =>
    getComputedStyle(
      row(n).element.closest('.list-row')!.querySelector('.listen-button--on-cover')!,
    ).opacity
  row(1).element.scrollIntoView({ block: 'center' })
  await userEvent.hover(row(1).element)
  await expect.poll(() => [shown(0), shown(1)]).toEqual(['0', '1'])
})

it('plays from anywhere on the cover', async () => {
  await show(1200)
  const cover = wrapper.find<HTMLElement>('.list-row__cover').element
  cover.scrollIntoView({ block: 'center' })
  const { left, top, width, height } = cover.getBoundingClientRect()
  for (const [x, y] of [
    [3, 3],
    [width / 2, height / 2],
    [width - 3, height - 3],
  ] as const)
    expect(document.elementFromPoint(left + x, top + y)?.closest('button')?.ariaLabel).toContain(
      'Song 0',
    )
})
