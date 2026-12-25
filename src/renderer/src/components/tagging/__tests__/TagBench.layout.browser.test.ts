// Real-browser test: once an album is saved nothing can be changed any more,
// but its page still scrolls. Over an inert element the wheel does nothing,
// and only a browser says what lies under the mouse.
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { page } from 'vitest/browser'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import '@/stores/auth'
import { i18n } from '@/i18n'
import type { TagFile } from '@/services/connect/tagging'
import TagAlbumForm from '../TagAlbumForm.vue'
import TagBench from '../TagBench.vue'

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

it('scrolls on after it was saved, and lets nothing be changed', async () => {
  await page.viewport(1300, 700)
  vi.spyOn(window, 'fetch').mockImplementation(async () => new Response('{}', { status: 404 }))
  const pinia = createPinia()
  setActivePinia(pinia)
  const files = Array.from({ length: 40 }, (_, i) => ({
    id: String(i),
    albumId: 'al',
    path: `A/${i}.flac`,
    library: 'Music',
    libraryId: 1,
    revision: 'r',
    duration: 200,
    fields: { album: ['Album'], title: [`Song ${i}`] },
    hasCover: false,
    locked: '',
  })) as unknown as TagFile[]
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: { template: '<div />' } }],
  })
  await router.push('/')
  wrapper = mount(TagBench as never, {
    attachTo: document.body,
    props: {
      progress: 0,
      source: { title: '', saveLabel: 'Save', read: async () => files },
    } as never,
    global: { plugins: [pinia, i18n, router, createVuetify({ components, directives })] },
  })
  await flushPromises()
  const bench = wrapper.vm as unknown as { step: string; saved: string }
  bench.step = 'edit'
  await flushPromises()
  const main = wrapper.find('.tag-bench__main').element
  await expect.poll(() => main.scrollHeight - main.clientHeight).toBeGreaterThan(100)
  const box = main.getBoundingClientRect()
  const under = () =>
    document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2) as Element
  const form = wrapper.findComponent(TagAlbumForm).element
  expect(form.contains(under())).toBe(true)

  bench.saved = 'Saved'
  await flushPromises()
  expect(form.contains(under())).toBe(false)
  expect(main.contains(under())).toBe(true)
})
