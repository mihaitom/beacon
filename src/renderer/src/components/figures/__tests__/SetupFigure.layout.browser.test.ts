// Real-browser test for the setup figure's layout - run via `pnpm
// test:layout`. Container queries and the grid's own placement are what
// decide it, and jsdom computes neither.
import { afterEach, describe, expect, it } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import SetupFigure from '../SetupFigure.vue'
import type { FigureNode } from '../figure'

const vuetify = createVuetify({ components, directives })
const wrappers: VueWrapper[] = []

const node = (id: string, kind: FigureNode['kind'] = 'app'): FigureNode => ({
  id,
  icon: 'mdi-cellphone',
  name: id,
  kind,
})

function mountAt(width: number) {
  const host = document.createElement('div')
  host.style.width = `${width}px`
  document.body.append(host)
  const wrapper = mount(SetupFigure, {
    attachTo: host,
    props: {
      leftHead: 'Reaches it',
      rightHead: 'Music from',
      left: [node('a'), node('b'), node('c'), node('d', 'sync')],
      right: [node('x', 'server')],
      center: { name: 'This Beacon', facts: ['one', 'two'] },
    },
    global: { plugins: [vuetify] },
  })
  wrappers.push(wrapper)
  return wrapper
}

const box = (wrapper: VueWrapper, selector: string) =>
  (wrapper.find(selector).element as HTMLElement).getBoundingClientRect()

const rowOf = (wrapper: VueWrapper, name: string) =>
  wrapper
    .findAll('.setup-figure__row')
    .find((row) => row.find('.setup-figure__name').text() === name)!.element

afterEach(() => {
  for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  document.body.innerHTML = ''
})

describe('SetupFigure layout', () => {
  it('puts the sides beside the box where there is room, the rail meeting its middle', () => {
    const wrapper = mountAt(740)
    const center = box(wrapper, '.setup-figure__group')
    const left = box(wrapper, '.setup-figure__side--left')
    const right = box(wrapper, '.setup-figure__side--right')

    expect(left.right).toBeLessThanOrEqual(center.left + 1)
    expect(right.left).toBeGreaterThanOrEqual(center.right - 1)
    // The rail runs from the first row's line to the last one's: its middle
    // is the stack's.
    const first = rowOf(wrapper, 'a').getBoundingClientRect()
    const last = rowOf(wrapper, 'd').getBoundingClientRect()
    const rail = (first.top + first.height / 2 + last.top + last.height / 2) / 2
    expect(Math.abs(rail - (center.top + center.height / 2))).toBeLessThan(2)
    // A gap between each rail and the box, bridged by a line at its middle.
    const leftRail = rowOf(wrapper, 'a').querySelector('.setup-figure__link')!
    expect(center.left - leftRail.getBoundingClientRect().right).toBeGreaterThanOrEqual(16)
  })

  it('turns into one column on a phone, the box first, without the chips on the lines', () => {
    const wrapper = mountAt(360)
    const center = box(wrapper, '.setup-figure__group')
    const a = rowOf(wrapper, 'a').getBoundingClientRect()
    const x = rowOf(wrapper, 'x').getBoundingClientRect()

    expect(center.bottom).toBeLessThanOrEqual(a.top)
    expect(a.bottom).toBeLessThanOrEqual(x.top)
    expect(Math.abs(a.left - x.left)).toBeLessThan(1)
    const chip = wrapper.find('.setup-figure__chip').element
    expect(getComputedStyle(chip).display).toBe('none')
  })
})
