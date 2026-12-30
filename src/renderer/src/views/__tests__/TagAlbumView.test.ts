// An album's tags from the first look to the save: typed or matched,
// reviewed, asked about, and nothing lost or written unasked.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import {
  createMemoryHistory,
  createRouter,
  createWebHashHistory,
  RouterView,
  type Router,
} from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  albumGap,
  fetchReleaseCover,
  loadRelease,
  matchReleases,
  previewTags,
  readTags,
  type ReleaseCandidate,
  type ReleaseMatch,
  type TagChange,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import { saveBlob } from '@/services/download'
import { leaveTidy } from '@/services/connect/tidySteps'
import { getBulkRelease, type BulkRelease } from '@/services/connect/tagBulk'
import { useTagBulkStore } from '@/stores/tagBulk'
import { emitter } from '@/emitter'
import { assignSongs, NotWritten } from '@/services/library/songAssigning'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { useTaggingStore } from '@/stores/tagging'
import appRouter from '@/router'
import { useAuthStore } from '@/stores/auth'
import ListenButton from '@/components/tagging/ListenButton.vue'
import TagAlbumForm from '@/components/tagging/TagAlbumForm.vue'
import TagCompare from '@/components/tagging/TagCompare.vue'
import TagMatchSearch from '@/components/tagging/TagMatchSearch.vue'
import TagReview from '@/components/tagging/TagReview.vue'
import TagWhatChanges from '@/components/tagging/TagWhatChanges.vue'
import TagAlbumView from '../TagAlbumView.vue'

vi.mock('@/services/download', () => ({ saveBlob: vi.fn() }))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  getOwnLibrarySettings: vi.fn().mockResolvedValue({}),
  listLibraries: vi.fn().mockResolvedValue([]),
}))
vi.mock('@/services/library/songAssigning', async (importActual) => ({
  ...(await importActual<typeof import('@/services/library/songAssigning')>()),
  assignSongs: vi.fn(),
}))
vi.mock('@/services/connect/tagBulk', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagBulk')>()),
  getBulkRelease: vi.fn(),
}))
vi.mock('@/services/connect/tidySteps', () => ({ leaveTidy: vi.fn().mockResolvedValue({}) }))
vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  readTags: vi.fn(),
  listTagChanges: vi.fn().mockResolvedValue({ changes: [] }),
  albumGap: vi.fn(),
  previewTags: vi.fn(),
  loadRelease: vi.fn(),
  fetchReleaseCover: vi.fn(),
  fetchEditionCover: vi.fn().mockResolvedValue(''),
  matchReleases: vi.fn().mockResolvedValue([]),
  fitRelease: vi.fn(),
  getAcoustId: vi.fn().mockResolvedValue({ state: 'unavailable' }),
}))

const vuetify = createVuetify({ components, directives })
const t = i18n.global.t

function file(id: string, fields: TagFields, change: Partial<TagFile> = {}): TagFile {
  return {
    id,
    albumId: 'al',
    path: `A/${id}.flac`,
    library: 'Music',
    libraryId: 1,
    revision: `rev-${id}`,
    duration: 200,
    fields: { album: ['Album'], ...fields },
    hasCover: true,
    locked: '',
    ...change,
  }
}

function match(change: Partial<ReleaseMatch> = {}): ReleaseMatch {
  return {
    release: { id: 'r1', releaseGroup: 'g1', title: 'Album', artist: 'Band', hasCover: false },
    tracks: [
      { id: 't1', disc: 1, position: 1, number: '1', title: 'One', length: 200 },
      { id: 't2', disc: 1, position: 2, number: '2', title: 'Two', length: 200 },
    ],
    pairs: {
      a: { track: 't1', confidence: 'high', notes: [], fit: 'fits' },
      b: { track: 't2', confidence: 'check', notes: ['length'], fit: 'length' },
    },
    fields: {
      a: { title: ['One'], genre: ['Rock'] },
      b: { title: ['Two'], genre: ['Rock'] },
    },
    ...change,
  } as unknown as ReleaseMatch
}

const soundOf = (recording: string) => ({
  a: { id: 'x', sure: true, songs: [{ id: recording, title: '', artists: [] }] },
})

const DONE = { id: 'c', state: 'done' } as TagChange
let wrapper: VueWrapper
let save: ReturnType<typeof vi.fn>

let router: Router

async function open(album = 'al'): Promise<void> {
  await router.push({ name: 'tag-album', params: { id: album } })
  await flushPromises()
}

/** Leaving is only over once nothing is asked any more. */
async function leave(): Promise<void> {
  void router.push('/')
  await flushPromises()
}

/** The last one: a question lies over the dialog. */
function button(text: string): HTMLButtonElement | undefined {
  return [...document.querySelectorAll<HTMLButtonElement>('button')]
    .filter((b) => b.textContent?.trim() === text)
    .at(-1)
}

async function click(text: string): Promise<void> {
  const found = button(text)
  if (!found) throw new Error(`no button "${text}"`)
  found.click()
  await flushPromises()
}

async function type(name: string, value: string): Promise<void> {
  const input = document.querySelector<HTMLInputElement>(`input[aria-label="${name}"]`)!
  input.value = value
  input.dispatchEvent(new Event('input'))
  await flushPromises()
}

const typeTitle = (value: string) => type(`${t('tagging.fields.title')}: a.flac`, value)

async function byHand(): Promise<void> {
  await open()
  await click(t('tagging.byHand'))
}

async function pick(): Promise<void> {
  wrapper
    .findComponent(TagMatchSearch)
    .vm.$emit('pick', { id: 'r1' } as ReleaseCandidate, soundOf('rec'))
  await flushPromises()
}

const review = () => wrapper.findComponent(TagReview)
const compare = () => wrapper.findComponent(TagCompare)
const rows = () => compare().findAll('[data-list-row]')
const whatChanges = () => wrapper.findComponent(TagWhatChanges)
/** The fields are folded beside an edition. */
const unfold = () => whatChanges().find('button[aria-expanded]').trigger('click')
const isOpen = () => router.currentRoute.value.name === 'tag-album'
const sent = () => save.mock.calls[0]![0]

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(readTags)
    .mockReset()
    .mockResolvedValue([file('a', { title: ['1'], genre: ['Pop'] }), file('b', { title: ['2'] })])
  vi.mocked(previewTags).mockReset().mockResolvedValue({ files: 1, warnings: [], fitted: [] })
  vi.mocked(loadRelease).mockReset().mockResolvedValue(match())
  vi.mocked(fetchReleaseCover).mockReset().mockResolvedValue(null)
  vi.mocked(albumGap).mockReset().mockResolvedValue(undefined)
  vi.mocked(leaveTidy).mockClear()
  save = vi.fn().mockResolvedValue(DONE)
  useTaggingStore().save = save as never
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  const blank = { template: '<div />' }
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: blank },
      // As the app has them: a name it does not know leads nowhere.
      ...appRouter
        .getRoutes()
        .filter(({ name }) => ['album-detail', 'tag-album', 'tag-songs'].includes(String(name)))
        .map(({ path, name }) => ({
          path,
          name,
          component: name === 'tag-album' ? TagAlbumView : blank,
        })),
    ],
  })
  wrapper = mount(RouterView, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n, router], stubs: { CoverArt: true } },
  })
})

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

describe('typing', () => {
  it('says that it is searching, and asks for a pick only once that brought nothing', async () => {
    let answer: (found: ReleaseCandidate[]) => void = () => {}
    vi.mocked(matchReleases).mockReturnValueOnce(new Promise((resolve) => (answer = resolve)))
    await open()
    const main = () => wrapper.find('.tag-bench__main').text()
    expect(main()).toContain(t('tagging.match.searching'))
    expect(main()).not.toContain(t('tagging.pickTitle'))
    answer([])
    await flushPromises()
    expect(main()).toContain(t('tagging.pickTitle'))
  })

  it('writes what was typed, after a look at it', async () => {
    await byHand()
    expect(button(t('tagging.review'))!.disabled).toBe(true)
    await typeTitle('New')
    await click(t('tagging.review'))
    expect(save).not.toHaveBeenCalled()
    await click(t('common.save'))
    expect(sent()).toMatchObject({
      name: 'Album',
      changes: [{ id: 'a', revision: 'rev-a', fields: { title: ['New'] } }],
    })
    // The page says how it went, and leads on without a question.
    expect(document.body.textContent).toContain(t('tagging.savedHint'))
    await click(t('tagging.openAlbum'))
    expect(router.currentRoute.value.path).toBe('/albums/al')
  })

  it('leads on to the album the songs are in after the save', async () => {
    await byHand()
    await typeTitle('New')
    await click(t('tagging.review'))
    vi.mocked(readTags).mockResolvedValue([file('a', {}, { albumId: 'merged' })])
    await click(t('common.save'))
    expect(readTags).toHaveBeenCalledWith({ songs: ['a'] })
    await click(t('tagging.openAlbum'))
    expect(router.currentRoute.value.path).toBe('/albums/merged')
  })

  it('leaves the page with back once it is saved, not to what was typed', async () => {
    await router.push('/')
    window.history.replaceState({ back: '/tools?lacks=year' }, '')
    await byHand()
    await typeTitle('New')
    await click(t('tagging.review'))
    await click(t('common.save'))
    await click(t('nav.back'))
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/'))
    window.history.replaceState(null, '')
  })

  it('does not go on with a number that is none', async () => {
    await byHand()
    await type(`${t('tagging.fields.track')}: a.flac`, 'x')
    expect(button(t('tagging.review'))!.disabled).toBe(true)
  })

  it('asks before typed values are thrown away', async () => {
    await byHand()
    await typeTitle('New')
    await leave()
    await click(t('tagging.discard.cancel'))
    expect(isOpen()).toBe(true)
    await leave()
    await click(t('tagging.discard.confirm'))
    expect(isOpen()).toBe(false)
  })

  it('is left unasked when nothing was typed, and for the login whatever was', async () => {
    router.addRoute({ path: '/login', name: 'login', component: { template: '<div />' } })
    await byHand()
    await leave()
    expect(isOpen()).toBe(false)
    await byHand()
    await typeTitle('New')
    void router.push('/login')
    await flushPromises()
    expect(isOpen()).toBe(false)
  })

  it('starts from nothing with the next album', async () => {
    await byHand()
    await typeTitle('New')
    void router.push('/tools/albums/other')
    await flushPromises()
    await click(t('tagging.discard.confirm'))
    expect(readTags).toHaveBeenLastCalledWith({ albums: ['other'] })
    await click(t('tagging.byHand'))
    expect(wrapper.findComponent(TagAlbumForm).props('songs')).toEqual({})
  })

  it('searches anew only when something else was typed', async () => {
    await byHand()
    const search = wrapper.findComponent(TagMatchSearch).vm
    await click(t('tagging.match.title'))
    expect(wrapper.findComponent(TagMatchSearch).vm).toBe(search)
    await click(t('tagging.byHand'))
    await typeTitle('New')
    await click(t('tagging.match.title'))
    expect(wrapper.findComponent(TagMatchSearch).props('files')[0]!.title).toBe('New')
  })

  it('says why the files could not be read', async () => {
    vi.mocked(readTags).mockRejectedValue(new ConnectApiError('x', { detail: 'not_admin' }))
    await open()
    expect(document.body.textContent).toContain(t('tagging.refused.not_admin'))
  })
})

describe('matching', () => {
  it('reviews every old value against the new and saves them', async () => {
    await open()
    await pick()
    expect(loadRelease).toHaveBeenCalledWith(
      expect.objectContaining({ release: 'r1', sounds: soundOf('rec') }),
    )
    await click(t('common.save'))
    expect(sent().changes).toEqual([
      {
        id: 'a',
        revision: 'rev-a',
        fields: { title: ['One'], genre: ['Rock'] },
        loose: ['title', 'genre'],
      },
      {
        id: 'b',
        revision: 'rev-b',
        fields: { title: ['Two'], genre: ['Rock'] },
        loose: ['title', 'genre'],
      },
    ])
  })

  it('names the number of tracks as such, not as the number of one', async () => {
    const tracktotal = ['2']
    vi.mocked(loadRelease).mockResolvedValue(
      match({ fields: { a: { tracktotal }, b: { tracktotal } } }),
    )
    await open()
    await pick()
    await unfold()
    expect(whatChanges().find('label').text()).toContain(t('tagging.fields.tracktotal'))
  })

  it('leaves an unticked field alone, whose line stays to be ticked again', async () => {
    await open()
    await pick()
    await unfold()
    const boxes = () => whatChanges().findAll('input[type="checkbox"]')
    const before = boxes().length
    const genre = whatChanges()
      .findAll('label')
      .find((l) => l.text().includes(t('tagging.fields.genre')))!
    await genre.find('input').setValue(false)
    expect(boxes()).toHaveLength(before)
    await click(t('common.save'))
    expect(sent().changes.map((c: { fields: TagFields }) => c.fields)).toEqual([
      { title: ['One'] },
      { title: ['Two'] },
    ])
  })

  it('pairs anew around a track chosen by hand', async () => {
    await open()
    await pick()
    const swapped = match({
      pairs: { b: { track: 't1', confidence: 'high', notes: [] } } as never,
      fields: { b: { title: ['One'] } },
    })
    vi.mocked(loadRelease).mockResolvedValue(swapped)
    await rows()[1]!.trigger('click')
    const label = `${t('tagging.pair.other')}: 2`
    await compare().find(`button[aria-label="${label}"]`).trigger('click')
    await flushPromises()
    const tracks = [...document.querySelectorAll<HTMLElement>('[role="listbox"] .v-list-item')]
    tracks.find((item) => item.textContent!.includes('One'))!.click()
    await flushPromises()
    expect(loadRelease).toHaveBeenLastCalledWith(expect.objectContaining({ chosen: { b: 't1' } }))
    await click(t('common.save'))
    expect(sent().changes).toEqual([
      { id: 'b', revision: 'rev-b', fields: { title: ['One'] }, loose: ['title'] },
    ])
  })

  it('offers to match song by song what does not fit, and only that', async () => {
    const offered = () =>
      [...document.querySelectorAll('a')].some((a) =>
        a.textContent!.includes(t('tagging.single.title')),
      )
    await open()
    await pick()
    expect(offered()).toBe(true)
    const found = match()
    found.pairs.b!.fit = 'fits'
    vi.mocked(loadRelease).mockResolvedValue(found)
    wrapper.findComponent(TagMatchSearch).vm.$emit('heard', soundOf('other'))
    await flushPromises()
    expect(offered()).toBe(false)
  })

  it('keeps the other editions beside the open one', async () => {
    await open()
    await pick()
    expect(wrapper.findComponent(TagMatchSearch).isVisible()).toBe(true)
  })

  it('writes nothing into a song heard to be another one, until it is ticked', async () => {
    const found = match()
    found.pairs.b!.fit = 'other'
    vi.mocked(loadRelease).mockResolvedValue(found)
    await open()
    await pick()
    const ticks = () => compare().findAll<HTMLInputElement>('input[type="checkbox"]')
    expect(ticks().map((tick) => tick.element.checked)).toEqual([true, false])
    await ticks()[1]!.setValue(true)
    // Listening says nothing new about it, and leaves the tick alone.
    wrapper.findComponent(TagMatchSearch).vm.$emit('heard', soundOf('other'))
    await flushPromises()
    await click(t('common.save'))
    expect(sent().changes.map(({ id }: { id: string }) => id)).toEqual(['a', 'b'])
  })

  it('leads on to the songs the edition has no track for, but not to second files', async () => {
    const none = { track: null, confidence: 'none' as const, notes: [] }
    const files = ['a', 'b', 'c'].map((id) => file(id, {}))
    vi.mocked(readTags).mockResolvedValue(files)
    const pairs = {
      a: match().pairs.a!,
      b: { ...none, fit: 'none' as const },
      c: { ...none, fit: 'double' as const },
    }
    vi.mocked(loadRelease).mockResolvedValue(match({ pairs, fields: { a: { title: ['One'] } } }))
    await open()
    await pick()
    await click(t('common.save'))
    const rest = wrapper
      .findAll('a')
      .find((a) => a.text() === t('tagging.single.rest', { n: 1 }, 1))
    expect(rest?.attributes('href')).toBe('/tools/albums/al/songs?song=b')
  })

  it('leads on to the songs left out once the others are saved, and only to them', async () => {
    const links = () => wrapper.findAll('a').map((a) => [a.text(), a.attributes('href')])
    const rest = t('tagging.single.rest', { n: 1 }, 1)
    const pairs = { ...match().pairs, b: { ...match().pairs.b!, fit: 'other' as const } }
    vi.mocked(loadRelease).mockResolvedValue(match({ pairs }))
    await open()
    await pick()
    expect(links().map(([text]) => text)).not.toContain(rest)
    vi.mocked(readTags).mockResolvedValue([file('a', {}, { albumId: 'new' })])
    await click(t('common.save'))
    expect(links()).toContainEqual([rest, '/tools/albums/new/songs?song=b'])
    // The one for all of them, beside the edition, could not be clicked now.
    expect(links().map(([text]) => text)).not.toContain(t('tagging.single.title'))
  })

  it('has nothing left to lead to when every song was saved', async () => {
    await open()
    await pick()
    await click(t('common.save'))
    expect(wrapper.html()).not.toContain('songs?song=')
  })

  it('writes into a song once somebody says which track it is', async () => {
    const found = match()
    found.pairs.b!.fit = 'other'
    vi.mocked(loadRelease).mockResolvedValue(found)
    await open()
    await pick()
    compare().vm.$emit('pair', 'b', 't2')
    await flushPromises()
    await click(t('common.save'))
    expect(sent().changes.map(({ id }: { id: string }) => id)).toEqual(['a', 'b'])
  })

  it('keeps a pair made by hand while the songs are being listened to', async () => {
    await open()
    await pick()
    // Each answer pairs as it was asked, and comes when it is let through.
    const answers: (() => void)[] = []
    vi.mocked(loadRelease).mockImplementation(
      ({ chosen }) =>
        new Promise((resolve) => {
          const found = match()
          for (const [id, track] of Object.entries(chosen ?? {})) found.pairs[id]!.track = track
          answers.push(() => resolve(found))
        }),
    )
    const heard = () =>
      wrapper.findComponent(TagMatchSearch).vm.$emit('heard', soundOf(`rec${answers.length}`))
    const paired = () => (compare().props('match') as ReleaseMatch).pairs.b!.track
    const settle = async () => {
      await flushPromises()
      for (const answer of answers.splice(0).reverse()) answer()
      await flushPromises()
    }
    heard()
    await flushPromises()
    compare().vm.$emit('pair', 'b', 't1')
    await settle()
    expect(paired()).toBe('t1')

    compare().vm.$emit('pair', 'b', 't2')
    await flushPromises()
    heard()
    await settle()
    await settle()
    expect(paired()).toBe('t2')
  })

  it('takes out what is only then heard to be another song, whatever was ticked', async () => {
    await open()
    await pick()
    const ticks = () => compare().findAll<HTMLInputElement>('input[type="checkbox"]')
    await ticks()[0]!.setValue(false)
    const found = match()
    found.pairs.b!.fit = 'other'
    vi.mocked(loadRelease).mockResolvedValue(found)
    wrapper.findComponent(TagMatchSearch).vm.$emit('heard', soundOf('other'))
    await flushPromises()
    expect(ticks().map((tick) => tick.element.checked)).toEqual([false, false])
    // All of them can still be typed by hand.
    await click(t('tagging.byHand'))
    await type(`${t('tagging.fields.title')}: b.flac`, 'Typed')
    await click(t('tagging.review'))
    await click(t('common.save'))
    expect(sent().changes).toMatchObject([{ id: 'b', fields: { title: ['Typed'] } }])
  })

  it('leaves the match out of what is typed by hand, and keeps it for coming back', async () => {
    await open()
    await pick()
    await click(t('tagging.byHand'))
    await typeTitle('Typed')
    await click(t('tagging.review'))
    await click(t('common.save'))
    expect(sent().changes).toEqual([
      { id: 'a', revision: 'rev-a', fields: { title: ['Typed'] }, loose: [] },
    ])
  })

  it('finds the match as it was left when nothing was typed', async () => {
    await open()
    await pick()
    await click(t('tagging.byHand'))
    expect(compare().exists()).toBe(false)
    await click(t('nav.back'))
    expect(compare().props('match')).toEqual(match())
  })

  it('ignores a release that answers after another album was opened', async () => {
    let answer!: (found: ReleaseMatch) => void
    vi.mocked(loadRelease).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    await open()
    await pick()
    await open('other')
    answer(match())
    await flushPromises()
    expect(compare().exists()).toBe(false)
  })
})

describe('an album the edition adds nothing to', () => {
  const gap = (open: boolean) => ({
    id: 'al',
    name: 'Album',
    artist: 'Band',
    coverArt: '',
    lacks: ['cover' as const],
    open,
  })
  const says = () => t('tagging.stillLacks', { what: t('tools.overview.lacks.cover') })

  beforeEach(() => {
    vi.mocked(loadRelease).mockResolvedValue(match({ fields: { a: {}, b: {} } }))
  })

  it('says what it still lacks, and can be left as it is', async () => {
    vi.mocked(albumGap).mockResolvedValue(gap(true))
    await open()
    await pick()
    expect(document.body.textContent).toContain(says())
    expect(button(t('common.save'))).toBeUndefined()
    await click(t('tools.steps.leave'))
    expect(leaveTidy).toHaveBeenCalledWith('tags', 'al', true)
    expect(isOpen()).toBe(false)
  })

  it('stays open when that did not work', async () => {
    vi.mocked(albumGap).mockResolvedValue(gap(true))
    vi.mocked(leaveTidy).mockRejectedValueOnce(new Error('away'))
    await open()
    await pick()
    expect(wrapper.find('.tag-bench__content > .text-error').exists()).toBe(false)
    await click(t('tools.steps.leave'))
    expect(isOpen()).toBe(true)
    expect(wrapper.find('.tag-bench__content > .text-error').exists()).toBe(true)
  })

  it('has nothing to decide once it was left or searched for', async () => {
    vi.mocked(albumGap).mockResolvedValue(gap(false))
    await open()
    await pick()
    expect(document.body.textContent).toContain(says())
    expect(button(t('tools.steps.leave'))).toBeUndefined()
  })

  it('is saved as ever where there is something to write', async () => {
    vi.mocked(loadRelease).mockResolvedValue(match())
    vi.mocked(albumGap).mockResolvedValue(gap(true))
    await open()
    await pick()
    expect(document.body.textContent).toContain(says())
    expect(button(t('tools.steps.leave'))).toBeUndefined()
    expect(button(t('common.save'))!.disabled).toBe(false)
  })
})

describe('a song that is not to stay', () => {
  const shown = () =>
    compare()
      .props('files')
      .map(({ id }: TagFile) => id)

  beforeEach(async () => {
    vi.mocked(assignSongs)
      .mockReset()
      .mockResolvedValue({ written: ['a'], dropped: [], failed: {} })
    await open()
    await pick()
    vi.mocked(loadRelease).mockClear()
  })

  it('goes to the trash, and its track is free for another', async () => {
    const asked = vi.fn()
    emitter.on('deleteSongs', asked)
    await click(t('tagging.single.toTrash'))
    emitter.off('deleteSongs', asked)
    expect(asked).toHaveBeenCalledWith({ songs: ['a'], name: '1' })
    // It is there until it is deleted.
    expect(shown()).toEqual(['a', 'b'])
    emitter.emit('songsDeleted', { songs: ['a'], albums: [] })
    await flushPromises()
    expect(shown()).toEqual(['b'])
    const { files } = vi.mocked(loadRelease).mock.calls[0]![0]
    expect(files.map(({ id }) => id)).toEqual(['b'])
  })

  it('loses its tags only after a question, and is none of the album then', async () => {
    // The question has a button of the same name.
    const clear = () =>
      compare()
        .findAll('button')
        .find((b) => b.text() === t('tagging.single.toClear'))!
        .trigger('click')
    await clear()
    await click(t('common.cancel'))
    expect(assignSongs).not.toHaveBeenCalled()
    await clear()
    await flushPromises()
    await click(t('tagging.single.toClear'))
    expect(vi.mocked(assignSongs).mock.calls[0]![0]).toMatchObject({
      files: [{ id: 'a' }],
      choices: { a: { kind: 'clear' } },
    })
    expect(shown()).toEqual(['b'])
  })

  it('stays where its tags could not be removed', async () => {
    vi.mocked(assignSongs).mockResolvedValue({
      written: [],
      dropped: [],
      failed: { a: new NotWritten('', '') },
    })
    await click(t('tagging.single.toClear'))
    await click(t('tagging.single.toClear'))
    expect(shown()).toEqual(['a', 'b'])
    expect(wrapper.text()).toContain(t('tagging.lostTrack'))
  })

  it('says so once none is left', async () => {
    emitter.emit('songsDeleted', { songs: ['a', 'b'], albums: [] })
    await flushPromises()
    expect(wrapper.text()).toContain(t('tagging.single.empty'))
  })
})

describe('the cover', () => {
  it('does not go to a song that is none of the edition', async () => {
    const found = match({ fields: { a: { title: ['One'] }, b: {} } })
    Object.assign(found.pairs.b!, { track: null, fit: 'none' })
    vi.mocked(loadRelease).mockResolvedValue(found)
    await open()
    await pick()
    await click(t('common.save'))
    expect(sent()).toMatchObject({ cover: 'cov', coverMode: 'replace' })
    expect(sent().changes.map(({ id }: { id: string }) => id)).toEqual(['a'])
  })

  const COVER = { id: 'cov', thumbnail: 'data:image/jpeg;base64,x', source: 'archive' as const }

  beforeEach(() => {
    const found = match({ fields: {} })
    found.release.hasCover = true
    vi.mocked(loadRelease).mockResolvedValue(found)
    vi.mocked(fetchReleaseCover).mockResolvedValue(COVER)
  })

  it('replaces the old ones, and is reason enough to save', async () => {
    await open()
    await pick()
    await click(t('common.save'))
    expect(sent()).toMatchObject({ cover: 'cov', coverMode: 'replace' })
  })

  it('fills only what is missing when told to', async () => {
    vi.mocked(readTags).mockResolvedValue([file('a', {}), file('b', {}, { hasCover: false })])
    await open()
    await pick()
    await click(t('tagging.cover.missing'))
    await click(t('common.save'))
    expect(sent()).toMatchObject({ cover: 'cov', coverMode: 'missing' })
  })

  it("is asked for where the archive has none, and a shop's is said to be one", async () => {
    vi.mocked(loadRelease).mockResolvedValue(match())
    vi.mocked(fetchReleaseCover).mockResolvedValue({ ...COVER, source: 'itunes' })
    await open()
    await pick()
    expect(whatChanges().text()).toContain('iTunes Store')
    expect(whatChanges().text()).toContain(t('tagging.cover.otherEdition'))
  })

  it("carries no such doubt when it is the release's own", async () => {
    await open()
    await pick()
    expect(whatChanges().text()).toContain('Cover Art Archive')
    expect(whatChanges().text()).not.toContain(t('tagging.cover.otherEdition'))
  })

  it('stays as it was chosen when another edition is opened', async () => {
    await open()
    await pick()
    await click(t('tagging.cover.leave'))
    wrapper.findComponent(TagMatchSearch).vm.$emit('pick', { id: 'r2' } as ReleaseCandidate, {})
    await flushPromises()
    expect(whatChanges().props('coverMode')).toBe('leave')
  })

  it('does not stand in the way when it cannot be had', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const found = match()
    found.release.hasCover = true
    vi.mocked(loadRelease).mockResolvedValue(found)
    vi.mocked(fetchReleaseCover).mockRejectedValue(new Error('away'))
    await open()
    await pick()
    await click(t('common.save'))
    expect(sent()).toMatchObject({ cover: '' })
  })
})

describe('saving', () => {
  async function toReview(): Promise<void> {
    await byHand()
    await typeTitle('New')
    await click(t('tagging.review'))
  }

  it('asks before albums are regrouped, and only then writes', async () => {
    vi.mocked(previewTags).mockResolvedValue({
      warnings: [{ kind: 'split', album: 'Album', songs: 1 }],
      fitted: [],
    } as never)
    await toReview()
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.warning.split', { album: 'Album' }))
    // The one that was not typed in is what is left behind.
    expect(document.body.textContent).toContain(t('tagging.warning.staying', { songs: '2' }))
    await click(t('common.cancel'))
    expect(save).not.toHaveBeenCalled()
    expect(isOpen()).toBe(true)

    await click(t('common.save'))
    await click(t('tagging.warning.confirm'))
    expect(sent().confirm).toEqual(['split'])
  })

  it('says beforehand what the files cannot hold', async () => {
    vi.mocked(previewTags).mockResolvedValue({
      files: 1,
      warnings: [],
      fitted: [
        { song: 'a', field: 'genre', values: ['Rock'] },
        { song: 'b', field: 'genre', values: ['Rock'] },
        { song: 'a', field: 'albumversion', values: null },
      ],
    })
    await toReview()
    await click(t('common.save'))
    const text = document.body.textContent
    expect(text).toContain(t('tagging.warning.shortened', { fields: t('tagging.fields.genre') }))
    expect(text).toContain(
      t('tagging.warning.dropped', { fields: t('tagging.fields.albumversion') }),
    )
    expect(save).not.toHaveBeenCalled()
    await click(t('tagging.warning.confirm'))
    expect(save).toHaveBeenCalledOnce()
  })

  it('offers to write a hardlinked folder image once it is refused for that', async () => {
    save.mockRejectedValueOnce(new ConnectApiError('x', { detail: 'hardlinked' }))
    await toReview()
    expect(document.body.textContent).not.toContain(t('tagging.hardlinksHint'))
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.hardlinksHint'))
  })

  it('asks once more when the library finds more to ask', async () => {
    save.mockRejectedValueOnce(new ConnectApiError('x', { detail: 'confirm' }))
    vi.mocked(previewTags)
      .mockResolvedValueOnce({ files: 1, warnings: [], fitted: [] })
      .mockResolvedValueOnce({
        warnings: [{ kind: 'merge', album: 'Album' }],
        fitted: [],
        files: 1,
      })
    await toReview()
    await click(t('common.save'))
    await click(t('tagging.warning.confirm'))
    expect(save).toHaveBeenCalledTimes(2)
    expect(save.mock.calls[1]![0].confirm).toEqual(['merge'])
  })

  it('has a changed file read again and keeps what was typed', async () => {
    save.mockRejectedValueOnce(new ConnectApiError('x', { detail: 'changed' }))
    await toReview()
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.refused.changed'))
    expect(button(t('common.save'))!.disabled).toBe(true)
    vi.mocked(readTags).mockResolvedValue([
      file('a', { title: ['1'] }, { revision: 'rev-2' }),
      file('b', { title: ['2'] }),
    ])
    await click(t('tagging.readAgain'))
    await click(t('common.save'))
    expect(save.mock.calls[1]![0].changes).toEqual([
      { id: 'a', revision: 'rev-2', fields: { title: ['New'] }, loose: [] },
    ])
  })

  it('stays open when nothing was written', async () => {
    save.mockResolvedValue({ id: 'c', state: 'failed' })
    await toReview()
    await click(t('common.save'))
    expect(isOpen()).toBe(true)
    expect(document.body.textContent).toContain(t('tagging.nothingWritten'))
  })

  it('says how far a save got that only half worked', async () => {
    save.mockResolvedValue({ id: 'c', state: 'partial', done: 1 })
    await toReview()
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.filesWritten', { n: 1 }, 1))
    expect(review().props('written')).toEqual([])
  })

  it('has the files read again when the save was lost sight of', async () => {
    save.mockResolvedValue(null)
    await toReview()
    await click(t('common.save'))
    expect(button(t('common.save'))!.disabled).toBe(true)
    expect(button(t('tagging.readAgain'))).toBeDefined()
  })

  it('can be left meanwhile, and says nothing about what was opened since', async () => {
    let end!: (change: TagChange) => void
    save.mockReturnValue(new Promise((resolve) => (end = resolve)))
    await toReview()
    await click(t('common.save'))
    await leave()
    expect(isOpen()).toBe(false)
    await open('other')
    end(DONE)
    await flushPromises()
    expect(document.body.textContent).not.toContain(t('tagging.savedHint'))
  })

  it('starts nothing once it was left while still checking', async () => {
    let checked!: (answer: { files: number; warnings: []; fitted: [] }) => void
    vi.mocked(previewTags).mockReturnValue(new Promise((resolve) => (checked = resolve)) as never)
    await toReview()
    await click(t('common.save'))
    await leave()
    await click(t('tagging.discard.confirm'))
    checked({ files: 1, warnings: [], fitted: [] })
    await flushPromises()
    expect(save).not.toHaveBeenCalled()
  })
})

describe('what is shown is what gets written', () => {
  it('is closed from the press on Save on, until it is called off', async () => {
    let checked!: (answer: object) => void
    vi.mocked(previewTags).mockReturnValue(new Promise((resolve) => (checked = resolve)) as never)
    await open()
    await pick()
    await click(t('common.save'))
    const body = () =>
      [TagMatchSearch, TagCompare].some(
        (part) => !!wrapper.findComponent(part as typeof TagCompare).element.closest('[inert]'),
      )
    expect(body()).toBe(true)
    expect(button(t('tagging.byHand'))).toBeUndefined()
    vi.mocked(loadRelease).mockClear()
    wrapper.findComponent(TagMatchSearch).vm.$emit('pick', { id: 'r2' } as ReleaseCandidate, {})
    await flushPromises()
    expect(loadRelease).not.toHaveBeenCalled()
    checked({ files: 1, warnings: [{ kind: 'split', album: 'Album' }], fitted: [] })
    await flushPromises()
    await click(t('common.cancel'))
    expect(body()).toBe(false)
  })

  it('can still be listened to once it is saved', async () => {
    const getSong = vi.fn(async (id: string) => ({ id }))
    vi.spyOn(useLibraryStore(), 'client').mockReturnValue({ getSong } as never)
    const album = vi.spyOn(usePlaybackStore(), 'startPreview').mockResolvedValue(undefined as never)
    const song = vi
      .spyOn(usePlaybackStore(), 'startTracksPreview')
      .mockResolvedValue(undefined as never)
    await open()
    await pick()
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.savedHint'))
    // They may be of another album by now, so not by the one they were read as.
    await click(t('library.preview'))
    expect(album).toHaveBeenCalledWith([{ id: 'a' }, { id: 'b' }])

    const listen = compare().findComponent(ListenButton)
    expect(listen.element.closest('[inert]')).toBeNull()
    await listen.trigger('click')
    await flushPromises()
    expect(song).toHaveBeenCalledWith([{ id: 'a' }])
  })

  it('goes on after a save with the files as they are then', async () => {
    await open()
    await pick()
    const now = [
      file('a', { title: ['One'], genre: ['Rock'] }, { revision: 'new-a' }),
      file('b', { title: ['Two'], genre: ['Rock'] }, { revision: 'new-b' }),
    ]
    vi.mocked(readTags).mockResolvedValue(now)
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.savedHint'))
    // Nothing is left to do, and nothing is asked about on the way out.
    expect(button(t('common.save'))).toBeUndefined()

    // Another edition after all: only what differs from now on is written.
    const other = match({
      fields: { a: { title: ['One'], genre: ['Rock'] }, b: { title: ['Zwei'] } },
    })
    vi.mocked(loadRelease).mockResolvedValue({
      ...other,
      release: { ...other.release, id: 'r2' },
    })
    wrapper.findComponent(TagMatchSearch).vm.$emit('pick', { id: 'r2' } as ReleaseCandidate, {})
    await flushPromises()
    expect(document.body.textContent).not.toContain(t('tagging.savedHint'))
    await click(t('common.save'))
    expect(save.mock.calls[1]![0].changes).toEqual([
      expect.objectContaining({ id: 'b', revision: 'new-b', fields: { title: ['Zwei'] } }),
    ])
  })

  it('writes a cover once, and calls what a file cannot hold saved too', async () => {
    vi.mocked(fetchReleaseCover).mockResolvedValue({ id: 'c1', thumbnail: 'data:x' } as never)
    await open()
    await pick()
    // Read again, the files say what they said before.
    await click(t('common.save'))
    expect(sent().cover).toBe('c1')
    expect(document.body.textContent).toContain(t('tagging.savedHint'))
    expect(wrapper.find('.tag-bench__new-cover').exists()).toBe(true)
    whatChanges().vm.$emit('update:unticked', ['genre'])
    await flushPromises()
    await click(t('common.save'))
    expect(save.mock.calls[1]![0].cover ?? '').toBe('')
  })

  it('goes on from what was typed and saved to typing more', async () => {
    await byHand()
    await typeTitle('New')
    await click(t('tagging.review'))
    vi.mocked(readTags).mockResolvedValue([file('a', { title: ['New'] }, { revision: 'new' })])
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.savedHint'))
    await typeTitle('Newer')
    await click(t('tagging.review'))
    await click(t('common.save'))
    expect(save.mock.calls[1]![0].changes).toEqual([
      expect.objectContaining({ id: 'a', revision: 'new', fields: { title: ['Newer'] } }),
    ])
  })

  it('has to be read again by hand when that failed after the save', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    await open()
    await pick()
    vi.mocked(readTags).mockRejectedValue(new Error('away'))
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.savedHint'))
    expect(button(t('tagging.readAgain'))).toBeDefined()
  })

  it('leaves what a save did not get to for another try', async () => {
    save.mockResolvedValueOnce({ id: 'c', state: 'partial', done: 1 })
    await open()
    await pick()
    vi.mocked(readTags).mockResolvedValue([
      file('a', { title: ['One'], genre: ['Rock'] }),
      file('b', { title: ['2'] }),
    ])
    await click(t('common.save'))
    expect(document.body.textContent).toContain(t('tagging.filesWritten', { n: 1 }, 1))
    await click(t('common.save'))
    expect(save.mock.calls[1]![0].changes.map(({ id }: { id: string }) => id)).toEqual(['b'])
  })

  it('keeps ticks and pairs when the open edition is clicked again', async () => {
    await open()
    await pick()
    whatChanges().vm.$emit('update:unticked', ['genre'])
    compare().vm.$emit('pair', 'a', 't2')
    await flushPromises()
    vi.mocked(loadRelease).mockClear()
    await pick()
    expect(loadRelease).not.toHaveBeenCalled()
    // Paired anew once the songs were listened to, around the same pairs.
    wrapper
      .findComponent(TagMatchSearch)
      .vm.$emit('pick', { id: 'r1' } as ReleaseCandidate, soundOf('other'))
    await flushPromises()
    expect(loadRelease).toHaveBeenCalledWith(
      expect.objectContaining({ chosen: expect.objectContaining({ a: 't2' }) }),
    )
    expect(whatChanges().props('unticked')).toEqual(['genre'])
  })

  it('reads the open edition again on a second click when the first one failed', async () => {
    await open()
    await pick()
    const listened = () =>
      wrapper
        .findComponent(TagMatchSearch)
        .vm.$emit('pick', { id: 'r1' } as ReleaseCandidate, soundOf('other'))
    vi.mocked(loadRelease).mockClear().mockRejectedValueOnce(new Error('away'))
    listened()
    await flushPromises()
    listened()
    await flushPromises()
    expect(loadRelease).toHaveBeenCalledTimes(2)
  })

  it('has a name for an album without one', async () => {
    vi.mocked(readTags).mockResolvedValue([file('a', { album: [] })])
    await byHand()
    expect(wrapper.find('h1').text()).toBe(t('tagging.unnamed'))
    await typeTitle('New')
    await click(t('tagging.review'))
    await click(t('common.save'))
    expect(sent().name).toBe(t('tagging.unnamed'))
  })
})

describe('an album whose id the save changed', () => {
  const settled = () => new Promise((resolve) => setTimeout(resolve, 60))

  it.each(['tagging.openAlbum', 'nav.back'])(
    '%s: leaves no page of the old one behind',
    async (way) => {
      wrapper.unmount()
      window.location.hash = '#/'
      router = createRouter({ history: createWebHashHistory(), routes: router.options.routes })
      wrapper = mount(RouterView, {
        attachTo: document.body,
        global: { plugins: [vuetify, i18n, router], stubs: { CoverArt: true } },
      })
      await router.push('/')
      await router.push('/albums/al')
      await byHand()
      await typeTitle('New')
      await click(t('tagging.review'))
      vi.mocked(readTags).mockResolvedValue([file('a', {}, { albumId: 'merged' })])
      await click(t('common.save'))
      // Still the page that was saved, under the new address.
      expect(router.currentRoute.value.path).toBe('/tools/albums/merged')
      expect(document.body.textContent).toContain(t('tagging.savedHint'))
      await click(t(way))
      await settled()
      expect(router.currentRoute.value.path).toBe('/albums/merged')
      router.back()
      await settled()
      expect(router.currentRoute.value.path).toBe('/')
    },
  )

  it('does not lead on before the new id is known', async () => {
    await byHand()
    await typeTitle('New')
    await click(t('tagging.review'))
    let found!: (files: TagFile[]) => void
    vi.mocked(readTags).mockReturnValue(new Promise((resolve) => (found = resolve)))
    await click(t('common.save'))
    expect(button(t('tagging.rename.menu'))!.disabled).toBe(true)
    await click(t('tagging.openAlbum'))
    expect(isOpen()).toBe(true)
    found([file('a', {}, { albumId: 'merged' })])
    await flushPromises()
    await click(t('tagging.openAlbum'))
    expect(router.currentRoute.value.path).toBe('/albums/merged')
  })
})

describe('files that cannot be written', () => {
  it('says why, and writes one with a second name only when allowed to', async () => {
    vi.mocked(readTags).mockResolvedValue([
      file('a', { title: ['1'] }, { locked: 'hardlinked' }),
      file('b', { title: ['2'] }, { locked: 'unsupported' }),
    ])
    await byHand()
    expect(document.body.textContent).toContain(t('tagging.locked.unsupported'))
    const title = () =>
      document.querySelector<HTMLInputElement>(
        `input[aria-label="${t('tagging.fields.title')}: a.flac"]`,
      )!
    expect(title().disabled).toBe(true)
    await wrapper.findComponent({ name: 'VSwitch' }).vm.$emit('update:modelValue', true)
    await flushPromises()
    expect(title().disabled).toBe(false)
    await typeTitle('New')
    await click(t('tagging.review'))
    await click(t('common.save'))
    expect(sent()).toMatchObject({ hardlinks: true })
  })
})

describe('values there are already', () => {
  it('are named as replaced, and stay where only gaps are to be filled', async () => {
    await open()
    await pick()
    const what = whatChanges()
    expect(what.props('mode')).toBe('all')
    const replaced = t('tagging.replaces', { fields: '' }).trim()
    expect(what.text()).toContain(replaced)
    what.vm.$emit('update:mode', 'missing')
    await flushPromises()
    expect(what.props('unticked')).toEqual(['title', 'genre'])
    expect(what.text()).not.toContain(replaced)
    await what.vm.$emit('update:mode', 'all')
    await flushPromises()
    expect(what.props('unticked')).toEqual([])
  })

  it('stay in files that can only be written later', async () => {
    vi.mocked(readTags).mockResolvedValue([
      file('a', { title: ['Mine'], genre: ['Pop'] }, { locked: 'hardlinked' }),
      file('b', {}),
    ])
    await open()
    await pick()
    whatChanges().vm.$emit('update:mode', 'missing')
    await flushPromises()
    expect(whatChanges().props('unticked')).toEqual([])
    await wrapper.findComponent({ name: 'VSwitch' }).vm.$emit('update:modelValue', true)
    await flushPromises()
    expect(whatChanges().props('unticked')).toEqual(['title', 'genre'])
  })

  it('are replaced where their tick is set, and stay again once it is taken away', async () => {
    await open()
    await pick()
    const what = whatChanges()
    what.vm.$emit('update:mode', 'missing')
    await flushPromises()
    for (const off of [['title'], ['title', 'genre'], ['genre']]) {
      what.vm.$emit('update:unticked', off)
      await flushPromises()
      expect([...what.props('unticked')].sort()).toEqual([...off].sort())
    }
    await click(t('common.save'))
    expect(sent().changes[0].fields).toEqual({ title: ['One'] })
  })
})

describe('opened from the results for many albums', () => {
  const settle = vi.fn()

  async function openResult(query = ''): Promise<void> {
    window.history.replaceState({ back: '/tools/tags/results?group=check' }, '')
    await router.push(`/tools/albums/al${query}`)
    await flushPromises()
  }

  beforeEach(() => {
    settle.mockReset().mockResolvedValue(undefined)
    useTagBulkStore().settle = settle
    vi.mocked(getBulkRelease)
      .mockReset()
      .mockResolvedValue({ id: 'r1' } as BulkRelease)
  })
  afterEach(() => window.history.replaceState(null, ''))

  it('shows the edition found there, and takes only what is missing', async () => {
    await openResult()
    expect(loadRelease).toHaveBeenCalledWith(expect.objectContaining({ release: 'r1' }))
    // One of the songs has a genre and both have a title.
    expect(whatChanges().props('unticked')).toEqual(['title', 'genre'])
    expect(whatChanges().props('coverMode')).toBe('missing')
  })

  it('replaces nothing in a song that is only ticked afterwards', async () => {
    const found = match()
    found.pairs.a!.fit = 'other'
    vi.mocked(loadRelease).mockResolvedValue(found)
    await openResult()
    expect(whatChanges().props('unticked')).toEqual(['title'])
    // It has a genre, the other song has none.
    await compare().findAll<HTMLInputElement>('input[type="checkbox"]')[0]!.setValue(true)
    expect(whatChanges().props('unticked')).toEqual(['title', 'genre'])
  })

  it('replaces nothing when the edition arrives while the form is open', async () => {
    let arrive: (found: ReleaseMatch) => void = () => {}
    vi.mocked(loadRelease).mockReturnValue(new Promise((resolve) => (arrive = resolve)))
    await openResult()
    await click(t('tagging.byHand'))
    arrive(match())
    await flushPromises()
    await click(t('tagging.match.title'))
    expect(whatChanges().props('unticked')).toEqual(['title', 'genre'])
  })

  it('takes everything where that was chosen there', async () => {
    await openResult('?mode=all')
    expect(whatChanges().props('unticked')).toEqual([])
  })

  it('opens parts together, and takes what makes them one album', async () => {
    vi.mocked(loadRelease).mockResolvedValue(
      match({ fields: { a: { album: ['Whole'], genre: ['Rock'] }, b: { album: ['Whole'] } } }),
    )
    await openResult('?with=al2&with=al3')
    expect(readTags).toHaveBeenCalledWith({ albums: ['al', 'al2', 'al3'] })
    expect(whatChanges().props('unticked')).toEqual(['genre'])
    await click(t('common.save'))
    expect(save.mock.calls[0]![1].albums).toEqual(['al', 'al2', 'al3'])
    expect(settle).toHaveBeenCalledWith(['al'])
    // The others are gone.
    expect(router.currentRoute.value.query.with).toBeUndefined()
  })

  it('is off that list once it is saved', async () => {
    await openResult('?mode=all')
    expect(settle).not.toHaveBeenCalled()
    await click(t('common.save'))
    expect(settle).toHaveBeenCalledWith(['al'])
  })

  it('stays on it when not all of it was written', async () => {
    save.mockResolvedValue({ ...DONE, state: 'partial', done: 1 })
    await openResult('?mode=all')
    await click(t('common.save'))
    expect(settle).not.toHaveBeenCalled()
  })

  it('searches itself when the edition cannot be had', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.mocked(getBulkRelease).mockRejectedValue(new Error('gone'))
    await openResult()
    expect(wrapper.findComponent(TagMatchSearch).exists()).toBe(true)
  })

  it('asks for none when it was opened from elsewhere', async () => {
    await open()
    expect(getBulkRelease).not.toHaveBeenCalled()
  })
})

describe('reporting a problem', () => {
  it('saves a file with the editions found, the open one and the pairs put right', async () => {
    vi.mocked(matchReleases).mockResolvedValueOnce([
      {
        id: 'r9',
        title: 'Another',
        score: 40,
        date: '',
        types: [],
        countries: [],
      } as unknown as ReleaseCandidate,
    ])
    await open()
    await pick()
    compare().vm.$emit('pair', 'a', 't2')
    await flushPromises()
    await wrapper.find(`button[aria-label="${t('tagging.report.title')}"]`).trigger('click')
    await flushPromises()
    await click(t('tagging.report.save'))
    const [blob] = vi.mocked(saveBlob).mock.calls.at(-1)!
    const report = JSON.parse(await blob.text())
    expect(report).toMatchObject({
      about: 'album',
      search: { editions: [{ id: 'r9', score: 40 }] },
      openEdition: { release: { id: 'r1' } },
      pairedByHand: { a: 't2' },
    })
    expect(report.files).toHaveLength(2)
    expect(report.wouldWrite.length).toBeGreaterThan(0)
  })
})
