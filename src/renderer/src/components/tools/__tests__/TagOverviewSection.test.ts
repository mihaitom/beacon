// The tools page's overview: what lacks something, and the way to edit it.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { listAlbumGaps, type AlbumGap, type AlbumGapPage } from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import TagOverviewSection from '../TagOverviewSection.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  listAlbumGaps: vi.fn(),
}))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  listLibraries: vi.fn(),
}))

const t = i18n.global.t
const vuetify = createVuetify({ components, directives })

const album = (id: string, lacks: AlbumGap['lacks'] = ['year']): AlbumGap => ({
  id,
  name: `Album ${id}`,
  artist: 'Band',
  coverArt: `al-${id}`,
  lacks,
})
const page = (found: AlbumGap[], more: Partial<AlbumGapPage> = {}): AlbumGapPage => ({
  albums: 1000,
  tidy: 999,
  lacks: { year: 1, cover: 1 },
  total: found.length,
  found,
  ...more,
})

let wrapper: VueWrapper
let router: Router

async function mountAt(address = '/tools/tags') {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/tools/:tool?', name: 'tools', component: { template: '<div />' } },
      { path: '/tools/albums/:id', name: 'tag-album', component: { template: '<div />' } },
      { path: '/settings/:tab?', name: 'settings', component: { template: '<div />' } },
    ],
  })
  await router.push(address)
  wrapper = mount(TagOverviewSection, {
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n, router],
      stubs: { CoverArt: true, TagHistorySection: true },
      mocks: { $emitter: emitter },
    },
  })
  await flushPromises()
}

const chip = (kind: string) =>
  wrapper
    .findAll('button.v-chip, .v-chip--link')
    .find((c) => c.text().includes(t(`tools.overview.lacks.${kind}`)))!
const asked = () => vi.mocked(listAlbumGaps).mock.calls.at(-1)![0]

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(listAlbumGaps)
    .mockReset()
    .mockResolvedValue(page([album('1')]))
  vi.mocked(listLibraries).mockResolvedValue([
    { id: 1, name: 'Music' },
    { id: 2, name: 'Unsorted' },
  ] as OwnLibrary[])
})
afterEach(() => {
  vi.useRealTimers()
  wrapper.unmount()
  document.body.innerHTML = ''
})

it('leads from an album to the page it is edited on, and counts what is left', async () => {
  await mountAt()
  expect(wrapper.find('a[href="/tools/albums/1"]').text()).toContain('Album 1')
  expect(wrapper.emitted('count')).toEqual([[1]])
  // 999 of 1000 are not all of them.
  expect((wrapper.vm as unknown as { percent: number }).percent).toBe(99)
})

it('filters by what is lacking, and keeps that in the address', async () => {
  await mountAt()
  await chip('cover').trigger('click')
  await flushPromises()
  expect(asked()).toMatchObject({ lacks: 'cover' })
  expect(router.currentRoute.value.fullPath).toBe('/tools/tags?lacks=cover')
  await chip('cover').trigger('click')
  await flushPromises()
  expect(asked()).toMatchObject({ lacks: '' })

  wrapper.unmount()
  await mountAt('/tools/tags?lacks=year')
  expect(asked()).toMatchObject({ lacks: 'year' })
})

it('finds any album by words, whatever was filtered before', async () => {
  await mountAt('/tools/tags?lacks=year')
  vi.useFakeTimers()
  vi.mocked(listAlbumGaps).mockResolvedValue(page([album('tidy', [])]))
  await wrapper.find('input').setValue('tidy ')
  await vi.runAllTimersAsync()
  expect(asked()).toMatchObject({ q: 'tidy', lacks: '' })
  expect(wrapper.find('a[href="/tools/albums/tidy"]').exists()).toBe(true)
})

it('does not let a slow answer replace a newer one', async () => {
  await mountAt()
  let late: (page: AlbumGapPage) => void = () => {}
  vi.mocked(listAlbumGaps).mockReturnValueOnce(new Promise((resolve) => (late = resolve)))
  await chip('cover').trigger('click')
  await chip('year').trigger('click')
  await flushPromises()
  late(page([album('late')]))
  await flushPromises()
  expect(wrapper.text()).not.toContain('Album late')
})

it('adds the next page, without an album that moved onto it', async () => {
  vi.mocked(listAlbumGaps).mockResolvedValue(page([album('1'), album('2')], { total: 3 }))
  await mountAt()
  vi.mocked(listAlbumGaps).mockResolvedValue(page([album('2'), album('3')], { total: 3 }))
  await wrapper
    .findAll('button')
    .find((b) => b.text() === t('tools.missing.more'))!
    .trigger('click')
  await flushPromises()
  expect(asked()).toMatchObject({ offset: 2 })
  expect(wrapper.findAll('a').map((a) => a.attributes('href'))).toEqual([
    '/tools/albums/1',
    '/tools/albums/2',
    '/tools/albums/3',
  ])
})

it('looks again once tags were changed', async () => {
  await mountAt()
  vi.mocked(listAlbumGaps).mockResolvedValue(page([], { tidy: 1000, lacks: {} }))
  emitter.emit('tagsChanged', undefined as never)
  await flushPromises()
  expect(wrapper.text()).toContain(t('tools.overview.allTidy'))
})

it('says so when the albums cannot be read', async () => {
  vi.mocked(listAlbumGaps).mockRejectedValue(new Error('x'))
  await mountAt()
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  expect(wrapper.text()).not.toContain(t('tools.overview.allTidy'))
})

it('renames the library picked, but not while a change is written', async () => {
  const renamed = vi.fn()
  emitter.on('renameFiles', renamed)
  await mountAt()
  await wrapper
    .findAll('button')
    .find((b) => b.text() === t('tools.rename.title'))!
    .trigger('click')
  await flushPromises()
  const entry = () =>
    [...document.querySelectorAll<HTMLElement>('.v-list-item')].find((i) =>
      i.textContent?.includes('Unsorted'),
    )!
  useTaggingStore().running = { id: 'c', name: 'x', done: 0, total: 1 }
  await flushPromises()
  expect(entry().classList).toContain('v-list-item--disabled')
  useTaggingStore().running = null as never
  await flushPromises()
  entry().click()
  expect(renamed).toHaveBeenCalledWith({ library: 2, name: 'Unsorted' })
  emitter.off('renameFiles', renamed)
})
