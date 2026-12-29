// The tools page's overview: what lacks something, and the way to edit it.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import {
  getAcoustId,
  listAlbumGaps,
  type AlbumGap,
  type AlbumGapPage,
} from '@/services/connect/tagging'
import { bulkAlbum, bulkRun } from '@/services/connect/__tests__/bulkFixtures'
import type { BulkRun } from '@/services/connect/tagBulk'
import { getSoundCheck, type SoundCheckStatus } from '@/services/connect/soundCheck'
import { tidySteps } from '@/services/connect/__tests__/tidyFixtures'
import { useArtistSortStore } from '@/stores/artistSort'
import { useSoundCheckStore } from '@/stores/soundCheck'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTidyStepsStore } from '@/stores/tidySteps'
import TagOverviewSection from '../TagOverviewSection.vue'
import TidySteps from '../TidySteps.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  listAlbumGaps: vi.fn(),
  getAcoustId: vi.fn().mockResolvedValue({ state: 'linked' }),
}))
// The steps have their own test (TidySteps.test.ts), and so has the check.
vi.mock('@/services/connect/soundCheck', () => ({
  getSoundCheck: vi.fn().mockResolvedValue(undefined),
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

async function mountAt(address = '/tools/tags', active = true) {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/tools/:tool?', name: 'tools', component: { template: '<div />' } },
      { path: '/tools/tags/results', name: 'tag-bulk', component: { template: '<div />' } },
      { path: '/tools/tags/sound', name: 'sound-check', component: { template: '<div />' } },
      { path: '/tools/tags/loose', name: 'loose-songs', component: { template: '<div />' } },
      { path: '/tools/tags/sort', name: 'sort-artist', component: { template: '<div />' } },
      { path: '/tools/albums/:id', name: 'tag-album', component: { template: '<div />' } },
      { path: '/settings/:tab?', name: 'settings', component: { template: '<div />' } },
    ],
  })
  await router.push(address)
  wrapper = mount(TagOverviewSection, {
    props: { active },
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n, router],
      stubs: { CoverArt: true, TagHistorySection: true, TidySteps: true },
      mocks: { $emitter: emitter },
    },
  })
  await flushPromises()
}

const chip = (kind: string) =>
  wrapper
    .findAll('button.v-chip, .v-chip--link')
    .find((c) => c.text().includes(t(`tools.overview.lacks.${kind}`)))!
const steps = () => wrapper.findComponent(TidySteps)
const asked = () => vi.mocked(listAlbumGaps).mock.calls.at(-1)![0]

const heard = (change: Partial<SoundCheckStatus> = {}): SoundCheckStatus => ({
  running: false,
  waiting: false,
  keyNeeded: false,
  failure: '',
  songs: 100,
  checked: 100,
  other: 0,
  unknown: 0,
  unreadable: 0,
  ...change,
})

const search = vi.fn()

beforeEach(() => {
  setActivePinia(createPinia())
  const bulk = useTagBulkStore()
  bulk.watch = vi.fn()
  bulk.unwatch = vi.fn()
  bulk.search = search
  const sort = useArtistSortStore()
  sort.watch = vi.fn()
  sort.unwatch = vi.fn()
  search.mockReset().mockResolvedValue(undefined)
  vi.mocked(listAlbumGaps)
    .mockReset()
    .mockResolvedValue(page([album('1')]))
  vi.mocked(getSoundCheck).mockResolvedValue(undefined)
})
afterEach(() => {
  localStorage.clear()
  window.history.replaceState(null, '')
  vi.useRealTimers()
  wrapper.unmount()
  useSoundCheckStore().resetForLogout()
  document.body.innerHTML = ''
})

it('leads from an album to the page it is edited on, and counts what is left', async () => {
  await mountAt()
  expect(wrapper.find('a[href="/tools/albums/1"]').text()).toContain('Album 1')
  expect(wrapper.emitted('count')).toEqual([[1]])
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

it('leads to the loose songs of the last search', async () => {
  const run = bulkRun([
    bulkAlbum('a', { name: '[Unknown Album]', state: 'none', songs: 40 }),
    bulkAlbum('b', { state: 'none' }),
  ])
  useTagBulkStore().$patch((state) => Object.assign(state, { supported: true, run }))
  await mountAt()
  expect(wrapper.find('a[href="/tools/tags/loose"]').text()).toContain('40')
})

it('goes back from any filter to all that lack something', async () => {
  await mountAt('/tools/tags?lacks=year&q=tidy')
  const incomplete = wrapper
    .findAll('.v-chip')
    .find((c) => c.text().includes(t('tools.overview.incomplete')))!
  await incomplete.trigger('click')
  await flushPromises()
  expect(asked()).toMatchObject({ lacks: '', q: '' })
  expect(incomplete.attributes('aria-pressed')).toBe('true')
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

it('does not call off the way to an album because of a search just typed', async () => {
  await mountAt()
  let arrive: () => void = () => {}
  router.beforeResolve(() => new Promise<void>((resolve) => (arrive = resolve)))
  vi.useFakeTimers()
  await wrapper.find('input').setValue('tidy')
  const going = router.push('/tools/albums/1')
  await vi.runAllTimersAsync()
  arrive()
  await going
  expect(router.currentRoute.value.path).toBe('/tools/albums/1')
})

it("keeps its filter out of another tool's address, and puts it back in its own", async () => {
  await mountAt('/tools/tags?lacks=year')
  await wrapper.setProps({ active: false })
  await router.replace('/tools/measure')
  vi.useFakeTimers()
  await wrapper.find('input').setValue('tidy')
  await vi.runAllTimersAsync()
  expect(asked()).toMatchObject({ q: 'tidy' })
  expect(router.currentRoute.value.fullPath).toBe('/tools/measure')

  await router.replace('/tools/tags')
  await wrapper.setProps({ active: true })
  await vi.runAllTimersAsync()
  expect(router.currentRoute.value.fullPath).toBe('/tools/tags?q=tidy')
})

it('comes back with as many albums as were shown, at the one opened', async () => {
  const many = Array.from({ length: 90 }, (_, i) => album(String(i)))
  vi.mocked(listAlbumGaps).mockResolvedValue(page(many))
  await mountAt()
  await wrapper.find('a[href="/tools/albums/80"]').trigger('click')
  await flushPromises()
  wrapper.unmount()

  const scrolled = vi.fn(function (this: HTMLElement) {
    return this.textContent
  })
  const before = HTMLElement.prototype.scrollIntoView
  HTMLElement.prototype.scrollIntoView = scrolled as never
  await mountAt()
  HTMLElement.prototype.scrollIntoView = before
  expect(asked()).toMatchObject({ offset: 0, limit: 90 })
  expect(scrolled.mock.results[0]!.value).toContain('Album 80')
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

it('counts and looks again without the albums left as they are', async () => {
  vi.mocked(listAlbumGaps).mockResolvedValue(page([album('1')], { tidy: 990, left: 7 }))
  await mountAt()
  const incomplete = () =>
    wrapper.findAll('.v-chip').find((c) => c.text().includes(t('tools.overview.incomplete')))!
  expect(incomplete().text()).toContain('3')
  const before = vi.mocked(listAlbumGaps).mock.calls.length
  emitter.emit('albumsLeft')
  await flushPromises()
  expect(vi.mocked(listAlbumGaps).mock.calls.length).toBe(before + 1)
})

it('keeps albums there is nothing more to find for apart from the incomplete ones', async () => {
  vi.mocked(listAlbumGaps).mockResolvedValue(
    page([album('1')], { tidy: 990, left: 3, searched: 5 }),
  )
  await mountAt()
  const chipOf = (key: string) =>
    wrapper.findAll('.v-chip').find((c) => c.text().includes(t(`tools.overview.${key}`)))!
  expect(chipOf('incomplete').text()).toContain('2')
  expect(chipOf('searched').text()).toContain('5')
  await chipOf('searched').trigger('click')
  await flushPromises()
  expect(asked()).toMatchObject({ lacks: 'searched' })
  expect(router.currentRoute.value.query).toEqual({ lacks: 'searched' })
})

it('opens that group from its address, also when it is empty by now', async () => {
  await mountAt('/tools/tags?lacks=searched')
  expect(asked()).toMatchObject({ lacks: 'searched' })
  expect(wrapper.text()).toContain(t('tools.overview.searchedHint'))
})

it('looks again once tags were changed', async () => {
  await mountAt()
  vi.mocked(listAlbumGaps).mockResolvedValue(page([], { tidy: 1000, lacks: {} }))
  emitter.emit('tagsChanged', undefined as never)
  await flushPromises()
  expect(wrapper.text()).toContain(t('tools.overview.allTidy'))
})

it('counts albums that sound different, and does not call them all in order', async () => {
  vi.mocked(listAlbumGaps).mockResolvedValue(
    page([], { albums: 10, tidy: 10, lacks: {}, other: 4, open: 4 }),
  )
  await mountAt()
  expect(wrapper.find('a[href="/tools/tags/sound"]').text()).toContain(
    t('tools.overview.soundsOther'),
  )
  expect(wrapper.emitted('count')).toEqual([[4]])
  expect(wrapper.text()).toContain(t('tools.overview.butOther', { n: '4' }, 4))
})

it('says so when the albums cannot be read', async () => {
  vi.mocked(listAlbumGaps).mockRejectedValue(new Error('x'))
  await mountAt()
  expect(wrapper.find('[role="alert"]').exists()).toBe(true)
  expect(wrapper.text()).not.toContain(t('tools.overview.allTidy'))
})

describe('searching for many albums', () => {
  const known = (run: BulkRun | null) =>
    useTagBulkStore().$patch((state) => Object.assign(state, { supported: true, run }))
  const button = (text: string) =>
    [...document.querySelectorAll('button')].find((b) => b.textContent?.trim() === text)
  const click = async (text: string) => {
    button(text)!.click()
    await flushPromises()
  }
  /** The button on the page, and then the one in the dialog. */
  const start = async (n: number, then = t('tagging.bulk.start')) => {
    await click(label(n))
    await click(then)
  }
  const label = (n: number) => t('tagging.bulk.search', { n: String(n) }, n)

  it('is offered below the step only for a choice of albums', async () => {
    known(null)
    useTidyStepsStore().steps = tidySteps({ tags: { open: 1 } })
    await mountAt()
    expect(button(label(1))).toBeUndefined()
    expect(wrapper.text()).toContain(t('tools.overview.pickHint'))
    await chip('cover').trigger('click')
    await flushPromises()
    expect(button(label(1))).toBeDefined()
  })

  it('is for all the filter finds, not only those listed', async () => {
    known(null)
    vi.mocked(listAlbumGaps).mockResolvedValue(page([album('1')], { total: 300 }))
    await mountAt('/tools/tags?lacks=year')
    await start(300)
    expect(search).toHaveBeenCalledWith({ lacks: 'year', q: '' }, '')
    expect(router.currentRoute.value.name).toBe('tag-bulk')
  })

  it('looks up again those there was nothing more to find for', async () => {
    known(null)
    vi.mocked(listAlbumGaps).mockResolvedValue(page([album('1')], { total: 5, searched: 5 }))
    await mountAt('/tools/tags?lacks=searched')
    await start(5)
    expect(search).toHaveBeenCalledWith({ lacks: 'searched', q: '' }, '')
  })

  it('goes over the whole library again, and shows then all that would change', async () => {
    known(null)
    await mountAt('/tools/tags?q=tidy')
    const all = wrapper.findAll('.v-chip').find((c) => c.text().includes(t('tools.overview.all')))!
    vi.mocked(listAlbumGaps).mockResolvedValue(page([album('1', [])], { total: 300 }))
    await all.trigger('click')
    await flushPromises()
    expect(asked()).toMatchObject({ lacks: 'all', q: '' })
    await start(300)
    expect(search).toHaveBeenCalledWith({ lacks: 'all', q: '' }, '')
    expect(router.currentRoute.value.fullPath).toBe('/tools/tags/results?mode=all')

    // Also when the results are opened later, until another search.
    wrapper.unmount()
    known(bulkRun([bulkAlbum('x', { state: 'done' })]))
    await mountAt()
    expect(steps().props('results')).toMatchObject({ query: { mode: 'all' } })
    await start(300)
    expect(router.currentRoute.value.fullPath).toBe('/tools/tags/results')
  })

  const way = (kind: string) =>
    [...document.querySelectorAll<HTMLElement>('.choice-tiles .v-btn')].find((b) =>
      b.textContent!.includes(t(`tagging.bulk.listen.way.${kind}`)),
    )!

  it('listens to the songs as it was told to', async () => {
    known(null)
    await mountAt()
    await click(label(1))
    way('all').click()
    await click(t('tagging.bulk.start'))
    expect(search).toHaveBeenLastCalledWith({ lacks: '', q: '' }, 'all')
  })

  it('does not start listening before AcoustID is connected', async () => {
    known(null)
    vi.mocked(getAcoustId).mockResolvedValueOnce({ state: 'unlinked' })
    await mountAt()
    await click(label(1))
    const blocked = () => button(t('tagging.bulk.start'))!.disabled
    expect(blocked()).toBe(false)
    way('known').click()
    await flushPromises()
    expect(blocked()).toBe(true)
    expect(button(t('tagging.acoustid.connect'))).toBeTruthy()
    way('none').click()
    await flushPromises()
    expect(blocked()).toBe(false)
  })

  it('starts at once where there is nothing to choose', async () => {
    known(null)
    vi.mocked(getAcoustId).mockResolvedValueOnce({ state: 'unavailable' })
    await mountAt()
    await click(label(1))
    expect(search).toHaveBeenCalledWith({ lacks: '', q: '' }, '')
  })

  it('does not offer to check by sound what was checked already', async () => {
    known(null)
    vi.mocked(getSoundCheck).mockResolvedValue(heard({ checked: 99 }))
    await mountAt()
    await click(label(1))
    way('known').click()
    await click(t('common.cancel'))
    useSoundCheckStore().status = heard()
    await click(label(1))
    expect(way('known')).toBeUndefined()
    expect(way('all')).toBeDefined()
    // What was chosen before is no choice any more.
    await click(t('tagging.bulk.start'))
    expect(search).toHaveBeenLastCalledWith({ lacks: '', q: '' }, '')
  })

  it('is only for the albums ticked, until the filter changes', async () => {
    known(null)
    vi.mocked(listAlbumGaps).mockResolvedValue(page([album('1'), album('2')]))
    await mountAt()
    await wrapper
      .find(`input[aria-label="${t('importing.pick', { name: 'Album 2' })}"]`)
      .setValue(true)
    expect(router.currentRoute.value.name).toBe('tools')
    await chip('cover').trigger('click')
    await flushPromises()
    expect(button(label(2))).toBeDefined()
    await wrapper
      .find(`input[aria-label="${t('importing.pick', { name: 'Album 2' })}"]`)
      .setValue(true)
    await start(1)
    expect(search).toHaveBeenCalledWith({ albums: ['2'] }, '')
  })

  it('asks before it replaces results nobody has decided about', async () => {
    known(bulkRun([bulkAlbum('x')]))
    await mountAt()
    await click(label(1))
    expect(search).not.toHaveBeenCalled()
    await click(t('common.cancel'))
    expect(search).not.toHaveBeenCalled()
    await click(label(1))
    await click(t('tagging.bulk.replace.confirm'))
    expect(search).toHaveBeenCalled()
  })

  it('has nothing to replace when everything was decided', async () => {
    known(bulkRun([bulkAlbum('x', { state: 'done' })]))
    await mountAt()
    await start(1)
    expect(search).toHaveBeenCalled()
  })

  it('says why it was refused, and stays', async () => {
    known(null)
    search.mockRejectedValue(new Error('gone'))
    await mountAt()
    await start(1)
    expect(wrapper.text()).toContain('gone')
    expect(router.currentRoute.value.name).toBe('tools')
  })

  it('is for all incomplete ones from the step, whatever is listed below', async () => {
    known(null)
    useTidyStepsStore().steps = { tags: { open: 212 } } as never
    await mountAt('/tools/tags?lacks=year')
    steps().vm.$emit('search')
    await flushPromises()
    expect(document.body.textContent).toContain(label(212))
    await click(t('tagging.bulk.start'))
    expect(search).toHaveBeenCalledWith({ lacks: '', q: '' }, '')
  })

  it('is not offered by an older library', async () => {
    await mountAt()
    expect(wrapper.find('input[type="checkbox"]').exists()).toBe(false)
    expect(button(label(1))).toBeUndefined()
  })
})
