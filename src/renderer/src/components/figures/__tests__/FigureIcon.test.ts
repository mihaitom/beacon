// A figure's icon: a server's logo where the picture names one, otherwise
// the Material icon.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import FigureIcon from '../FigureIcon.vue'

const vuetify = createVuetify({ components, directives })
const mountIcon = (icon: string) =>
  mount(FigureIcon, { props: { icon }, global: { plugins: [vuetify] } })

describe('FigureIcon', () => {
  it('draws the logos of the servers it names, one for each', () => {
    const wrapper = mountIcon('logo:navidrome+jellyfin')
    expect(wrapper.find('.navidrome-icon').exists()).toBe(true)
    expect(wrapper.find('.jellyfin-icon').exists()).toBe(true)
    expect(wrapper.find('.plex-icon').exists()).toBe(false)
  })

  it('takes anything else for a Material icon', () => {
    const wrapper = mountIcon('mdi-laptop')
    expect(wrapper.find('svg').exists()).toBe(false)
    expect(wrapper.find('.mdi-laptop').exists()).toBe(true)
  })
})
