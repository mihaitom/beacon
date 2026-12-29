// Real-browser test: what fits beside each other on the page, and what of it
// scrolls. Once an album is saved nothing can be changed any more, but its
// page still scrolls: over an inert element the wheel does nothing, and only
// a browser says what lies under the mouse.
import { afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { page } from 'vitest/browser'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import '@/assets/base.css'
import '@/stores/auth'
import { i18n } from '@/i18n'
import type { ReleaseMatch, TagFile } from '@/services/connect/tagging'
import TagAlbumForm from '../TagAlbumForm.vue'
import TagBench from '../TagBench.vue'

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
  vi.restoreAllMocks()
})

async function open(width: number, height: number): Promise<TagFile[]> {
  await page.viewport(width, height)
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
      source: { title: '', saveLabel: 'Save', read: async () => files, willDo: () => '' },
    } as never,
    global: { plugins: [pinia, i18n, router, createVuetify({ components, directives })] },
  })
  await flushPromises()
  return files
}

/** With an edition open that has a song for each file, and many fields. */
async function openMatch(width: number): Promise<void> {
  const files = await open(width, 800)
  const fields = Array.from({ length: 30 }, (_, i) => [`field${i}`, ['new']])
  const match = {
    release: { id: 'r', title: 'Album', artist: 'Band' },
    tracks: files.map(({ id }, i) => ({
      id: `t${id}`,
      disc: 1,
      position: i + 1,
      number: '',
      title: `Song ${i}`,
      artist: 'Band',
      length: 200,
    })),
    pairs: Object.fromEntries(
      files.map(({ id }) => [id, { track: `t${id}`, fit: 'fits', notes: [] }]),
    ),
    fields: Object.fromEntries(files.map(({ id }) => [id, Object.fromEntries(fields)])),
  } as unknown as ReleaseMatch
  Object.assign(wrapper.vm, { match })
  await expect.poll(() => rows().length).toBeGreaterThan(3)
}

const main = () => wrapper.find<HTMLElement>('.tag-bench__main').element
const rows = () => wrapper.findAll<HTMLElement>('[data-list-row]')
const list = () => wrapper.find<HTMLElement>('.list-detail__list').element
const detail = () => wrapper.find<HTMLElement>('.list-detail__detail').element
const frames = () => new Promise((resolve) => setTimeout(resolve, 100))

it('keeps a song beside the list, all of it in reach', async () => {
  await openMatch(1440)
  expect(list().offsetWidth).toBeGreaterThan(0)
  expect(detail().offsetWidth).toBeGreaterThan(0)
  main().scrollTop = 800
  await expect.poll(() => rows().some((row) => row.text().includes('Song 12'))).toBe(true)
  await frames()
  // The page's own head and foot take from the window's height.
  const [shown, seen] = [detail(), main()].map((element) => element.getBoundingClientRect())
  expect(shown!.top).toBeGreaterThanOrEqual(seen!.top)
  expect(shown!.bottom).toBeLessThanOrEqual(seen!.bottom)
  expect(detail().scrollHeight).toBeGreaterThan(detail().clientHeight)
})

it('draws the rows down to the foot of the page', async () => {
  await openMatch(1440)
  for (const top of [0, 400, 1200]) {
    main().scrollTop = top
    await frames()
    const last = rows().at(-1)!.element.getBoundingClientRect()
    expect(last.bottom).toBeGreaterThan(main().getBoundingClientRect().bottom)
  }
})

it('shows one at a time where both do not fit, and leads back to the row', async () => {
  await openMatch(1200)
  expect(detail().offsetWidth).toBe(0)
  const row = rows()[2]!.element
  row.click()
  await expect.poll(() => detail().offsetWidth).toBeGreaterThan(0)
  expect(list().offsetWidth).toBe(0)
  wrapper.find<HTMLElement>('.list-detail__back button').element.click()
  await expect.poll(() => list().offsetWidth).toBeGreaterThan(0)
  await expect.poll(() => document.activeElement).toBe(rows()[2]!.element)
})

it('scrolls on after it was saved, and lets nothing be changed', async () => {
  await open(1300, 700)
  const bench = wrapper.vm as unknown as { step: string; saved: string }
  bench.step = 'edit'
  await flushPromises()
  await expect.poll(() => main().scrollHeight - main().clientHeight).toBeGreaterThan(100)
  const box = main().getBoundingClientRect()
  const under = () =>
    document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2) as Element
  const form = wrapper.findComponent(TagAlbumForm).element
  expect(form.contains(under())).toBe(true)

  bench.saved = 'Saved'
  await flushPromises()
  expect(form.contains(under())).toBe(false)
  expect(main().contains(under())).toBe(true)
})
