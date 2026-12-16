// The setup figure's behaviour: what a box says about its line, and the
// legend of what the figure uses.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import SetupFigure from '../SetupFigure.vue'
import { ACCESS_KINDS, type FigureNode } from '../figure'

const vuetify = createVuetify({ components, directives })

const PHONE: FigureNode = { id: 'phone', icon: 'mdi-cellphone', name: 'Amperfy', kind: 'app' }
const LAPTOP: FigureNode = { id: 'laptop', icon: 'mdi-laptop', name: 'Laptop', kind: 'sync' }

function mountFigure(props: Record<string, unknown>) {
  return mount(SetupFigure, {
    props: { leftHead: 'Left', center: { name: 'Beacon' }, left: [PHONE], ...props },
    global: { plugins: [vuetify] },
  })
}

const row = (wrapper: ReturnType<typeof mountFigure>, name: string) =>
  wrapper.findAll('.setup-figure__row').find((r) => r.text().includes(name))!

describe('SetupFigure', () => {
  it('says the kind of access in the box, or what the line carries instead', () => {
    const wrapper = mountFigure({
      left: [
        { ...PHONE, sub: 'Phone' },
        { ...LAPTOP, via: 'Sign-in and sync' },
      ],
    })
    expect(row(wrapper, 'Amperfy').text()).toContain(`Phone · ${ACCESS_KINDS.app.label}`)
    expect(row(wrapper, 'Laptop').text()).toContain('Sign-in and sync')
    expect(row(wrapper, 'Laptop').text()).not.toContain(ACCESS_KINDS.sync.label)
  })

  it('draws a sync line dashed', () => {
    const wrapper = mountFigure({ left: [PHONE, LAPTOP] })
    expect(row(wrapper, 'Laptop').find('.setup-figure__link--sync').exists()).toBe(true)
    expect(row(wrapper, 'Amperfy').find('.setup-figure__link--sync').exists()).toBe(false)
  })

  it('lists in the legend the kinds it uses, and only those', () => {
    const wrapper = mountFigure({
      right: [{ ...PHONE, id: 's', name: 'Navidrome', kind: 'server' }],
    })
    const legend = wrapper.find('.setup-figure__legend').text()
    expect(legend).toContain(ACCESS_KINDS.app.label)
    expect(legend).toContain(ACCESS_KINDS.server.label)
    expect(legend).not.toContain(ACCESS_KINDS.sync.label)
  })

  it('has no right column without a right side', () => {
    const wrapper = mountFigure({ rightHead: 'Right' })
    expect(wrapper.find('.setup-figure__grid--fan').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('Right')
  })
})
