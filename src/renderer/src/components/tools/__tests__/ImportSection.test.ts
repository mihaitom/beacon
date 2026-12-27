// What waits in the import folder, by what there is to do about it, and
// adding it from there.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import type {
  ImportAlbum,
  ImportFolder,
  ImportTake,
  ImportTaken,
} from '@/services/connect/importing'
import type { OwnLibrary } from '@/services/connect/ownLibrary'
import { useImportingStore } from '@/stores/importing'
import ImportSection from '../ImportSection.vue'

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function album(id: string, change: Partial<ImportAlbum> = {}): ImportAlbum {
  return {
    id,
    revision: `rev-${id}`,
    folder: id,
    name: `Album ${id}`,
    artist: 'Band',
    year: 2001,
    songs: 10,
    size: 1000,
    duration: 100,
    formats: ['FLAC'],
    state: 'ready',
    done: 0,
    total: 0,
    error: '',
    detail: '',
    there: {},
    better: {},
    unreadable: 0,
    untagged: 0,
    matching: 'found',
    match: {
      release: 'r1',
      clear: true,
      incomplete: false,
      doubts: [],
    },
    ...change,
  }
}

let wrapper: VueWrapper
let take: ReturnType<typeof vi.fn>

async function show(change: Partial<ImportFolder> | null, libraries = [1]): Promise<void> {
  const store = useImportingStore()
  store.folder = change && {
    state: 'ok',
    removes: true,
    kept: 0,
    albums: [],
    taken: [],
    ...change,
  }
  store.libraries = libraries.map((id) => ({ id, name: `Library ${id}` })) as OwnLibrary[]
  store.loadLibraries = vi.fn()
  take = vi.fn().mockResolvedValue([])
  store.take = take as unknown as typeof store.take
  wrapper = mount(ImportSection, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n], stubs: { RouterLink: RouterLinkStub } },
  })
  await flushPromises()
}

const button = (text: string) => wrapper.findAll('button').find((b) => b.text() === text)

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

const act = (kind: string, n: number) => button(t(`importing.actions.${kind}`, { n: String(n) }, n))
const tab = (key: string) =>
  wrapper.findAll('.v-chip').find((chip) => chip.text().startsWith(t(`importing.groups.${key}`)))
const sent = () => take.mock.calls[0]![0] as ImportTake[]
const tick = (name: string) =>
  wrapper.find(`input[aria-label="${t('importing.pick', { name })}"]`).setValue(true)

async function agree(yes = true): Promise<void> {
  await flushPromises()
  const label = t(yes ? 'importing.go' : 'common.cancel')
  const found = [...document.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === label,
  )
  found!.click()
  await flushPromises()
}

const unclear = {
  release: '',
  clear: false,
  incomplete: false,
  doubts: [{ kind: 'missing', have: 7, of: 12 }],
}

describe('adding', () => {
  it('adds all new ones at once, each with the tags it should have', async () => {
    await show({
      albums: [
        album('a'),
        album('b', { match: { ...unclear, incomplete: true } as ImportAlbum['match'] }),
        album('c', { there: { 1: 10 } }),
        // Well tagged, but not with the tags from MusicBrainz asked for.
        album('f', { match: null, matching: 'none' }),
        album('d', { match: unclear as ImportAlbum['match'], untagged: 3 }),
        album('e', { matching: 'waiting', match: null }),
      ],
    })
    await act('new', 2)!.trigger('click')
    expect(take).not.toHaveBeenCalled()
    await agree()
    expect(sent().map(({ id, matched, better }) => [id, matched, better])).toEqual([
      ['a', true, false],
      ['b', true, false],
    ])
    expect(sent()[0]).toMatchObject({ revision: 'rev-a', library: 1, files: null, changes: [] })
  })

  it.each([true, false])('tags incomplete albums as the switch says: %s', async (on) => {
    const missing = { ...unclear, incomplete: true } as ImportAlbum['match']
    await show({
      albums: [album('a'), album('b', { match: missing, untagged: 7 }), album('c')],
    })
    await act('new', 3)!.trigger('click')
    await flushPromises()
    const line = (n: number) => t('importing.tagged', { n: String(n) }, n)
    expect(document.body.textContent).not.toContain(line(2))
    if (!on) {
      document.querySelector<HTMLInputElement>('.v-dialog input[type="checkbox"]')!.click()
      await flushPromises()
      expect(document.body.textContent).toContain(line(2))
    }
    await agree()
    expect(sent().map(({ id, matched }) => [id, matched])).toEqual([
      ['a', true],
      ['b', on],
      ['c', true],
    ])
  })

  it('does nothing when that is called off', async () => {
    await show({ albums: [album('a'), album('b')] })
    await act('new', 2)!.trigger('click')
    await agree(false)
    expect(take).not.toHaveBeenCalled()
  })

  it('waits for no match when the tags are kept', async () => {
    await show({ albums: [album('a'), album('e', { matching: 'waiting', match: null })] })
    await button(t('importing.tags.own'))!.trigger('click')
    await act('new', 2)!.trigger('click')
    await agree()
    expect(sent().map(({ matched }) => matched)).toEqual([false, false])
  })

  it('has a look at one MusicBrainz does not know, unless the tags are kept', async () => {
    const unknown = album('a', { matching: 'none', match: null })
    await show({ albums: [unknown, album('b')] })
    await tab('check')!.trigger('click')
    expect(wrapper.text()).toContain(t('importing.matching.none'))
    await tab('new')!.trigger('click')
    await button(t('importing.tags.own'))!.trigger('click')
    expect(tab('check')).toBeUndefined()
    await act('new', 2)!.trigger('click')
    await agree()
    expect(sent().map(({ matched }) => matched)).toEqual([false, false])
  })

  it('names the album it joins with the tags it gets', async () => {
    const joins = (name: string) => t('importing.state.joins', { name })
    await show({
      albums: [
        album('a', {
          into: { 1: { own: { id: 'm', name: 'Mine' }, matched: { id: 't', name: 'Theirs' } } },
        }),
      ],
    })
    expect(wrapper.text()).toContain(joins('Theirs'))
    await button(t('importing.tags.own'))!.trigger('click')
    expect(wrapper.text()).toContain(joins('Mine'))
    expect(wrapper.text()).not.toContain(joins('Theirs'))
  })

  it('opens to the tracks of the album it joins, one at a time', async () => {
    const joins = (id: string) => ({ 1: { own: { id: '', name: '' }, matched: { id, name: 'X' } } })
    await show({
      albums: [
        album('a', { into: joins('x') }),
        album('b', { into: joins('y') }),
        // Just added, and not read by a scan yet.
        album('c', { into: joins('') }),
      ],
    })
    const arrows = wrapper.findAll('[aria-expanded]')
    expect(arrows).toHaveLength(2)
    await arrows[0]!.trigger('click')
    await arrows[1]!.trigger('click')
    const open = wrapper.findAllComponents({ name: 'ImportJoinedTracks' })
    expect(open.map((one) => one.props())).toMatchObject([{ album: 'b', into: 'y', release: 'r1' }])
    await arrows[1]!.trigger('click')
    expect(wrapper.findComponent({ name: 'ImportJoinedTracks' }).exists()).toBe(false)
  })

  it('adds only those ticked', async () => {
    await show({ albums: [album('a'), album('b'), album('c')] })
    await tick('Album b')
    await act('new', 1)!.trigger('click')
    await flushPromises()
    expect(sent().map(({ id }) => id)).toEqual(['b'])
  })

  it('ticks and adds only what the search shows', async () => {
    await show({
      albums: Array.from({ length: 20 }, (_, i) =>
        album(String(i), { artist: i < 3 ? 'Wanted' : 'Band' }),
      ),
    })
    await wrapper.find('input[type="text"]').setValue('wanted')
    await act('new', 3)!.trigger('click')
    await agree()
    expect(sent().map(({ id }) => id)).toEqual(['0', '1', '2'])
  })

  it('adds one that may be only a part as it is, with the tags it has', async () => {
    const akin = [
      { id: 'x', name: 'Other', folder: 'x' },
      { id: 'y', name: 'Third', folder: 'y' },
    ]
    await show({ albums: [album('a', { akin })] })
    expect(act('new', 1)).toBeUndefined()
    expect(tab('together')).toBeTruthy()
    await act('check', 1)!.trigger('click')
    await flushPromises()
    expect(sent()).toMatchObject([{ id: 'a', matched: false }])
  })

  it('adds a joined album as one, and says how many folders it is from', async () => {
    await show({ albums: [album('a', { folders: ['CD1', 'CD2'] })] })
    const songs = t('tagging.match.songCount', { n: '10' }, 10)
    expect(wrapper.text()).toContain(t('importing.fromFolders', { songs, n: '2' }))
    await act('new', 1)!.trigger('click')
    await flushPromises()
    expect(sent()).toMatchObject([{ id: 'a', matched: true }])
  })

  it('replaces worse songs only in their own group', async () => {
    await show({
      albums: [
        album('a', { there: { 1: 4 }, better: { 1: 2 } }),
        album('b', { there: { 1: 10 }, better: { 1: 2 } }),
      ],
    })
    await act('new', 1)!.trigger('click')
    await flushPromises()
    expect(sent()).toMatchObject([{ id: 'a', better: false }])
    take.mockClear()
    await tab('better')!.trigger('click')
    await act('better', 1)!.trigger('click')
    await flushPromises()
    expect(sent()).toMatchObject([{ id: 'b', better: true }])
  })

  it('counts what is there for the library chosen', async () => {
    await show({ albums: [album('a', { there: { 1: 10 } })] }, [1, 2])
    expect(act('new', 1)).toBeUndefined()
    useImportingStore().chooseLibrary(2)
    await flushPromises()
    expect(act('new', 1)).toBeDefined()
  })

  it('says at the album why it was refused', async () => {
    await show({ albums: [album('a')] })
    take.mockResolvedValue([{ id: 'a', error: 'no_space', detail: '' }])
    await act('new', 1)!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain(t('importing.refused.no_space'))
  })

  it('says that nothing could be sent, and lets it be tried again', async () => {
    await show({ albums: [album('a')] })
    take.mockRejectedValue(new Error('gone'))
    await act('new', 1)!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('gone')
    expect(act('new', 1)!.attributes('disabled')).toBeUndefined()
  })

  it('can be stopped while albums wait in line', async () => {
    await show({ albums: [album('a', { state: 'taking' }), album('b', { state: 'queued' })] })
    const stop = vi.fn().mockResolvedValue(undefined)
    useImportingStore().stop = stop
    await button(t('importing.stop'))!.trigger('click')
    expect(stop).toHaveBeenCalled()
  })
})

describe('what is shown', () => {
  it('names the doubts about a match', async () => {
    await show({ albums: [album('a', { match: unclear as ImportAlbum['match'], untagged: 1 })] })
    expect(wrapper.text()).toContain(t('importing.doubt.missing', { have: '7', of: '12' }))
  })

  it.each(['deezer', 'itunes'])('says that only a shop has it (%s)', async (kind) => {
    const match = { ...unclear, doubts: [{ kind, have: 0, of: 0 }] }
    await show({ albums: [album('a', { match: match as ImportAlbum['match'], untagged: 1 })] })
    expect(wrapper.text()).toContain(t(`importing.doubt.${kind}`))
  })

  it('offers nothing for albums that still arrive or are being added', async () => {
    await show({
      albums: [
        album('a', { state: 'arriving' }),
        album('b', { state: 'taking', done: 1, total: 9 }),
      ],
    })
    expect(wrapper.findAllComponents({ name: 'VCheckboxBtn' })).toHaveLength(0)
    expect(button(t('importing.stop'))).toBeUndefined()
    expect(wrapper.findAllComponents(RouterLinkStub)).toHaveLength(0)
  })

  it('says why an album failed, which can be added again', async () => {
    await show({ albums: [album('a', { state: 'failed', error: 'no_space' })] })
    expect(wrapper.text()).toContain(t('importing.refused.no_space'))
    expect(act('failed', 1)).toBeDefined()
  })

  it('leads to an album added once the library has read it', async () => {
    const entry = { name: 'New', artist: '', library: 'Music', songs: 1, left: 0, at: 1 }
    await show({
      taken: [
        { ...entry, id: 'a', albumId: 'al' },
        { ...entry, id: 'b', albumId: '' },
      ] as ImportTaken[],
    })
    const links = wrapper.findAllComponents(RouterLinkStub)
    expect(links.map((link) => link.props('to'))).toEqual([
      { name: 'album-detail', params: { id: 'al' } },
    ])
  })

  it.each(['overlap', 'unreachable'] as const)('says what to do about %s', async (state) => {
    await show({ state })
    expect(wrapper.text()).toContain(t(`importing.${state}.text`))
    expect(wrapper.text()).not.toContain(t('importing.empty.title'))
  })

  it('says that an empty folder is empty', async () => {
    await show({})
    expect(wrapper.text()).toContain(t('importing.empty.title'))
  })
})

describe('how far Beacon is', () => {
  const albums = (done: number, n: number) =>
    t('importing.progress.albums', { done: String(done), n: String(n) }, n)
  const step = () => wrapper.find('.import-section__progress')

  it('says it looks, rather than that the folder is empty', async () => {
    await show({ looking: true })
    expect(step().text()).toContain(t('importing.progress.looking'))
    expect(wrapper.text()).not.toContain(t('importing.empty.title'))
  })

  it('waits for the first albums, but shows no work for one that broke off', async () => {
    await show({ albums: [album('a', { state: 'arriving' })] })
    expect(step().text()).toContain(t('importing.progress.arriving'))
    wrapper.unmount()
    await show({ albums: [album('a', { state: 'arriving' }), album('b')] })
    expect(step().exists()).toBe(false)
    expect(tab('preparing')).toBeTruthy()
  })

  it('counts the albums read, with those that are done to be added', async () => {
    await show({
      read: 30,
      toRead: 1200,
      albums: [
        album('a', { matching: 'waiting' }),
        album('b', { state: 'reading' }),
        album('c', { state: 'reading' }),
        album('d', { state: 'arriving' }),
      ],
    })
    expect(step().text()).toContain(t('importing.progress.step1'))
    expect(step().text()).toContain(albums(1, 3))
    expect(tab('preparing')!.text()).toContain('3')
    expect(tab('new')).toBeTruthy()
  })

  it('counts the albums being added against all that were asked for', async () => {
    const taking = album('a', { state: 'taking', done: 5, total: 10 })
    await show({ albums: [taking, album('b', { state: 'queued' })], through: 2, inLine: 4 })
    const panel = wrapper.find('.import-section__underway')
    expect(panel.text()).toContain(t('importing.addingAlbums', { done: '2', n: '4' }))
    // Two and a half of four.
    expect(panel.findComponent({ name: 'VProgressLinear' }).props('modelValue')).toBe(62.5)
  })

  it('counts the albums looked up, until all are', async () => {
    await show({ albums: [album('a'), album('b', { matching: 'waiting' })] })
    expect(step().text()).toContain(t('importing.progress.step2'))
    expect(step().text()).toContain(albums(1, 2))
    useImportingStore().folder = {
      ...useImportingStore().folder!,
      albums: [album('a'), album('b', { matching: 'unavailable' })],
    }
    await flushPromises()
    expect(step().exists()).toBe(false)
  })
})

describe('listening', () => {
  it('opens the menu of an album that waits, which only plays once it is read', async () => {
    const menu = { open: vi.fn() }
    await show({
      albums: [album('a', { folders: ['one', 'two'] }), album('b', { state: 'reading' })],
    })
    const row = (name: string) =>
      wrapper.findAll('.work-row').find((found) => found.text().includes(name))!
    ;(wrapper.vm.$refs.menu as typeof menu).open = menu.open
    await row('Album a').trigger('contextmenu')
    expect(menu.open.mock.calls[0]![1]).toMatchObject({
      path: 'one\ntwo',
      load: expect.any(Function),
      to: { name: 'import-album', params: { id: 'a' } },
    })
    await tab('preparing')!.trigger('click')
    await row('Album b').trigger('contextmenu')
    expect(menu.open.mock.calls[1]![1]).toMatchObject({ load: undefined, to: undefined })
  })
})

describe('albums that may be one', () => {
  const of = (...ids: string[]) => ids.map((id) => ({ id, name: `Album ${id}`, folder: id }))
  const pair = (a: string, b: string, change: Partial<ImportAlbum> = {}) => [
    album(a, { akin: of(b), ...change }),
    album(b, { akin: of(a) }),
  ]
  const rows = () =>
    wrapper.findAllComponents({ name: 'ImportAlbumRow' }).map((row) => row.props('album').id)
  const compares = () =>
    wrapper.findAll('button').filter((b) => b.text() === t('importing.parts.compare'))

  it('stand together, whatever lies between them', async () => {
    const [a, b] = pair('a', 'b')
    const [x, y] = pair('x', 'y')
    await show({ albums: [a!, x!, album('n'), y!, b!] })
    await tab('together')!.trigger('click')
    expect(rows()).toEqual(['a', 'b', 'x', 'y'])
    expect(compares()).toHaveLength(2)
  })

  it('bring along one the library has already, which is not added again', async () => {
    await show({ albums: pair('a', 'b', { there: { 1: 10 } }) })
    expect(rows()).toEqual(['a', 'b'])
    await act('check', 1)!.trigger('click')
    await flushPromises()
    expect(sent().map(({ id }) => id)).toEqual(['b'])
  })

  it('are found together by the name of either', async () => {
    const many = Array.from({ length: 7 }, (_, i) => pair(`p${i}`, `q${i}`)).flat()
    await show({ albums: many })
    await wrapper.find(`input[aria-label="${t('importing.search')}"]`).setValue('Album q3')
    await flushPromises()
    expect(rows()).toEqual(['p3', 'q3'])
  })
})
