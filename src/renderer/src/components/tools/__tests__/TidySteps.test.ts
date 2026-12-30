// The steps for tidying up: which one is next, what each can do, and the one
// line once all are through.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { pushAccountSettings } from '@/services/connect/accountSettings'
import {
  getDuplicateSearch,
  listDuplicates,
  resolveDuplicates,
  startDuplicateSearch,
  type DuplicateGroup,
} from '@/services/connect/ownLibrary'
import { acceptSound, getSoundCheck, startSoundCheck } from '@/services/connect/soundCheck'
import { getAcoustId } from '@/services/connect/tagging'
import {
  findTidyArtists,
  getTidySteps,
  leaveAllTidy,
  leaveTidy,
  listTidyLeft,
  listTidyVersions,
  setTidyThrough,
  skipTidyStep,
  type TidySteps as Steps,
} from '@/services/connect/tidySteps'
import { albumSongs, songToHear } from '@/services/library/listening'
import { bulkAlbum, bulkRun, effect } from '@/services/connect/__tests__/bulkFixtures'
import { tidySteps } from '@/services/connect/__tests__/tidyFixtures'
import type { SortRun } from '@/services/connect/artistSort'
import { useArtistSortStore } from '@/stores/artistSort'
import { useSoundCheckStore } from '@/stores/soundCheck'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTidyStepsStore } from '@/stores/tidySteps'
import TidySteps from '../TidySteps.vue'

vi.mock('@/services/connect/tidySteps', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tidySteps')>()),
  findTidyArtists: vi.fn(),
  leaveAllTidy: vi.fn(),
  getTidySteps: vi.fn(),
  leaveTidy: vi.fn(),
  listTidyLeft: vi.fn(),
  listTidyVersions: vi.fn(),
  setTidyThrough: vi.fn(),
  skipTidyStep: vi.fn(),
}))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  getDuplicateSearch: vi.fn(),
  listDuplicates: vi.fn(),
  resolveDuplicates: vi.fn(),
  startDuplicateSearch: vi.fn(),
}))
vi.mock('@/services/connect/soundCheck', () => ({
  acceptSound: vi.fn(),
  getSoundCheck: vi.fn(),
  startSoundCheck: vi.fn(),
}))
vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  getAcoustId: vi.fn(),
}))
vi.mock('@/services/library/listening', () => ({
  albumSongs: vi.fn().mockResolvedValue([]),
  songToHear: vi.fn().mockResolvedValue([]),
}))
vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const t = i18n.global.t
const s = (key: string, n?: number) =>
  n === undefined ? t(`tools.steps.${key}`) : t(`tools.steps.${key}`, { n: String(n) }, n)
const vuetify = createVuetify({ components, directives })

let wrapper: VueWrapper
let router: Router

const HEARD = {
  running: false,
  waiting: false,
  keyNeeded: false,
  failure: '' as const,
  songs: 100,
  checked: 100,
  other: 0,
  unknown: 0,
  unreadable: 0,
}
const SEARCH = {
  running: false,
  phase: '',
  done: 0,
  total: 0,
  started: null,
  finished: null,
  part: 1,
  parts: 1,
}

async function show(steps: Steps) {
  vi.mocked(getTidySteps).mockResolvedValue(steps)
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      '/tools/:tool?|tools',
      '/results|tag-bulk',
      '/sound|sound-check',
      '/sort|sort-artist',
      '/artists|sort-artists',
      '/albums/:id|tag-album',
      '/settings/:tab?|settings',
    ].map((route) => {
      const [path, name] = route.split('|') as [string, string]
      return { path, name, component: { template: '<div />' } }
    }),
  })
  await router.push('/tools/tags')
  wrapper = mount(TidySteps, {
    props: { results: { name: 'tag-bulk' } },
    attachTo: document.body,
    global: {
      plugins: [vuetify, i18n, router],
      stubs: { CoverArt: true },
      mocks: { $emitter: emitter },
    },
  })
  await flushPromises()
}

const button = (text: string) =>
  wrapper.findAll<HTMLElement>('.v-btn').find((b) => b.text() === text)
const click = async (text: string) => {
  await button(text)!.trigger('click')
  await flushPromises()
}
const opened = () => wrapper.find('[aria-expanded="true"]').text()
const outstanding = () => wrapper.findAll('.v-btn--variant-flat.bg-primary').map((b) => b.text())

beforeEach(() => {
  setActivePinia(createPinia())
  vi.clearAllMocks()
  vi.mocked(getSoundCheck).mockResolvedValue({ ...HEARD })
  vi.mocked(startSoundCheck).mockResolvedValue({ ...HEARD, running: true })
  vi.mocked(getAcoustId).mockResolvedValue({ state: 'linked' })
  vi.mocked(getDuplicateSearch).mockResolvedValue({ ...SEARCH })
  vi.mocked(startDuplicateSearch).mockResolvedValue({ ...SEARCH, running: true })
  vi.mocked(listDuplicates).mockResolvedValue({
    groups: [],
    scope: { libraries: [2], within: false },
  } as never)
  vi.mocked(setTidyThrough).mockImplementation(async () => tidySteps({ through: 1 }))
})
afterEach(() => {
  wrapper.unmount()
  useSoundCheckStore().resetForLogout()
  localStorage.clear()
  document.body.innerHTML = ''
})

it('opens the step that is next, with the one button that stands out', async () => {
  vi.mocked(getSoundCheck).mockResolvedValue({ ...HEARD, checked: 0 })
  await show(tidySteps({ sound: { unheard: 100 }, tags: { open: 2 } }))
  expect(opened()).toContain(s('sound.name'))
  expect(outstanding()).toEqual([t('tools.sound.check', { n: '100' }, 100)])
})

it('shows what somebody started, but not files compared by themselves', async () => {
  const names = { known: false, counting: true }
  await show(tidySteps({ tags: { open: 2 }, names }))
  expect(opened()).toContain(s('tags.name'))
  wrapper.unmount()
  vi.mocked(getDuplicateSearch).mockResolvedValue({ ...SEARCH, running: true })
  await show(tidySteps({ tags: { open: 2 }, names }))
  expect(opened()).toContain(s('duplicates.name'))
})

it('goes on to the next step once one is through', async () => {
  useTagBulkStore().supported = true
  await show(tidySteps({ tags: { open: 2 }, duplicates: { searched: false } }))
  expect(opened()).toContain(s('tags.name'))
  expect(outstanding()).toEqual([s('tags.lookUp', 2)])
  await click(s('tags.lookUp', 2))
  expect(wrapper.emitted('search')).toHaveLength(1)

  vi.mocked(getTidySteps).mockResolvedValue(tidySteps({ duplicates: { searched: false } }))
  emitter.emit('tagsChanged', { songs: [], albums: [] })
  await flushPromises()
  expect(opened()).toContain(s('duplicates.name'))
  await click(s('duplicates.start'))
  // With what the last search took in.
  expect(startDuplicateSearch).toHaveBeenCalledWith([2])
})

it('lets somebody pick the libraries when those of the last search are gone', async () => {
  vi.mocked(listDuplicates).mockResolvedValue({
    groups: [],
    scope: { libraries: [], within: true, all: false },
  } as never)
  await show(tidySteps({ through: 1, fresh: 3, sound: { unheard: 30, fresh: 30 } }))
  await click(s('checkFresh', 3))
  expect(startDuplicateSearch).not.toHaveBeenCalled()
  // Nothing was checked yet.
  expect(setTidyThrough).not.toHaveBeenCalled()
  expect(router.currentRoute.value.path).toBe('/tools/duplicates')
})

it('closes a step opened out of turn once it is done', async () => {
  await show(tidySteps({ tags: { open: 2 }, names: { open: 1 } }))
  await wrapper.findAll('.tidy-steps__line').at(-1)!.trigger('click')
  expect(opened()).toContain(s('names.name'))
  vi.mocked(getTidySteps).mockResolvedValue(tidySteps({ tags: { open: 2 } }))
  emitter.emit('tagsChanged', { songs: [], albums: [] })
  await flushPromises()
  expect(opened()).toContain(s('tags.name'))
})

it('leaves the files open that were only compared once more', async () => {
  await show(tidySteps({ tags: { open: 2 } }))
  await wrapper.findAll('.tidy-steps__line').at(-1)!.trigger('click')
  for (const counting of [true, false]) {
    vi.mocked(getTidySteps).mockResolvedValue(tidySteps({ tags: { open: 2 }, names: { counting } }))
    emitter.emit('tagsChanged', { songs: [], albums: [] })
    await flushPromises()
  }
  expect(opened()).toContain(s('names.name'))
})

it('fills in a clear match with a click, and leads to the page for the others', async () => {
  const bulk = useTagBulkStore()
  bulk.supported = true
  bulk.run = bulkRun([
    bulkAlbum('1', { missing: effect({ fields: ['genre'], cover: true }) }),
    bulkAlbum('2', { clear: false }),
  ])
  bulk.write = vi.fn().mockResolvedValue(undefined)
  const album = (id: string) =>
    ({ id, name: `Album ${id}`, artist: 'Band', coverArt: '', lacks: ['genre'] }) as never
  await show(tidySteps({ tags: { open: 3, finds: [album('1'), album('2'), album('3')] } }))
  const what = new Intl.ListFormat(i18n.global.locale as unknown as string).format([
    t('tagging.fields.genre'),
    s('tags.cover'),
  ])
  await click(t('tools.steps.tags.fill', { what }))
  expect(bulk.write).toHaveBeenCalledWith(['1'], 'missing')
  expect(button(s('tags.edition'))!.attributes('href')).toBe('/albums/2')
  expect(button(s('tags.byHand'))!.attributes('href')).toBe('/albums/3')
})

it('says that matches are waiting, and leads to them rather than to a new search', async () => {
  const bulk = useTagBulkStore()
  bulk.supported = true
  bulk.run = bulkRun([bulkAlbum('1'), bulkAlbum('2')])
  await show(tidySteps({ sound: { open: 7 }, tags: { open: 5 } }))
  expect(opened()).toContain(s('tags.waiting', 2))
  expect(outstanding()).toEqual([t('tagging.bulk.show')])
  expect(button(t('tagging.bulk.show'))!.attributes('href')).toBe('/results')
  await click(t('tagging.bulk.replace.confirm'))
  expect(wrapper.emitted('search')).toHaveLength(1)
})

it('still leads to results without a match to take over', async () => {
  const bulk = useTagBulkStore()
  bulk.supported = true
  bulk.run = bulkRun([bulkAlbum('1', { state: 'none' })])
  await show(tidySteps({ sound: { open: 0 }, tags: { open: 5 } }))
  expect(opened()).toContain(s('tags.name'))
  expect(button(t('tagging.bulk.show'))!.attributes('href')).toBe('/results')
})

it('leaves something as it is, and brings it back', async () => {
  const finds = [
    {
      id: 'ar',
      name: 'Björk',
      coverArt: '',
      albums: 60,
      single: 45,
      doubles: 0,
      scattered: true,
      songs: 200,
    },
  ]
  await show(tidySteps({ artists: { open: 1, finds } }))
  vi.mocked(leaveTidy).mockResolvedValue(tidySteps({ artists: { open: 1, left: 1 } }))
  await click(s('leave'))
  expect(leaveTidy).toHaveBeenLastCalledWith('artists', 'ar', true)

  vi.mocked(listTidyLeft).mockResolvedValue([{ id: 'ar', name: 'Björk', artist: '', coverArt: '' }])
  await click(t('tools.steps.left', { n: '1' }))
  await click(s('back'))
  expect(leaveTidy).toHaveBeenLastCalledWith('artists', 'ar', false)
})

it('leaves all a step has found at once, but not without asking', async () => {
  const gap = (id: string) => ({ id, name: id, artist: '', coverArt: '', lacks: ['year' as const] })
  const left = vi.fn()
  emitter.on('albumsLeft', left)
  await show(tidySteps({ tags: { open: 1, finds: [gap('a')] } }))
  // One has its own button.
  expect(button(s('leaveAll'))).toBeUndefined()
  wrapper.unmount()

  await show(tidySteps({ tags: { open: 2, finds: [gap('a'), gap('b')] } }))
  vi.mocked(leaveAllTidy).mockResolvedValue(tidySteps({ tags: { left: 2 } }))
  const answer = async (text: string) => {
    const buttons = [...document.querySelectorAll<HTMLElement>('.v-dialog .v-btn')]
    buttons.find((b) => b.textContent?.trim() === text)!.click()
    await flushPromises()
  }
  await click(s('leaveAll'))
  expect(document.body.textContent).toContain(s('leaveAllTitle', 2))
  await answer(t('common.cancel'))
  expect(leaveAllTidy).not.toHaveBeenCalled()
  await click(s('leaveAll'))
  await answer(s('leaveAll'))
  emitter.off('albumsLeft', left)
  expect(leaveAllTidy).toHaveBeenCalledWith('tags')
  expect(left).toHaveBeenCalled()
  expect(wrapper.text()).toContain(s('allTidy'))
})

it('plays what is named from its cover, and what was left as it is', async () => {
  const hear = async (name: string) => {
    await wrapper.find(`[aria-label="${t('library.preview')}: ${name}"]`).trigger('click')
    await flushPromises()
  }
  const song = {
    id: 'so',
    title: 'Song',
    artist: 'Band',
    albumId: 'al',
    album: 'Album',
    path: '',
    duration: 1,
    heardTitle: 'Another',
    heardArtist: 'Else',
  }
  await show(tidySteps({ sound: { open: 1, left: 1, finds: [song] } }))
  for (const said of ['Band', 'Album', 'Another - Else']) expect(wrapper.text()).toContain(said)
  await hear('Song')
  expect(songToHear).toHaveBeenLastCalledWith('so')
  vi.mocked(listTidyLeft).mockResolvedValue([
    { id: 'old', name: 'Old', artist: 'Band', coverArt: '' },
  ])
  await click(t('tools.steps.left', { n: '1' }))
  await hear('Old')
  expect(songToHear).toHaveBeenLastCalledWith('old')
  wrapper.unmount()

  const album = { id: 'al', name: 'Album', artist: 'Band', coverArt: '', lacks: ['genre'] } as never
  await show(tidySteps({ tags: { open: 1, finds: [album] } }))
  await hear('Album')
  expect(albumSongs).toHaveBeenLastCalledWith(['al'])
})

it('shows the songs it does not ask about, with a way to their tags', async () => {
  await show(tidySteps({ sound: { open: 1, versions: 2, finds: [] } }))
  const words = t('tools.steps.sound.versions', { n: '2' }, 2)
  const item = { id: 'v', name: 'Mix', artist: 'Band', coverArt: '', albumId: 'al' }
  vi.mocked(listTidyVersions).mockResolvedValue([item])
  expect(wrapper.text()).not.toContain(t('tools.steps.sound.versionsAbout'))
  await click(words)
  expect(wrapper.text()).toContain(t('tools.steps.sound.versionsAbout'))
  expect(wrapper.text()).toContain('Mix')
  expect(button(s('tags.byHand'))!.attributes('href')).toBe('/albums/al')
  vi.mocked(getTidySteps).mockClear()
  vi.mocked(acceptSound).mockResolvedValue(HEARD)
  await click(s('sound.right'))
  expect(acceptSound).toHaveBeenLastCalledWith(['v'], true)
  expect(getTidySteps).toHaveBeenCalled()
  expect(wrapper.text()).not.toContain('Mix')
})

it('leads to all artists there is something to sort for, and to an open result', async () => {
  const doubled = { id: 'm', name: 'Moby', coverArt: '', albums: 9, single: 1, songs: 80 }
  const finds = [{ ...doubled, doubles: 2, scattered: false }]
  await show(tidySteps({ artists: { open: 5, finds } }))
  expect(button(s('artists.see', 5))!.attributes('href')).toBe('/artists')
  expect(wrapper.text()).toContain(t('tools.sort.artists.twice', { n: '2' }, 2))
  expect(button(t('tagging.bulk.show'))).toBeUndefined()
  useArtistSortStore().run = {
    state: 'ready',
    songs: [{ why: 'moves', state: '', choice: '' }],
  } as unknown as SortRun
  await flushPromises()
  expect(button(t('tagging.bulk.show'))!.attributes('href')).toBe('/sort')
  // Nothing is left to do about it.
  useArtistSortStore().run = {
    state: 'ready',
    songs: [{ why: 'moves', state: 'written', choice: '' }],
  } as unknown as SortRun
  await flushPromises()
  expect(button(t('tagging.bulk.show'))).toBeUndefined()
})

it('sorts any artist found by name', async () => {
  await show(tidySteps({ artists: { open: 1 } }))
  vi.useFakeTimers()
  vi.mocked(findTidyArtists).mockResolvedValue([
    {
      id: 'x',
      name: 'ATB',
      coverArt: '',
      albums: 2,
      single: 1,
      doubles: 0,
      scattered: false,
      songs: 9,
    },
  ])
  await wrapper.find('input').setValue('atb')
  await vi.runOnlyPendingTimersAsync()
  vi.useRealTimers()
  await flushPromises()
  expect(button(s('artists.sort'))!.attributes('href')).toBe('/sort?artist=x&name=ATB')
  // Nothing found it to be a problem.
  expect(button(s('leave'))).toBeUndefined()
})

it('keeps the better file, but asks where an account would lose it', async () => {
  const copy = (id: string, suffix: string, more = {}) => ({
    id,
    suffix,
    title: 'Song',
    artist: 'Band',
    album: 'Album',
    bitrate: 0,
    ...more,
  })
  const group = (id: string, more = {}) =>
    ({
      id,
      kind: 'exact',
      suggested: `${id}a`,
      songs: [copy(`${id}a`, 'flac', more), copy(`${id}b`, 'mp3')],
    }) as DuplicateGroup
  vi.mocked(listDuplicates).mockResolvedValue({
    groups: [group('1'), group('2', { losingIfKept: ['kid'] })],
  } as never)
  vi.mocked(resolveDuplicates).mockResolvedValue({} as never)
  const changed = vi.fn()
  emitter.on('duplicatesChanged', changed)
  await show(tidySteps({ duplicates: { open: 2 } }))
  expect(button(s('duplicates.compare'))!.attributes('href')).toBe('/tools/duplicates')
  await click(t('tools.steps.duplicates.keepFormat', { format: 'FLAC' }))
  emitter.off('duplicatesChanged', changed)
  expect(resolveDuplicates).toHaveBeenCalledExactlyOnceWith('1', '1a', expect.anything())
  expect(changed).toHaveBeenCalled()
})

it('opens the preview of new names for the library', async () => {
  const renamed = vi.fn()
  emitter.on('renameFiles', renamed)
  await show(
    tidySteps({
      names: {
        open: 4,
        libraries: [
          { id: 1, name: 'Music', files: 3, stays: 0, pattern: '{title}' },
          { id: 2, name: 'Kids', files: 1, stays: 0, pattern: '{title}' },
        ],
      },
    }),
  )
  await click(`Kids: ${s('names.see', 1)}`)
  emitter.off('renameFiles', renamed)
  expect(renamed).toHaveBeenCalledWith({ library: 2, name: 'Kids', pattern: '{title}' })
})

it('is one line once all is through, and says so to the library once', async () => {
  vi.mocked(skipTidyStep).mockResolvedValue(
    tidySteps({ artists: { open: 1 }, skipped: ['artists'] }),
  )
  await show(tidySteps({ artists: { open: 1 } }))
  expect(setTidyThrough).not.toHaveBeenCalled()
  await click(s('skip'))
  expect(skipTidyStep).toHaveBeenCalledWith('artists', true)
  expect(setTidyThrough).toHaveBeenCalledOnce()
  expect(wrapper.text()).toContain(s('allTidy'))
  expect(wrapper.find('ol').exists()).toBe(false)
  await click(s('show'))
  expect(wrapper.find('ol').exists()).toBe(true)
})

it('checks new albums with one button, without what is skipped', async () => {
  await show(tidySteps({ through: 1, fresh: 3, sound: { unheard: 30, fresh: 30 } }))
  expect(wrapper.text()).toContain(s('fresh', 3))
  vi.mocked(setTidyThrough).mockResolvedValue(tidySteps({ through: 2, sound: { unheard: 30 } }))
  await click(s('checkFresh', 3))
  expect(startSoundCheck).toHaveBeenCalled()
  expect(startDuplicateSearch).toHaveBeenCalled()
  wrapper.unmount()

  vi.clearAllMocks()
  await show(tidySteps({ through: 1, fresh: 3, skipped: ['sound'] }))
  await click(s('checkFresh', 3))
  expect(startSoundCheck).not.toHaveBeenCalled()
  expect(startDuplicateSearch).toHaveBeenCalled()
})

it('can be put away for the account at any time, and brought back', async () => {
  await show(tidySteps({ tags: { open: 2 } }))
  await click(s('putAway'))
  expect(pushAccountSettings).toHaveBeenLastCalledWith({ tidyStepsAway: true })
  expect(wrapper.find('ol').exists()).toBe(false)
  useTidyStepsStore().reloadForAccount()
  expect(useTidyStepsStore().away).toBe(true)
  await useTidyStepsStore().load()
  await click(s('show'))
  expect(wrapper.find('ol').exists()).toBe(true)
})

it('asks again while files are being compared', async () => {
  vi.useFakeTimers()
  await show(tidySteps({ names: { known: false, counting: true } }))
  expect(getTidySteps).toHaveBeenCalledTimes(1)
  vi.mocked(getTidySteps).mockResolvedValue(tidySteps({ names: { open: 1 } }))
  await vi.advanceTimersByTimeAsync(3_000)
  expect(getTidySteps).toHaveBeenCalledTimes(2)
  await vi.advanceTimersByTimeAsync(9_000)
  expect(getTidySteps).toHaveBeenCalledTimes(2)
  vi.useRealTimers()
})

it('opens the next step on coming back to the page', async () => {
  await show(tidySteps({ tags: { open: 2 } }))
  wrapper.unmount()
  await show(tidySteps({ tags: { open: 2 } }))
  expect(opened()).toContain(s('tags.name'))
})

it('is not through before it is known whether there is a way to listen', async () => {
  vi.mocked(getSoundCheck).mockResolvedValue({ ...HEARD, checked: 0 })
  let answer!: (link: { state: 'linked' }) => void
  vi.mocked(getAcoustId).mockReturnValue(new Promise((resolve) => (answer = resolve)))
  await show(tidySteps({ sound: { unheard: 100 } }))
  expect(wrapper.text()).not.toContain(s('allTidy'))
  answer({ state: 'linked' })
  await flushPromises()
  expect(opened()).toContain(s('sound.name'))
  wrapper.unmount()

  vi.mocked(getAcoustId).mockRejectedValue(new Error('away'))
  await show(tidySteps({ sound: { unheard: 100 } }))
  expect(wrapper.find('ol').exists()).toBe(true)
  expect(setTidyThrough).not.toHaveBeenCalled()
})

it('shows the duplicates of another search though there are as many', async () => {
  const found = (id: string) =>
    vi.mocked(listDuplicates).mockResolvedValue({
      groups: [
        {
          id,
          kind: 'exact',
          suggested: id,
          songs: [{ id, title: id, artist: '', suffix: 'flac', bitrate: 0, album: '' }],
        },
      ],
      scope: { libraries: [], within: false },
    } as never)
  found('Before')
  await show(tidySteps({ duplicates: { open: 1 } }))
  expect(wrapper.text()).toContain('Before')
  found('After')
  vi.mocked(getTidySteps).mockResolvedValue(tidySteps({ duplicates: { open: 1 } }))
  emitter.emit('duplicatesChanged')
  await flushPromises()
  expect(wrapper.text()).toContain('After')
})

it('keeps new albums new when nothing began to check them', async () => {
  await show(tidySteps({ through: 1, fresh: 3, sound: { unheard: 30, fresh: 30 } }))
  vi.mocked(startSoundCheck).mockRejectedValue(new Error('away'))
  await click(s('checkFresh', 3))
  expect(setTidyThrough).not.toHaveBeenCalled()
  vi.mocked(startSoundCheck).mockResolvedValue({ ...HEARD })
  vi.mocked(startDuplicateSearch).mockRejectedValue(new Error('away'))
  await click(s('checkFresh', 3))
  expect(setTidyThrough).not.toHaveBeenCalled()
})

it('counts new albums only to be heard where there is a way to listen', async () => {
  vi.mocked(getSoundCheck).mockResolvedValue({ ...HEARD, checked: 0 })
  vi.mocked(getAcoustId).mockResolvedValue({ state: 'unavailable' })
  await show(tidySteps({ through: 1, fresh: 3, freshTagged: 0, sound: { unheard: 3, fresh: 3 } }))
  expect(wrapper.text()).toContain(s('allTidy'))
})

it('says which files cannot be renamed, and leads to the reasons', async () => {
  const renamed = vi.fn()
  emitter.on('renameFiles', renamed)
  await show(
    tidySteps({
      tags: { open: 1 },
      names: {
        stays: 2,
        libraries: [{ id: 1, name: 'Music', files: 0, stays: 2, pattern: '{title}' }],
      },
    }),
  )
  expect(wrapper.text()).toContain(s('names.doneStays', 2))
  await wrapper.findAll('.tidy-steps__line').at(-1)!.trigger('click')
  await click(s('names.why'))
  emitter.off('renameFiles', renamed)
  expect(renamed).toHaveBeenCalledWith({ library: 1, name: 'Music', pattern: '{title}' })
  wrapper.unmount()

  const missed = [{ name: 'Away', failure: 'unreachable' }]
  await show(tidySteps({ tags: { open: 1 }, names: { stays: 2, lacking: 1, missed } }))
  expect(wrapper.text()).toContain(s('names.lacking', 1))
  expect(wrapper.text()).toContain(s('names.missed'))
})

it('counts the albums there is nothing more to find for beside those that need somebody', async () => {
  await show(tidySteps({ tags: { open: 1, nothingMore: 7 } }))
  expect(wrapper.text()).toMatch(new RegExp(`${s('nothingMore')}\\s*7`))
})

it('lets a search that was stopped be skipped', async () => {
  const bulk = useTagBulkStore()
  bulk.run = bulkRun([], { state: 'stopped' })
  await show(tidySteps({ tags: { open: 2 } }))
  expect(opened()).toContain(s('stopped'))
  expect(opened()).not.toContain(s('tags.running'))
  expect(button(s('skip'))).toBeTruthy()
})
