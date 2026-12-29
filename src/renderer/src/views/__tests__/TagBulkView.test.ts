// The results of a search for many albums: what is written, that it is asked
// about first, and that a doubtful match is never written along.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { bulkAlbum, bulkRun, effect } from '@/services/connect/__tests__/bulkFixtures'
import { getBulkRelease, type BulkAlbum, type BulkRun } from '@/services/connect/tagBulk'
import { fetchCoverPreview } from '@/services/connect/tagging'
import { useAuthStore } from '@/stores/auth'
import { useTagBulkStore } from '@/stores/tagBulk'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import TagBulkRow from '@/components/tools/TagBulkRow.vue'
import { useLibraryStore } from '@/stores/library'
import TagBulkView from '../TagBulkView.vue'

vi.mock('@/services/connect/tagBulk', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagBulk')>()),
  getBulkRelease: vi.fn(),
}))
vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  fetchCoverPreview: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

let wrapper: VueWrapper
let router: Router
const calls = {
  write: vi.fn(),
  settle: vi.fn(),
  unsettle: vi.fn(),
  split: vi.fn(),
  undo: vi.fn(),
  discard: vi.fn(),
  stop: vi.fn(),
  resume: vi.fn(),
  setHardlinks: vi.fn(),
}

async function show(albums: BulkAlbum[], change: Partial<BulkRun> = {}, query = '') {
  const store = useTagBulkStore()
  store.$patch({ loaded: true, supported: true })
  store.run = bulkRun(albums, change)
  await router.push(`/tools/tags/results${query}`)
  wrapper = mount(TagBulkView, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n, router], stubs: { CoverArt: true } },
  })
  await flushPromises()
}

const find = (text: string) =>
  [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.textContent?.trim() === text,
  )
async function click(text: string): Promise<void> {
  const found = find(text)
  if (!found) throw new Error(`no button "${text}"`)
  found.click()
  await flushPromises()
}
const many = (key: string, n: number) => t(`tagging.bulk.${key}`, { n: String(n) }, n)
const open = (group: string) =>
  wrapper
    .findAll('.v-chip')
    .find((chip) => chip.text().startsWith(t(`tagging.bulk.groups.${group}`)))!
    .trigger('click')
    .then(flushPromises)
const rows = () => wrapper.findAll('[data-list-row]')
const expand = (n = 0) => rows()[n]!.trigger('click').then(flushPromises)
/** What the detail beside the list is about. */
const about = () => wrapper.find('.bulk-details h3 .name-and-artist__name').text()
const tick = (name: string) =>
  wrapper.find(`input[aria-label="${t('importing.pick', { name })}"]`).setValue(true)

beforeEach(() => {
  setActivePinia(createPinia())
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  const store = useTagBulkStore()
  store.watch = vi.fn()
  store.unwatch = vi.fn()
  vi.mocked(getBulkRelease).mockReset().mockResolvedValue(null)
  for (const call of Object.values(calls)) call.mockReset().mockResolvedValue(undefined)
  Object.assign(store, calls)
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/tools/tags/results', name: 'tag-bulk', component: { template: '<p />' } },
      { path: '/tools/:tool?', name: 'tools', component: { template: '<p />' } },
      { path: '/tools/albums/:id/songs', name: 'tag-songs', component: { template: '<p />' } },
      { path: '/tools/tags/loose', name: 'loose-songs', component: { template: '<p />' } },
      { path: '/tools/albums/:id', name: 'tag-album', component: { template: '<p />' } },
    ],
  })
})

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

describe('writing', () => {
  it('takes over all clear ones, once that is confirmed', async () => {
    await show([
      bulkAlbum('a'),
      bulkAlbum('b'),
      bulkAlbum('c', { clear: false }),
      bulkAlbum('d', { missing: effect({ regroups: true }) }),
    ])
    await click(many('write', 2))
    expect(calls.write).not.toHaveBeenCalled()
    // 10 songs each.
    expect(document.body.textContent).toContain(many('willWrite', 20))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['a', 'b'], 'missing')
  })

  it.each([true, false])('takes incomplete ones along as the switch says: %s', async (on) => {
    const doubts = [{ kind: 'missing' as const, have: 3, of: 12 }]
    await show([bulkAlbum('a'), bulkAlbum('b', { clear: false, incomplete: true, doubts })])
    await click(many('write', 2))
    if (!on) {
      document.querySelector<HTMLInputElement>('.v-dialog input[type="checkbox"]')!.click()
      await flushPromises()
      expect(document.body.textContent).toContain(`${many('write', 1)}?`)
    }
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(on ? ['a', 'b'] : ['a'], 'missing')
  })

  it('says that songs are missing where there is nothing to leave out', async () => {
    await show([bulkAlbum('a', { clear: false, incomplete: true })])
    await click(many('write', 1))
    expect(document.querySelector('.v-dialog input[type="checkbox"]')).toBeNull()
    expect(document.body.textContent).toContain(many('areIncomplete', 1))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['a'], 'missing')
  })

  it('offers to write files with a second name, where there are any left to write', async () => {
    await show([bulkAlbum('a', { hardlinked: 2 }), bulkAlbum('b', { state: 'written' })])
    await wrapper.find('.tag-hardlinks input').setValue(true)
    expect(calls.setHardlinks).toHaveBeenCalledWith(true)
    wrapper.unmount()
    await show([bulkAlbum('a'), bulkAlbum('b', { state: 'written', hardlinked: 2 })])
    expect(wrapper.find('.tag-hardlinks').exists()).toBe(false)
  })

  it('writes nothing when that is called off', async () => {
    await show([bulkAlbum('a')])
    await click(many('write', 1))
    await click(t('common.cancel'))
    expect(calls.write).not.toHaveBeenCalled()
  })

  it('takes over everything only when that was chosen', async () => {
    await show([bulkAlbum('a')])
    await click(t('tagging.bulk.mode.all'))
    await click(many('write', 1))
    expect(document.body.textContent).toContain(t('tagging.bulk.will.all'))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['a'], 'all')
  })

  it('takes only the doubtful ones that were ticked, and none that regroups', async () => {
    await show(
      [
        bulkAlbum('a', { clear: false }),
        bulkAlbum('b', { clear: false }),
        bulkAlbum('c', { missing: effect({ regroups: true }) }),
      ],
      {},
      '?group=check',
    )
    expect(find(t('tagging.bulk.writePicked'))!.disabled).toBe(true)
    await tick('Album b')
    await tick('Album c')
    await click(many('write', 1))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['b'], 'missing')
  })

  it('counts ticked ones the search hides, instead of taking all it shows', async () => {
    const more = Array.from({ length: 30 }, (_, i) => bulkAlbum(`more${i}`))
    await show([bulkAlbum('a'), bulkAlbum('b'), ...more])
    await tick('Album a')
    await wrapper.find(`input[aria-label="${t('importing.search')}"]`).setValue('Album b')
    await flushPromises()
    await click(many('write', 1))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['a'], 'missing')
  })

  it('puts doubtful ones aside', async () => {
    await show([bulkAlbum('a', { clear: false }), bulkAlbum('b', { clear: false })])
    await tick('Album a')
    await click(t('tagging.bulk.settle'))
    expect(calls.settle).toHaveBeenCalledWith(['a'])
  })

  it('has a way back for those put aside, but not for those written', async () => {
    await show([bulkAlbum('a', { state: 'done' }), bulkAlbum('b', { state: 'written' })])
    await open('written')
    await expand(rows().findIndex((row) => row.text().includes('Album b')))
    expect(find(t('tagging.bulk.unsettle'))).toBeUndefined()
    await expand(rows().findIndex((row) => row.text().includes('Album a')))
    await click(t('tagging.bulk.unsettle'))
    expect(calls.unsettle).toHaveBeenCalledWith(['a'])
  })

  it('says why one failed, and tries those again that can be', async () => {
    await show([
      bulkAlbum('a', { state: 'failed', error: 'denied' }),
      bulkAlbum('b', { state: 'failed', error: 'confirm' }),
    ])
    expect(wrapper.text()).toContain(t('tagging.refused.denied'))
    expect(wrapper.text()).toContain(t('tagging.bulk.regroups'))
    await click(many('retry', 1))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['a'], 'missing')
  })

  it('looks again, unasked, where no file is touched by it', async () => {
    const nothing = effect({ fields: [], cover: false })
    await show([
      bulkAlbum('a', { state: 'failed', error: 'changed', retry: 'search', missing: nothing }),
      bulkAlbum('b', { state: 'failed', error: 'confirm', retry: 'write' }),
    ])
    await click(many('retry', 1))
    expect(calls.write).toHaveBeenCalledWith(['a'], 'missing')
  })

  it('takes back what could not be taken back, once that is confirmed', async () => {
    await show([bulkAlbum('a', { state: 'failed', error: 'denied', changeId: 'c', retry: 'undo' })])
    await click(many('retry', 1))
    expect(document.body.textContent).toContain(many('takesBack', 1))
    expect(document.body.textContent).not.toContain(t('tagging.bulk.will.missing'))
    expect(calls.write).not.toHaveBeenCalled()
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenCalledWith(['a'], 'missing')
  })

  it('says that it waits for the music folder', async () => {
    await show([bulkAlbum('a', { state: 'waiting' })], { state: 'searching', unreachable: true })
    expect(wrapper.text()).toContain(t('tagging.bulk.unreachable'))
  })

  it('shows a refusal, and keeps what was ticked', async () => {
    calls.write.mockRejectedValue(new Error('gone'))
    await show([bulkAlbum('a'), bulkAlbum('b')])
    await tick('Album b')
    await click(many('write', 1))
    await click(t('importing.go'))
    expect(wrapper.text()).toContain('gone')
    expect(find(many('write', 1))).toBeDefined()
  })
})

describe('the album beside the list', () => {
  const doubts = [
    { kind: 'score' as const, have: 65, of: 100 },
    { kind: 'pairs' as const, have: 10, of: 11 },
  ]
  const said = ({ kind, have, of }: (typeof doubts)[number]) =>
    t(`importing.doubt.${kind}`, { have: String(have), of: String(of) }, have)

  it('shows the match and all that speaks against it, its row only what weighs most', async () => {
    vi.mocked(getBulkRelease).mockResolvedValue({
      title: 'The Match',
      artist: 'Band',
      date: '1999-01-01',
      types: ['Album'],
      formats: 'CD',
      trackCount: 13,
    } as never)
    await show([bulkAlbum('a', { clear: false, doubts })])
    expect(rows()[0]!.text()).toContain(said(doubts[1]!))
    expect(rows()[0]!.text()).not.toContain(said(doubts[0]!))
    await vi.waitFor(() => expect(wrapper.text()).toContain('The Match'))
    expect(getBulkRelease).toHaveBeenCalledWith('a')
    expect(wrapper.find('.bulk-details').text()).toContain(said(doubts[0]!))
  })

  describe('the cover it would get', () => {
    const found = {
      id: 'r1',
      releaseGroup: 'g1',
      title: 'The Match',
      artist: 'Band',
      date: '',
      types: [],
    }
    const image = () => wrapper.find('.bulk-details img[src^="data:"]')
    const withCover = (id: string) => bulkAlbum(id, { missing: effect({ cover: true }) })
    beforeEach(() => {
      vi.mocked(getBulkRelease).mockResolvedValue(found as never)
      vi.mocked(fetchCoverPreview).mockReset()
    })

    it('is shown, with a word of caution for one found by its name', async () => {
      vi.mocked(fetchCoverPreview).mockResolvedValue({
        thumbnail: 'data:image/png;base64,AA',
        source: 'deezer',
      })
      await show([withCover('a')])
      await vi.waitFor(() => expect(image().exists()).toBe(true))
      expect(vi.mocked(fetchCoverPreview).mock.calls[0]![0]).toMatchObject(found)
      expect(wrapper.text()).toContain('Deezer')
      expect(wrapper.text()).toContain(t('tagging.bulk.coverByName'))
    })

    it('is not asked for where none would be written', async () => {
      await show([bulkAlbum('a')])
      await vi.waitFor(() => expect(wrapper.text()).toContain('The Match'))
      expect(fetchCoverPreview).not.toHaveBeenCalled()
    })

    it.each([
      ['none', () => vi.mocked(fetchCoverPreview).mockResolvedValue(null)],
      ['failed', () => vi.mocked(fetchCoverPreview).mockRejectedValue(new Error('away'))],
    ])('says so when there is no picture: %s', async (key, answer) => {
      vi.spyOn(console, 'warn').mockImplementation(() => {})
      answer()
      await show([withCover('a')])
      await vi.waitFor(() => expect(wrapper.text()).toContain(t(`tagging.cover.${key}`)))
    })
  })

  it('asks for no match the arrow keys only pass by', async () => {
    await show(['a', 'b', 'c'].map((id) => bulkAlbum(id)))
    await rows()[0]!.trigger('keydown', { key: 'ArrowDown' })
    await rows()[1]!.trigger('keydown', { key: 'ArrowDown' })
    expect(about()).toBe('Album c')
    await vi.waitFor(() => expect(getBulkRelease).toHaveBeenCalled())
    expect(vi.mocked(getBulkRelease).mock.calls).toEqual([['c']])
  })

  it('makes way for the one that takes its place once it is done', async () => {
    const [a, b, c, d, e] = ['a', 'b', 'c', 'd', 'e'].map((id) => bulkAlbum(id))
    await show([a!, b!, c!, d!, e!])
    await expand(2)
    // One before it goes first, so its place is another one.
    useTagBulkStore().run = bulkRun([b!, c!, d!, e!])
    await flushPromises()
    expect(about()).toBe('Album c')
    useTagBulkStore().run = bulkRun([b!, { ...c!, state: 'written' }, d!, e!])
    await flushPromises()
    expect(about()).toBe('Album d')
  })

  it('says when the match cannot be read', async () => {
    vi.mocked(getBulkRelease).mockRejectedValue(new Error('gone'))
    await show([bulkAlbum('a', { clear: false, doubts })])
    await vi.waitFor(() => expect(wrapper.text()).toContain(t('tagging.bulk.matchUnread')))
  })
})

describe('songs that are on no album together', () => {
  const doubts = [{ kind: 'pairs' as const, have: 10, of: 11 }]
  const loose = (more: Partial<BulkAlbum> = {}) =>
    bulkAlbum('u', { name: '[Unknown Album]', clear: false, doubts, ...more })

  it('go straight to being assigned one by one, all together', async () => {
    await show([loose(), loose({ id: 'v' }), bulkAlbum('n', { state: 'none', release: '' })])
    // The list is that of the albums, whatever comes first.
    expect(wrapper.findAllComponents(TagBulkRow)).toHaveLength(1)
    // 10 songs each.
    expect(wrapper.find('.v-chip').text()).toContain('20')
    await open('loose')
    expect(router.currentRoute.value.name).toBe('loose-songs')
  })

  it('are led to where the run found nothing else', async () => {
    await show([loose()])
    expect(wrapper.findAllComponents(TagBulkRow)).toHaveLength(0)
    expect(wrapper.find('a[href="/tools/tags/loose"]').exists()).toBe(true)
  })

  it.each([
    ['nothing found', { state: 'none' as const, release: '' }, 'loose'],
    ['taken for one by the name alone', { akin: [{ id: 'x', name: 'Other' }] }, 'loose'],
    ['an album nobody tagged', { clear: true, doubts: [] }, 'clear'],
    ['one with songs missing', { incomplete: true }, 'clear'],
    ['a name of its own', { name: 'Debut' }, 'check'],
    ['written', { state: 'written' as const }, 'written'],
  ])('are told from albums: %s', async (_, more, group) => {
    await show([loose(more)])
    expect(wrapper.find('.v-chip').text()).toContain(t(`tagging.bulk.groups.${group}`))
  })
})

describe('parts of one album', () => {
  const part = (id: string) => ({ id, name: id, artist: '', coverArt: '', songs: 5 })
  const joined = bulkAlbum('j', { joins: true, parts: [part('j'), part('k')] })

  it.each(['missing', 'all'] as const)('are joined only when asked for (%s)', async (mode) => {
    await show([bulkAlbum('a'), joined], {}, `?mode=${mode}`)
    await click(many('write', 1))
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenLastCalledWith(['a'], mode)
    await open('join')
    await click(many('join', 1))
    expect(calls.write).toHaveBeenCalledTimes(1)
    // Values there are stay, but not all of them.
    expect(document.body.textContent!.includes(t('tagging.bulk.will.join'))).toBe(
      mode === 'missing',
    )
    await click(t('importing.go'))
    expect(calls.write).toHaveBeenLastCalledWith(['j'], mode)
  })

  it('can be separated, but not while something is written', async () => {
    await show([joined])
    const split = () => wrapper.find('.bulk-details__split')
    await split().trigger('click')
    await flushPromises()
    expect(calls.split).toHaveBeenCalledWith('j')
    useTagBulkStore().run = bulkRun([joined], { state: 'writing' })
    await flushPromises()
    expect(split().attributes('disabled')).toBeDefined()
    useTagBulkStore().run = bulkRun([{ ...joined, state: 'written' }])
    await flushPromises()
    expect(split().exists()).toBe(false)
  })

  it('are listened to as the one album they are once written', async () => {
    const fetchAlbum = vi.fn(async (id: string) => ({ songs: [{ id: `song-${id}` }] }))
    useLibraryStore().fetchAlbum = fetchAlbum as never
    await show([joined])
    // Found anew: the row of another group is another one.
    const listen = () =>
      (wrapper.findComponent(TagBulkRow).vm as unknown as { hear: () => Promise<unknown> }).hear()
    await listen()
    expect(fetchAlbum.mock.calls.map(([id]) => id)).toEqual(['j', 'k'])
    fetchAlbum.mockClear()
    useTagBulkStore().run = bulkRun([{ ...joined, state: 'written' }])
    await flushPromises()
    await listen()
    expect(fetchAlbum.mock.calls.map(([id]) => id)).toEqual(['j'])
  })

  it('are opened together', async () => {
    await show([joined])
    await expand()
    await wrapper.find('.bulk-details a').trigger('click')
    await flushPromises()
    const { params, query } = router.currentRoute.value
    expect([params.id, query.with]).toEqual(['j', ['k']])
  })

  it('are named where nothing proved it, or where one was not selected', async () => {
    const other = [{ id: 'x', name: 'Other' }]
    await show([bulkAlbum('a', { akin: other, beside: other })])
    expect(wrapper.text()).toContain(t('importing.akin', { name: 'Other' }))
    expect(wrapper.text()).toContain(many('beside', 1))
  })
})

it('opens the menu of an album on a right click', async () => {
  await show([bulkAlbum('a')])
  const menu = wrapper.findComponent(LibraryItemMenu)
  const openAlbum = vi.spyOn(menu.vm as InstanceType<typeof LibraryItemMenu>, 'openAlbum')
  openAlbum.mockResolvedValue(undefined as never)
  await wrapper.findComponent(TagBulkRow).trigger('contextmenu')
  expect(openAlbum).toHaveBeenCalledWith(expect.anything(), 'a')
})

it('keeps the group in the address, for coming back', async () => {
  await show([bulkAlbum('a'), bulkAlbum('n', { state: 'none' })])
  await open('none')
  expect(router.currentRoute.value.query.group).toBe('none')
  expect(wrapper.text()).toContain('Album n')
  expect(wrapper.text()).not.toContain('Album a')
})

it('can be stopped while it searches, and goes on when asked', async () => {
  await show([bulkAlbum('a', { state: 'waiting' })], { state: 'searching' })
  await click(t('importing.stop'))
  expect(calls.stop).toHaveBeenCalled()
  useTagBulkStore().run = bulkRun([bulkAlbum('a', { state: 'waiting' })], { state: 'stopped' })
  await flushPromises()
  await click(t('tagging.bulk.resume'))
  expect(calls.resume).toHaveBeenCalled()
})

it('takes the whole run back only after asking, and not while it writes', async () => {
  const written = bulkAlbum('a', { state: 'written' })
  await show([written], { undoable: 1 })
  await click(t('tagging.bulk.undo.button'))
  expect(calls.undo).not.toHaveBeenCalled()
  await click(t('common.undo'))
  expect(calls.undo).toHaveBeenCalled()
  useTagBulkStore().run = bulkRun([written], { undoable: 1, state: 'writing' })
  await flushPromises()
  expect(find(t('tagging.bulk.undo.button'))!.disabled).toBe(true)
})

it('goes back to the overview once it is discarded', async () => {
  await show([bulkAlbum('a')])
  await click(t('tagging.bulk.discard.button'))
  // Another button of that name opened the question.
  const buttons = [...document.querySelectorAll<HTMLButtonElement>('.v-card button')]
  buttons.find((b) => b.textContent?.trim() === t('tagging.discard.confirm'))!.click()
  await flushPromises()
  expect(calls.discard).toHaveBeenCalled()
  expect(router.currentRoute.value.path).toBe('/tools/tags')
})

it('is for administrators of the own library', async () => {
  useAuthStore().$patch({ isAdmin: false })
  await show([bulkAlbum('a')])
  expect(wrapper.text()).toContain(t('tools.notAllowed'))
  expect(wrapper.text()).not.toContain('Album a')
})
