// Real-browser test for a menu that is only mounted by the click that opens
// it. jsdom has no layout, so it cannot say where the menu ends up, and sends
// no real clicks: whether the very click that mounts the menu also counts as
// one outside of it, and closes it again, only shows here.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { defineComponent, h } from 'vue'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import AlbumCard from '../AlbumCard.vue'

const vuetify = createVuetify({ components, directives })
let wrapper: VueWrapper

const album = (id: string) => ({
  id,
  name: `Album ${id}`,
  artist: 'The Tide',
  artistId: 'ar',
  coverArtId: null,
  year: 2024,
  songCount: 1,
  duration: 60,
  genre: null,
  starred: false,
  rating: 0,
  songs: [],
})

const menus = () => [...document.querySelectorAll<HTMLElement>('.v-menu.v-overlay--active .v-list')]
const rows = () => [...document.querySelectorAll<HTMLElement>('.album-card')]
const dots = (row: number) =>
  rows()[row]!.querySelector<HTMLElement>('.album-row__actions .v-btn:last-child')!
/** The menu grows into place; its corner is where it stays. */
const settledMenu = async () => {
  await expect.poll(() => menus().length).toBe(1)
  await Promise.all(document.getAnimations().map((animation) => animation.finished.catch(() => {})))
  return menus()[0]!.getBoundingClientRect()
}

describe('the first opening of a row menu', () => {
  beforeEach(async () => {
    await page.viewport(1000, 900)
    setActivePinia(createPinia())
    vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue()
    vi.spyOn(useLibraryStore(), 'fetchAlbum').mockImplementation(async (id) => album(id) as never)
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/:all(.*)*', component: { template: '<i />' } }],
    })
    wrapper = mount(
      defineComponent({
        setup: () => () =>
          h(components.VApp, null, {
            default: () =>
              ['a', 'b'].map((id) => h(AlbumCard, { key: id, album: album(id), row: true })),
          }),
      }),
      {
        attachTo: document.body,
        global: {
          plugins: [vuetify, i18n, router],
          stubs: { CoverArt: true, transition: false },
        },
      },
    )
  })

  afterEach(() => {
    wrapper.unmount()
    document.body.innerHTML = ''
    vi.restoreAllMocks()
  })

  it('is at the pointer for a right-click', async () => {
    const box = rows()[0]!.getBoundingClientRect()

    await userEvent.click(rows()[0]!, { button: 'right', position: { x: 200, y: 20 } })

    const menu = await settledMenu()
    expect(Math.abs(menu.left - (box.left + 200))).toBeLessThan(20)
    expect(Math.abs(menu.top - (box.top + 20))).toBeLessThan(20)
  })

  it('stays open after the click on the three dots that mounted it', async () => {
    await userEvent.click(dots(0))

    const menu = await settledMenu()
    expect(menu.height).toBeGreaterThan(100)
  })

  it('closes the one that was open', async () => {
    await userEvent.click(rows()[0]!, { button: 'right', position: { x: 200, y: 20 } })
    const first = (await settledMenu(), menus()[0])

    rows()[1]!.dispatchEvent(
      new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 50, clientY: 90 }),
    )

    await expect.poll(() => menus().length === 1 && menus()[0] !== first).toBe(true)
  })

  it('opens from the keyboard, and Escape closes it', async () => {
    dots(0).focus()
    await userEvent.keyboard('{Enter}')
    await settledMenu()

    await userEvent.keyboard('{Escape}')

    await expect.poll(() => menus().length).toBe(0)
  })

  it('leaves the new-playlist dialog open when it closes', async () => {
    await userEvent.click(dots(0))
    await settledMenu()
    const entry = menus()[0]!.querySelector<HTMLElement>('.v-list-item[aria-haspopup="menu"]')!
    await userEvent.click(entry)
    await expect.poll(() => document.querySelector('.playlist-submenu .v-list-item')).toBeTruthy()

    await userEvent.click(document.querySelector<HTMLElement>('.playlist-submenu .v-list-item')!)

    await expect.poll(() => menus().length).toBe(0)
    await expect
      .poll(() => document.querySelector('.v-dialog.v-overlay--active input'))
      .toBeTruthy()
  })
})
