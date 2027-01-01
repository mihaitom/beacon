// Real-browser test for a song list that draws its rows in steps - run via
// `pnpm test:layout`. Whether a scroll position can be reached before the rows
// there exist, and what scroll anchoring makes of them arriving, only a real
// layout can answer.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { page } from 'vitest/browser'
import { h, nextTick } from 'vue'
import { mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
// Same order as main.ts - see MobileAppBar.layout.browser.test.ts.
import '@/assets/main.css'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import SongTable from '../SongTable.vue'
import { makeSong } from '@/stores/__tests__/fixtures'

const vuetify = createVuetify({ components, directives })
let wrapper: VueWrapper

// Gives a row its height without asking a server for the picture.
const coverStub = { render: () => h('div', { style: 'height: 40px' }) }

const rows = () => [...document.querySelectorAll<HTMLElement>('.song-row')]
/** The index of the first row on screen, -1 while there is none. */
const rowInSight = () =>
  rows().findIndex((row) => {
    const { top, bottom } = row.getBoundingClientRect()
    return bottom > 0 && top < window.innerHeight
  })

function mountTable(count: number) {
  wrapper = mount(SongTable, {
    props: {
      songs: Array.from({ length: count }, (_, i) =>
        makeSong(`s${i}`, {
          title: `${String.fromCharCode(65 + Math.floor((i / count) * 26))} ${String(i).padStart(4, '0')}`,
        }),
      ),
      sectioned: true,
    },
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: emitter },
      stubs: { CoverArt: coverStub, RouterLink: RouterLinkStub },
    },
  })
}

describe('a song list drawn in steps', () => {
  beforeEach(async () => {
    await page.viewport(1180, 820)
    setActivePinia(createPinia())
    localStorage.clear()
  })

  afterEach(() => {
    wrapper.unmount()
    document.body.innerHTML = ''
    window.scrollTo(0, 0)
  })

  it('can be scrolled back to where it was left right after it is opened', async () => {
    mountTable(95)
    // As far as the router waits before it restores the position.
    await nextTick()
    await nextTick()
    expect(rows().length).toBeLessThan(95)
    const end = document.documentElement.scrollHeight - window.innerHeight
    window.scrollTo(0, end)

    await expect.poll(rowInSight, { timeout: 5000 }).toBeGreaterThan(60)
    expect(Math.abs(window.scrollY - end)).toBeLessThan(1)
    // All rows are there now, and the page is as long as it was without them.
    await expect.poll(() => rows().length, { timeout: 5000 }).toBe(95)
    expect(Math.abs(document.documentElement.scrollHeight - window.innerHeight - end)).toBeLessThan(
      1,
    )
  })

  it('follows the reader without scrolling along or drawing everything', async () => {
    mountTable(450)
    await nextTick()
    await nextTick()
    window.scrollTo(0, 6000)

    await expect.poll(rowInSight, { timeout: 5000 }).toBeGreaterThan(60)
    await expect
      .poll(() => rows().at(-1)?.getBoundingClientRect().bottom, { timeout: 5000 })
      .toBeGreaterThan(window.innerHeight)
    expect(window.scrollY).toBe(6000)
    expect(rows().length).toBeLessThan(300)
  })
})
