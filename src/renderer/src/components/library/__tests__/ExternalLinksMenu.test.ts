import { afterEach, describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { toExternalLinkList } from '../externalArtistLinks'
import ExternalLinksMenu from '../ExternalLinksMenu.vue'

async function openMenu(dark: boolean) {
  const vuetify = createVuetify({
    components,
    directives,
    theme: { defaultTheme: dark ? 'dark' : 'light' },
  })
  const links = toExternalLinkList({
    tidal: 'https://tidal.example/a',
    spotify: 'https://spotify.example/a',
  })
  const wrapper = mount(ExternalLinksMenu, {
    props: { links },
    global: { plugins: [vuetify, i18n] },
    attachTo: document.body,
  })
  await wrapper.get('button').trigger('click')
  await flushPromises()
  return wrapper
}

describe('ExternalLinksMenu', () => {
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('opens each service in a new tab, in the usual order', async () => {
    await openMenu(false)
    const items = [...document.querySelectorAll<HTMLAnchorElement>('a.v-list-item')]
    expect(items.map((item) => item.href)).toEqual([
      'https://spotify.example/a',
      'https://tidal.example/a',
    ])
    expect(items.every((item) => item.target === '_blank')).toBe(true)
  })

  it('turns the black glyphs white only on a dark theme', async () => {
    const inverted = () => document.querySelectorAll('.external-links-menu__icon--invert').length
    const light = await openMenu(false)
    expect(inverted()).toBe(0)
    light.unmount()
    await openMenu(true)
    expect(inverted()).toBe(1)
  })
})
