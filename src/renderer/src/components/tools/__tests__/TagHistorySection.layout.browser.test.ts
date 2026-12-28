// Real-browser test: the history stands in a narrow column, where the details
// take the place of the list, and those of an album the place of its run's.
import { afterEach, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import '@/assets/base.css'
import { i18n } from '@/i18n'
import {
  getTagChange,
  getTagChangeFiles,
  listTagChanges,
  type TagChangeSummary,
} from '@/services/connect/tagging'
import TagHistorySection from '../TagHistorySection.vue'

vi.mock('../settled', () => ({ SETTLED_MS: 0 }))
vi.mock('@/services/connect/tagging', { spy: true })

const change = (id: string, more: Partial<TagChangeSummary> = {}): TagChangeSummary => ({
  id,
  name: `Album ${id}`,
  kind: 'save',
  createdAt: 1_700_000_000,
  state: 'done',
  done: 1,
  total: 1,
  undoable: true,
  undone: false,
  ...more,
})

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

const settle = async () => {
  await new Promise((resolve) => setTimeout(resolve, 100))
  await flushPromises()
}

async function mountIt(width: number): Promise<void> {
  await page.viewport(1200, 800)
  setActivePinia(createPinia())
  const batch = { run: 'r', since: 1_699_990_000, albums: 40, failed: 3 }
  const albums = Array.from({ length: 40 }, (_, n) => change(`${n}`))
  vi.mocked(listTagChanges).mockImplementation(async (filter = {}) => {
    const changes = filter.batch ? albums : [change('run', { batch }), change('single')]
    return { total: changes.length, keptDays: 30, changes }
  })
  vi.mocked(getTagChange).mockImplementation(async (id) => ({
    ...change(id),
    skipped: 0,
    listed: 1,
  }))
  vi.mocked(getTagChangeFiles).mockResolvedValue([
    {
      path: 'Some Artist/2001 - Some Album/01 - Some Title.flac',
      title: 'Some Title',
      fields: [{ name: 'MOOD', before: ['Sad'], after: ['Glad'] }],
      cover: false,
      skipped: [],
    },
  ])
  wrapper = mount(TagHistorySection, {
    attachTo: document.body,
    attrs: { style: `width: ${width}px` },
    global: {
      plugins: [createVuetify({ components, directives, theme: { defaultTheme: 'dark' } }), i18n],
    },
  })
  await flushPromises()
  await settle()
}

const list = () => wrapper.find<HTMLElement>('.list-detail__list').element
const detail = () => wrapper.find<HTMLElement>('.list-detail__detail')
const backs = () =>
  detail()
    .findAll<HTMLElement>('button')
    .filter((one) => one.find('.mdi-arrow-left').exists() && one.element.offsetHeight > 0)

it('comes back from an album to its place in the run, then to the list', async () => {
  await mountIt(340)
  expect(detail().element.offsetHeight).toBe(0)
  await wrapper.find('[data-list-row]').trigger('click')
  await settle()
  expect(list().offsetHeight).toBe(0)

  const row = detail().find<HTMLElement>('[data-change="30"] [data-list-row]')
  row.element.scrollIntoView({ block: 'center' })
  await row.trigger('click')
  await settle()
  expect(detail().text()).toContain('Some Title')
  expect(detail().element.scrollWidth).toBeLessThanOrEqual(detail().element.clientWidth)
  // One way back at a time.
  expect(backs()).toHaveLength(1)

  await backs()[0]!.trigger('click')
  await settle()
  const { top, bottom } = row.element.getBoundingClientRect()
  expect(top).toBeGreaterThanOrEqual(0)
  expect(bottom).toBeLessThanOrEqual(innerHeight)
  await backs()[0]!.trigger('click')
  await settle()
  expect(list().offsetHeight).toBeGreaterThan(0)
})

it('has a way back to the run beside the list too', async () => {
  await mountIt(1100)
  await detail().find('[data-change="30"] [data-list-row]').trigger('click')
  await settle()
  expect(list().offsetHeight).toBeGreaterThan(0)
  await backs()[0]!.trigger('click')
  await settle()
  const row = detail().find('[data-change="30"]').element.getBoundingClientRect()
  const pane = detail().element.getBoundingClientRect()
  expect(row.top).toBeGreaterThanOrEqual(pane.top)
  expect(row.bottom).toBeLessThanOrEqual(pane.bottom)
})
