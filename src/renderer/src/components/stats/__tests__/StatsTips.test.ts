import { describe, expect, it } from 'vitest'
import { h } from 'vue'
import { mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import StatsTips from '../StatsTips.vue'

const vuetify = createVuetify({ components, directives })

describe('StatsTips', () => {
  // A year of days sits in the slot: rendering it again on every move made
  // the tooltip trail the pointer.
  it('moves the tooltip without rendering what it points at again', async () => {
    let renders = 0
    const wrapper = mount(StatsTips, {
      slots: {
        default: () => {
          renders++
          return [h('div', { 'data-tip': 'first' }), h('div', { 'data-tip': 'second' })]
        },
      },
      global: { plugins: [vuetify] },
    })
    const [first, second] = wrapper.findAll('[data-tip]')
    const before = renders

    await first!.trigger('pointerover')
    await second!.trigger('pointerover')

    const bubble = wrapper.findComponent({ name: 'StatsTipBubble' })
    expect((bubble.vm as unknown as { text: string }).text).toBe('second')
    expect(renders).toBe(before)

    await wrapper.trigger('pointerleave')
    expect((bubble.vm as unknown as { target: unknown }).target).toBeNull()
  })
})
