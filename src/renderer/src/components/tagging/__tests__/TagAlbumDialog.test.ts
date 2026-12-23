// An album's tags from the first look to the save: typed or matched,
// reviewed, asked about, and nothing lost or written unasked.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { ConnectApiError } from '@/services/connect/http'
import {
  fetchReleaseCover,
  loadRelease,
  previewTags,
  readTags,
  type ReleaseCandidate,
  type ReleaseMatch,
  type TagChange,
  type TagFields,
  type TagFile,
} from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import TagAlbumDialog from '../TagAlbumDialog.vue'
import TagAlbumForm from '../TagAlbumForm.vue'
import TagMatchSearch from '../TagMatchSearch.vue'
import TagReview from '../TagReview.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  readTags: vi.fn(),
  previewTags: vi.fn(),
  loadRelease: vi.fn(),
  fetchReleaseCover: vi.fn(),
  matchReleases: vi.fn().mockResolvedValue([]),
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
      a: { track: 't1', confidence: 'high', notes: [] },
      b: { track: 't2', confidence: 'check', notes: ['length'] },
    },
    fields: {
      a: { title: ['One'], genre: ['Rock'] },
      b: { title: ['Two'], genre: ['Rock'] },
    },
    ...change,
  } as unknown as ReleaseMatch
}

const DONE = { id: 'c', state: 'done' } as TagChange
let wrapper: VueWrapper
let save: ReturnType<typeof vi.fn>

async function open(): Promise<void> {
  emitter.emit('editTags', { albums: ['al'], name: 'Album' })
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

async function pick(): Promise<void> {
  await click(t('tagging.match.title'))
  wrapper
    .findComponent(TagMatchSearch)
    .vm.$emit('pick', { id: 'r1' } as ReleaseCandidate, { a: ['rec'] })
  await flushPromises()
}

const review = () => wrapper.findComponent(TagReview)
const isOpen = () => wrapper.findComponent({ name: 'VDialog' }).props('modelValue')
const sent = () => save.mock.calls[0]![0]

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(readTags)
    .mockReset()
    .mockResolvedValue([file('a', { title: ['1'], genre: ['Pop'] }), file('b', { title: ['2'] })])
  vi.mocked(previewTags).mockReset().mockResolvedValue({ files: 1, warnings: [], fitted: [] })
  vi.mocked(loadRelease).mockReset().mockResolvedValue(match())
  vi.mocked(fetchReleaseCover).mockReset().mockResolvedValue(null)
  save = vi.fn().mockResolvedValue(DONE)
  useTaggingStore().save = save as never
  wrapper = mount(TagAlbumDialog, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
  })
})

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

describe('typing', () => {
  it('writes what was typed, after a look at it', async () => {
    await open()
    expect(button(t('tagging.review'))!.disabled).toBe(true)
    await typeTitle('New')
    await click(t('tagging.review'))
    expect(save).not.toHaveBeenCalled()
    await click(t('common.save'))
    expect(sent()).toMatchObject({
      name: 'Album',
      changes: [{ id: 'a', revision: 'rev-a', fields: { title: ['New'] } }],
    })
    expect(isOpen()).toBe(false)
  })

  it('does not go on with a number that is none', async () => {
    await open()
    await type(`${t('tagging.fields.track')}: a.flac`, 'x')
    expect(button(t('tagging.review'))!.disabled).toBe(true)
  })

  it('asks before typed values are thrown away', async () => {
    await open()
    await typeTitle('New')
    await click(t('common.cancel'))
    expect(isOpen()).toBe(true)
    await click(t('tagging.discard.cancel'))
    expect(isOpen()).toBe(true)
    await click(t('common.cancel'))
    await click(t('tagging.discard.confirm'))
    expect(isOpen()).toBe(false)
  })

  it('closes unasked when nothing was typed', async () => {
    await open()
    await click(t('common.cancel'))
    expect(isOpen()).toBe(false)
  })

  it('starts from nothing the next time', async () => {
    await open()
    await typeTitle('New')
    await open()
    expect(wrapper.findComponent(TagAlbumForm).props('songs')).toEqual({})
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
      expect.objectContaining({ release: 'r1', recordings: { a: ['rec'] } }),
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
    expect(review().find('label').text()).toContain(t('tagging.fields.tracktotal'))
  })

  it('leaves an unticked field alone, whose line stays to be ticked again', async () => {
    await open()
    await pick()
    const boxes = () => review().findAll('input[type="checkbox"]')
    const before = boxes().length
    const genre = review()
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
    await review().findAll('.tag-review-row__track')[1]!.trigger('click')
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

  it('marks the doubtful pairs with the reason and can show only them', async () => {
    await open()
    await pick()
    expect(review().text()).toContain(t('tagging.pair.notes.length'))
    await click(t('tagging.pair.showDoubtful'))
    expect(review().text()).toContain('b.flac')
    expect(review().text()).not.toContain('a.flac')
  })

  it('goes back to the search without the match', async () => {
    await open()
    await typeTitle('Typed')
    await pick()
    await click(t('nav.back'))
    await click(t('nav.back'))
    await click(t('tagging.review'))
    await click(t('common.save'))
    expect(sent().changes).toEqual([
      { id: 'a', revision: 'rev-a', fields: { title: ['Typed'] }, loose: [] },
    ])
  })

  it('stays with the form when the release answers after going back to it', async () => {
    let answer!: (found: ReleaseMatch) => void
    vi.mocked(loadRelease).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    await open()
    await pick()
    await click(t('nav.back'))
    answer(match())
    await flushPromises()
    expect(wrapper.findComponent(TagAlbumForm).exists()).toBe(true)
    expect(review().exists()).toBe(false)
  })

  it('ignores a release that answers after the dialog was opened anew', async () => {
    let answer!: (found: ReleaseMatch) => void
    vi.mocked(loadRelease).mockReturnValue(new Promise((resolve) => (answer = resolve)))
    await open()
    await pick()
    await open()
    answer(match())
    await flushPromises()
    expect(review().exists()).toBe(false)
  })
})

describe('the cover', () => {
  const COVER = { id: 'cov', thumbnail: 'data:image/jpeg;base64,x', source: 'archive' as const }

  beforeEach(() => {
    const found = match({ fields: {} })
    found.release.hasCover = true
    vi.mocked(loadRelease).mockResolvedValue(found)
    vi.mocked(fetchReleaseCover).mockResolvedValue(COVER)
  })

  it('fills only what is missing, and is reason enough to save', async () => {
    vi.mocked(readTags).mockResolvedValue([file('a', {}), file('b', {}, { hasCover: false })])
    await open()
    await pick()
    await click(t('common.save'))
    expect(sent()).toMatchObject({ cover: 'cov', coverMode: 'missing' })
  })

  it('replaces only when told to', async () => {
    await open()
    await pick()
    expect(button(t('common.save'))!.disabled).toBe(true)
    await click(t('tagging.cover.replace'))
    await click(t('common.save'))
    expect(sent()).toMatchObject({ cover: 'cov', coverMode: 'replace' })
  })

  it("is asked for where the archive has none, and a shop's is said to be one", async () => {
    vi.mocked(loadRelease).mockResolvedValue(match())
    vi.mocked(fetchReleaseCover).mockResolvedValue({ ...COVER, source: 'itunes' })
    await open()
    await pick()
    expect(review().text()).toContain('iTunes Store')
    expect(review().text()).toContain(t('tagging.cover.otherEdition'))
  })

  it("carries no such doubt when it is the release's own", async () => {
    await open()
    await pick()
    expect(review().text()).toContain('Cover Art Archive')
    expect(review().text()).not.toContain(t('tagging.cover.otherEdition'))
  })

  // "Replace" was meant for the picture it was chosen for.
  it("never replaces with a shop's picture unasked", async () => {
    await open()
    await pick()
    await click(t('tagging.cover.replace'))
    expect(review().props('coverMode')).toBe('replace')
    await click(t('nav.back'))
    vi.mocked(fetchReleaseCover).mockResolvedValue({ ...COVER, source: 'deezer' })
    wrapper.findComponent(TagMatchSearch).vm.$emit('pick', { id: 'r2' } as ReleaseCandidate, {})
    await flushPromises()
    expect(review().text()).toContain('Deezer')
    expect(review().props('coverMode')).toBe('missing')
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
    await open()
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

  it('can be closed meanwhile, and does not close what was opened since', async () => {
    let end!: (change: TagChange) => void
    save.mockReturnValue(new Promise((resolve) => (end = resolve)))
    await toReview()
    await click(t('common.save'))
    await click(t('common.close'))
    expect(isOpen()).toBe(false)
    await open()
    end(DONE)
    await flushPromises()
    expect(isOpen()).toBe(true)
  })

  it('starts nothing once it was closed while still checking', async () => {
    let checked!: (answer: { files: number; warnings: []; fitted: [] }) => void
    vi.mocked(previewTags).mockReturnValue(new Promise((resolve) => (checked = resolve)) as never)
    await toReview()
    await click(t('common.save'))
    await click(t('common.cancel'))
    await click(t('tagging.discard.confirm'))
    checked({ files: 1, warnings: [], fitted: [] })
    await flushPromises()
    expect(save).not.toHaveBeenCalled()
  })
})

describe('files that cannot be written', () => {
  it('says why, and writes one with a second name only when allowed to', async () => {
    vi.mocked(readTags).mockResolvedValue([
      file('a', { title: ['1'] }, { locked: 'hardlinked' }),
      file('b', { title: ['2'] }, { locked: 'unsupported' }),
    ])
    await open()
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
