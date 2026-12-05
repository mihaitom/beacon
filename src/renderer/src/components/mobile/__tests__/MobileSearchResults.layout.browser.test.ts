// Real-browser test for the search results' shelves - run via `pnpm test:layout`.
// Whether a row of covers runs off the edge and scrolls, or wraps down the
// page, is flex layout that jsdom does not compute.
import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
// Same order as main.ts - see MobileTabBar.layout.browser.test.ts.
import '@/assets/main.css'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import MobileSearchResults from './../MobileSearchResults.vue'
import type { Artist } from '@/types/library'

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []

function mountAtPhoneWidth(sections: unknown[]) {
  const host = document.createElement('div')
  host.style.width = '360px'
  document.body.appendChild(host)
  const wrapper = mount(MobileSearchResults, {
    attachTo: host,
    props: { sections: sections as never },
    global: {
      plugins: [vuetify, i18n],
      stubs: { CoverArt: true, RouterLink: { template: '<a><slot /></a>' } },
    },
  })
  wrappers.push(wrapper)
  return { wrapper, host }
}

describe('mobile search results shelves', () => {
  afterEach(() => {
    while (wrappers.length) wrappers.pop()?.unmount()
    document.body.innerHTML = ''
  })

  it('lays bands out on one row that runs past the phone edge', async () => {
    const artists = Array.from(
      { length: 12 },
      (_, i) => ({ id: `ar${i}`, name: `Band ${i}`, coverArtId: null, imageUrl: null }) as Artist,
    )
    const { wrapper, host } = mountAtPhoneWidth([
      { kind: 'artists', items: artists, total: artists.length },
    ])

    const items = wrapper.findAll('.mobile-search-results__shelf-item').map((i) => i.element)
    expect(items).toHaveLength(12)
    const first = items[0]!.getBoundingClientRect()
    const last = items[items.length - 1]!.getBoundingClientRect()
    expect(last.top).toBeCloseTo(first.top, 0)
    expect(last.left).toBeGreaterThan(host.getBoundingClientRect().right)
  })
})
