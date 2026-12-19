// Two Jellyfin logos on one page must not share their gradient's id:
// url(#id) takes the first in the page, and a hidden first one leaves every
// logo without colour.
import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import JellyfinIcon from '../JellyfinIcon.vue'

describe('JellyfinIcon', () => {
  it('gives each logo a gradient of its own, and paints with that one', () => {
    const [first, second] = [mount(JellyfinIcon), mount(JellyfinIcon)]
    const idOf = (wrapper: typeof first) => wrapper.find('linearGradient').attributes('id')
    expect(idOf(first)).not.toBe(idOf(second))
    for (const path of second.findAll('path')) {
      expect(path.attributes('fill')).toBe(`url(#${idOf(second)})`)
    }
  })
})
