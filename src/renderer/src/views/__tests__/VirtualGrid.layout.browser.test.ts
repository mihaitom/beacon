// Real-browser test for the long library lists, which are laid out from
// estimated row heights - run via `pnpm test:layout`. Whether an estimate is
// the height a row really has is a question of layout, and jsdom has none.
//
// With overflow-anchor off, as in Safari before 27, where nothing else makes
// up for an estimate that is off: a row leaving at the top gives way to its
// estimate, and everything on screen moves by the difference.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { h } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
// Same order as main.ts - see MobileAppBar.layout.browser.test.ts.
import '@/assets/main.css'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { useLibraryStore } from '@/stores/library'
import { makeSong } from '@/stores/__tests__/fixtures'
import { writeBooleanPreference } from '@/services/booleanPreference'
import SongTable from '@/components/library/SongTable.vue'
import AlbumsView from '../AlbumsView.vue'
import ArtistsView from '../ArtistsView.vue'
import type { Album, Artist } from '@/types/library'

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []
const POLL = { timeout: 5000 }

const LETTERS = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ'
const names = Array.from(
  { length: LETTERS.length * 30 },
  (_, index) => `${LETTERS[Math.floor(index / 30)]} ${String(index).padStart(4, '0')}`,
)

// The cover's box without its picture, which would come from a server.
const coverStub = {
  props: { size: { type: Number, default: 0 } },
  render(this: { size: number }) {
    return h('div', { style: { width: `${this.size}px`, height: `${this.size}px` } })
  },
}

async function mountList(view: object, props: Record<string, unknown> = {}) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:all(.*)*', component: { template: '<div />' } }],
  })
  await router.push('/')
  wrappers.push(
    mount(view, {
      props,
      attachTo: document.body,
      global: {
        plugins: [vuetify, i18n, router],
        mocks: { $emitter: emitter },
        stubs: { CoverArt: coverStub, DetailHeader: true },
      },
    }),
  )
}

const LISTS = [
  { name: 'albums', index: 'album', mount: () => mountList(AlbumsView) },
  { name: 'artists', index: 'artist', mount: () => mountList(ArtistsView) },
  {
    name: 'songs',
    index: 'song',
    mount: (grid: boolean) =>
      mountList(SongTable, {
        songs: names.map((title, i) => makeSong(`s${i}`, { title })),
        sectioned: true,
        grid,
      }),
  },
] as const

/** Scrolls down to `to` in steps. An item keeps the place on the page it was
 * first seen at, whatever rows come and go above it. */
async function expectNothingMoves(index: string, grid: boolean, to: number) {
  const attribute = `data-${index}-index`
  const items = () => [...document.querySelectorAll<HTMLElement>(`[${attribute}]`)]
  const topOf = (item: HTMLElement) => item.getBoundingClientRect().top + window.scrollY
  // In its columns, rather than the single one before the width is measured.
  await vi.waitFor(() => {
    const [first, second] = items()
    if (!first || !second) throw new Error('nothing drawn yet')
    if (grid && topOf(first) !== topOf(second)) throw new Error('no columns yet')
    if (document.documentElement.scrollHeight < to + 2 * window.innerHeight) {
      throw new Error('not as long as the list yet')
    }
  }, POLL)

  const seenAt = new Map<string, number>()
  const worstJump = () => {
    let worst = 0
    for (const item of items()) {
      const key = item.getAttribute(attribute)!
      const was = seenAt.get(key)
      if (was === undefined) seenAt.set(key, topOf(item))
      else worst = Math.max(worst, Math.abs(topOf(item) - was))
    }
    return worst
  }
  const filled = () => {
    const last = items().at(-1)
    return Boolean(last && last.getBoundingClientRect().bottom >= window.innerHeight)
  }
  worstJump()
  while (window.scrollY < to) {
    const from = window.scrollY
    window.scrollBy(0, 150)
    expect(window.scrollY).toBeGreaterThan(from)
    await expect.poll(filled, POLL).toBe(true)
    await expect.poll(worstJump, { timeout: 1000 }).toBeLessThan(1)
  }
}

describe('long library lists without scroll anchoring', () => {
  let style: HTMLStyleElement

  beforeEach(async () => {
    await page.viewport(1180, 820)
    setActivePinia(createPinia())
    localStorage.clear()
    style = document.createElement('style')
    style.textContent = '* { overflow-anchor: none !important }'
    document.head.appendChild(style)

    const store = useLibraryStore()
    store.fetchAlbums = vi.fn().mockResolvedValue(undefined)
    store.fetchArtists = vi.fn().mockResolvedValue(undefined)
    store.albums = names.map(
      (name, i) =>
        ({
          id: `al${i}`,
          name,
          artist: 'Someone',
          artistId: 'x',
          songCount: 1,
          duration: 60,
        }) as Album,
    )
    store.artists = names.map(
      (name, i) => ({ id: `ar${i}`, name, sortName: name, albumCount: 1 }) as Artist,
    )
  })

  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
    document.body.innerHTML = ''
    style.remove()
    window.scrollTo(0, 0)
  })

  for (const list of LISTS) {
    for (const grid of [true, false]) {
      it(`keeps the ${list.name} in place while scrolling the ${grid ? 'grid' : 'list'}`, async () => {
        writeBooleanPreference('beacon.albumsListView', !grid)
        writeBooleanPreference('beacon.artistsListView', !grid)
        await list.mount(grid)
        await expectNothingMoves(list.index, grid, 3000)
      })
    }

    // A larger text size, say: nothing that can be known beforehand.
    it(`measures the ${list.name}' rows where they are taller than expected`, async () => {
      style.textContent += `.${list.index}-card { padding-bottom: 24px }`
      await list.mount(true)
      await expectNothingMoves(list.index, true, 3000)
    })
  }
})
