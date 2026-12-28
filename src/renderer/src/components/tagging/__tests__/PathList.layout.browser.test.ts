// Real-browser test for the long list of paths - run via `pnpm test:layout`.
// Which rows are drawn, and so which are fetched, follows from their height
// and the scroll position; jsdom has neither.
import { afterEach, expect, it, vi } from 'vitest'
import { userEvent } from 'vitest/browser'
import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import '@/assets/main.css'
import 'vuetify/styles'
import { i18n } from '@/i18n'
import PathList from '../PathList.vue'

const TOTAL = 20_000
let wrapper: VueWrapper | null = null
afterEach(() => wrapper?.unmount())

const settled = () => new Promise((resolve) => setTimeout(resolve, 400))
const folder = 'A folder with a name that is far too long to fit in one line/'.repeat(3)

it('draws and fetches only what is looked at, anywhere in the list', async () => {
  const load = vi.fn(async (offset: number, limit: number) =>
    Array.from({ length: Math.min(limit, TOTAL - offset) }, (_, i) => ({
      from: `${folder}old ${offset + i}.mp3`,
      to: `${folder}new ${offset + i}.mp3`,
      note: offset + i === TOTAL - 1 ? 'the last' : '',
    })),
  )
  wrapper = mount(PathList, {
    props: { total: TOTAL, load, label: 'All' },
    attachTo: document.body,
    global: {
      plugins: [createVuetify({ components, directives }), i18n, createPinia()],
    },
  })
  await settled()
  const scroller = wrapper.find<HTMLElement>('.path-list__rows').element
  const drawn = () => wrapper!.findAll('.path-list__row')
  expect(drawn().length).toBeLessThan(100)
  expect(load).toHaveBeenCalledTimes(1)

  // By a key, as a user does: a script can also scroll what they cannot.
  // Pressed again until it moves: on a busy machine a single press has gone
  // without effect.
  await vi.waitFor(
    async () => {
      scroller.focus()
      await userEvent.keyboard('{PageDown}')
      expect(scroller.scrollTop).toBeGreaterThan(0)
    },
    { timeout: 5000, interval: 200 },
  )

  // As dragging the bar does: past everything on the way. Without waiting for
  // frames: on a busy machine one can take as long as a rest.
  for (const part of [0.2, 0.4, 0.6, 0.8, 1]) {
    scroller.scrollTop = scroller.scrollHeight * part
    scroller.dispatchEvent(new Event('scroll'))
  }
  await vi.waitFor(() => expect(drawn().at(-1)!.text()).toContain('the last'), { timeout: 5000 })
  const last = drawn().at(-1)!
  expect(drawn().length).toBeLessThan(100)
  expect(load.mock.calls.length).toBeLessThanOrEqual(3)

  // The row is as high as the list takes it to be, and the name in view.
  const box = scroller.getBoundingClientRect()
  expect(last.element.getBoundingClientRect().height).toBe(72)
  expect(last.element.getBoundingClientRect().bottom).toBeLessThanOrEqual(box.bottom + 1)
  for (const file of last.findAll('.path-list__file')) {
    expect(file.element.scrollWidth).toBeLessThanOrEqual(file.element.clientWidth + 1)
    expect(file.element.getBoundingClientRect().right).toBeLessThanOrEqual(box.right)
  }
})

it('asks once for a page under way, and again after it failed', async () => {
  let answer: { resolve: (rows: { from: string }[]) => void; reject: (e: Error) => void }
  const load = vi.fn(
    () => new Promise<{ from: string }[]>((resolve, reject) => (answer = { resolve, reject })),
  )
  wrapper = mount(PathList, {
    props: { total: 3, load, label: 'All' },
    attachTo: document.body,
    global: { plugins: [createVuetify({ components, directives }), i18n, createPinia()] },
  })
  const scroller = wrapper.find('.path-list__rows')
  await scroller.trigger('scroll')
  await settled()
  expect(load).toHaveBeenCalledTimes(1)

  answer!.reject(new Error('no answer'))
  await settled()
  expect(wrapper.text()).toContain('no answer')
  // Too short to scroll: the button is the only way.
  await wrapper.find('.path-list__failure button').trigger('click')
  expect(load).toHaveBeenCalledTimes(2)
  answer!.resolve(['a', 'b', 'c'].map((from) => ({ from })))
  await settled()
  expect(wrapper.text()).not.toContain('no answer')
  expect(wrapper.findAll('.path-list__file')).toHaveLength(3)
})
