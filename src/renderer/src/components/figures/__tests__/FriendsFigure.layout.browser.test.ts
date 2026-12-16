// Real-browser test for the friends picture's layout - run via `pnpm
// test:layout`. The cards share their rows through a subgrid, which jsdom
// does not lay out.
import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import FriendsFigure from '../FriendsFigure.vue'
import type { FriendCard } from '../figure'

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []

const friend = (id: string, sub: string): FriendCard => ({
  id,
  name: `Friend ${id}`,
  sub,
  shares: { icon: 'mdi-server', name: 'Navidrome' },
  listensWith: { icon: 'mdi-laptop', name: 'Beacon', sub: 'Signed in' },
  reachesHead: 'Added servers',
  reaches: [{ icon: 'mdi-server', name: 'Jellyfin' }],
})

function mountAt(width: number) {
  const host = document.createElement('div')
  host.style.width = `${width}px`
  document.body.append(host)
  const wrapper = mount(FriendsFigure, {
    attachTo: host,
    props: {
      friends: [
        friend('A', 'A line long enough to wrap onto a second and a third line here'),
        friend('B', 'Short'),
        friend('C', 'Short'),
      ],
    },
    global: { plugins: [vuetify] },
  })
  wrappers.push(wrapper)
  return wrapper
}

afterEach(() => {
  for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  document.body.innerHTML = ''
})

const labelTops = (wrapper: VueWrapper, index: number) =>
  wrapper
    .findAll('.friends-figure__card')
    .map(
      (card) => card.findAll('.friends-figure__label')[index]!.element.getBoundingClientRect().top,
    )

describe('FriendsFigure layout', () => {
  it('starts each section at the same height on every card, whatever wraps', () => {
    const wrapper = mountAt(720)
    for (const index of [0, 1, 2]) {
      const [a, b, c] = labelTops(wrapper, index)
      expect(Math.abs(a! - b!)).toBeLessThan(1)
      expect(Math.abs(b! - c!)).toBeLessThan(1)
    }
  })

  it('stacks the cards on a phone', () => {
    const wrapper = mountAt(360)
    const [a, b] = wrapper
      .findAll('.friends-figure__card')
      .map((card) => card.element.getBoundingClientRect())
    expect(b!.top).toBeGreaterThanOrEqual(a!.bottom)
  })
})
