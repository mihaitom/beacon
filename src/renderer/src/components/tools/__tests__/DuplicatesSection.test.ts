// The tools page's duplicates: a search followed until it ends, its groups a
// page at a time, and keeping the copy chosen.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import DuplicatesSection from '../DuplicatesSection.vue'
import { ConnectApiError } from '@/services/connect/http'
import {
  forgetDuplicatesApart,
  getDuplicateSearch,
  keepDuplicatesApart,
  listDuplicates,
  listLibraries,
  resolveDuplicates,
  startDuplicateSearch,
  stopDuplicateSearch,
  type DuplicateCopy,
  type DuplicateGroup,
  type DuplicateList,
  type DuplicateSearch,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'

const getSong = vi.fn()
const startPreview = vi.fn()
const open = vi.fn()
vi.mock('@/stores/library', () => ({ useLibraryStore: () => ({ client: () => ({ getSong }) }) }))
vi.mock('@/stores/playback', () => ({ usePlaybackStore: () => ({ startPreview }) }))
vi.mock('@/services/playback/previewAvailability', () => ({ previewHeardByGuests: () => false }))

vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ownLibraryErrorKey: (await importActual<typeof import('@/services/connect/ownLibrary')>())
    .ownLibraryErrorKey,
  getDuplicateSearch: vi.fn(),
  startDuplicateSearch: vi.fn(),
  stopDuplicateSearch: vi.fn(),
  listDuplicates: vi.fn(),
  resolveDuplicates: vi.fn(),
  keepDuplicatesApart: vi.fn(),
  forgetDuplicatesApart: vi.fn(),
  listLibraries: vi.fn(),
}))

const vuetify = createVuetify({ components, directives })

const IDLE: DuplicateSearch = {
  running: false,
  phase: '',
  done: 0,
  total: 0,
  started: null,
  finished: null,
  part: 0,
  parts: 0,
}
const RUNNING: DuplicateSearch = { ...IDLE, running: true, phase: 'compare', done: 3, total: 10 }
const NEVER: DuplicateList = {
  searchedAt: null,
  scope: { libraries: [], within: false, all: true },
  total: 0,
  apart: false,
  groups: [],
  trash: { files: 0, nextAt: 0 },
}

function copy(id: string, path: string): DuplicateCopy {
  return {
    id,
    libraryId: 1,
    library: 'Music',
    path,
    suffix: 'flac',
    bitrate: 900,
    sampleRate: 44100,
    bitDepth: 16,
    size: 30_000_000,
    duration: 200,
    title: 'Song',
    artist: 'Artist',
    album: 'Album',
    albumId: 'al',
    favourites: 0,
    ratings: 0,
    plays: 0,
    playlists: 0,
  }
}

function group(id: string): DuplicateGroup {
  return {
    id,
    kind: 'tags',
    // Not the first: the API does not promise it is.
    suggested: `${id}-a`,
    songs: [copy(`${id}-b`, `B/${id}.flac`), copy(`${id}-a`, `A/${id}.mp3`)],
  }
}

function listing(groups: DuplicateGroup[], total = groups.length, apart = false): DuplicateList {
  return {
    searchedAt: '2026-12-13T10:00:00Z',
    scope: { libraries: [], within: false, all: true },
    total,
    apart,
    groups,
    trash: { files: 0, nextAt: 0 },
  }
}

/** Answers as the API does, by kind and a page at a time. */
function serve(groups: DuplicateGroup[], size = 50) {
  vi.mocked(listDuplicates).mockImplementation(async ({ kind, offset = 0 }) => {
    const found = groups.filter((g) => !kind || g.kind === kind)
    return listing(found.slice(offset, offset + size), found.length)
  })
}

function ownLibrary(id: number, name: string): OwnLibrary {
  return { id, name, folder: name, songs: 1, read: true, unavailable: false, users: [] }
}

const mounted: { unmount(): void }[] = []

function mountIt() {
  const emit = vi.fn()
  const wrapper = mount(DuplicatesSection, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $emitter: { emit, on: vi.fn(), off: vi.fn() } },
      stubs: {
        CoverArt: true,
        InfiniteScrollTrigger: {
          name: 'InfiniteScrollTrigger',
          template: '<div />',
          props: ['disabled'],
          emits: ['trigger'],
        },
        SongContextMenu: {
          template: '<div class="song-menu" />',
          props: ['song'],
          methods: {
            open(this: { song: unknown }) {
              open(this.song)
            },
          },
        },
      },
    },
  })
  mounted.push(wrapper)
  return { wrapper, emit }
}

type Wrapper = ReturnType<typeof mountIt>['wrapper']

function button(wrapper: Wrapper, text: string) {
  const found = wrapper.findAll('button').find((b) => b.text() === text)
  if (!found) throw new Error(`no button "${text}"`)
  return found
}

function keepButtons(wrapper: Wrapper) {
  return wrapper.findAll('button').filter((b) => b.text() === 'Keep only the selected one')
}

describe('DuplicatesSection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(getDuplicateSearch).mockReset().mockResolvedValue(IDLE)
    vi.mocked(startDuplicateSearch).mockReset().mockResolvedValue(RUNNING)
    vi.mocked(stopDuplicateSearch).mockReset().mockResolvedValue(IDLE)
    vi.mocked(listDuplicates)
      .mockReset()
      .mockResolvedValue(listing([group('g1'), group('g2')]))
    vi.mocked(resolveDuplicates)
      .mockReset()
      .mockResolvedValue({ kept: copy('x', 'x'), moved: [] })
    vi.mocked(keepDuplicatesApart).mockReset().mockResolvedValue({ done: true })
    vi.mocked(forgetDuplicatesApart).mockReset().mockResolvedValue({ done: true })
    vi.mocked(listLibraries)
      .mockReset()
      .mockResolvedValue([ownLibrary(1, 'Music')])
  })

  afterEach(() => {
    mounted.splice(0).forEach((wrapper) => wrapper.unmount())
    vi.useRealTimers()
  })

  it('says which copy is damaged', async () => {
    const one = group('g1')
    one.songs[0]!.damaged = true
    vi.mocked(listDuplicates).mockResolvedValue(listing([one]))
    const { wrapper } = mountIt()
    await flushPromises()
    const damaged = wrapper
      .findAll('.dupes__copy')
      .filter((c) => c.text().includes(i18n.global.t('tools.duplicates.damaged')))
    expect(damaged).toHaveLength(1)
    expect(damaged[0]!.text()).toContain('B/g1.flac')
  })

  it('follows a search until it ends, then lists what it found', async () => {
    vi.useFakeTimers()
    vi.mocked(listDuplicates).mockResolvedValue(NEVER)
    const { wrapper } = mountIt()
    await flushPromises()
    expect(keepButtons(wrapper)).toHaveLength(0)

    await button(wrapper, 'Find duplicates').trigger('click')
    await flushPromises()
    expect(startDuplicateSearch).toHaveBeenCalled()
    expect(wrapper.text()).toContain('Comparing 3 of 10')

    vi.mocked(getDuplicateSearch).mockResolvedValue(IDLE)
    vi.mocked(listDuplicates).mockResolvedValue(listing([group('g1')]))
    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()
    expect(keepButtons(wrapper)).toHaveLength(1)
    expect(wrapper.text()).not.toContain('Comparing')
  })

  it('stops a search', async () => {
    vi.mocked(getDuplicateSearch).mockResolvedValue(RUNNING)
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Stop').trigger('click')
    expect(stopDuplicateSearch).toHaveBeenCalled()
  })

  it('keeps the suggested copy unless another is chosen, the group leaving the list', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    await keepButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(resolveDuplicates).toHaveBeenLastCalledWith('g1', 'g1-a', expect.anything())
    // Where it was: nothing scrolled past is loaded again.
    expect(listDuplicates).toHaveBeenCalledTimes(1)
    expect(keepButtons(wrapper)).toHaveLength(1)

    const radios = wrapper.findAll('input[type="radio"]')
    // The second group's other copy.
    const other = radios.find((r) => (r.element as HTMLInputElement).value === 'g2-b')!
    await other.setValue(true)
    await keepButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(resolveDuplicates).toHaveBeenLastCalledWith('g2', 'g2-b', expect.anything())
  })

  it('marks the suggested copy', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    const suggested = wrapper.findAll('.dupes__copy').filter((c) => c.text().includes('Suggested'))
    const paths = suggested.map((c) => c.find('.dupes__copy-path').text().split(' ')[0])
    expect(paths).toEqual(['A/g1.mp3', 'A/g2.mp3'])
  })

  it('says what tells the copies apart, and only that beyond format, bitrate and length', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    const flac = { ...copy('a', 'A/x.flac'), bitDepth: 24, sampleRate: 96000 }
    const mp3 = { ...copy('b', 'B/x.mp3'), suffix: 'mp3', bitrate: 320, bitDepth: 0 }
    const g: DuplicateGroup = { id: 'x', kind: 'tags', suggested: 'a', songs: [flac, mp3] }
    const facts = (
      wrapper.findComponent({ name: 'DuplicateGroupCard' }).vm as unknown as {
        factsOf(
          c: DuplicateCopy,
          g: DuplicateGroup,
        ): { key: string; text: string; differs: boolean }[]
      }
    ).factsOf
    expect(facts(flac, g)).toEqual([
      { key: 'format', text: 'FLAC', differs: true },
      { key: 'bitrate', text: '900 kbps', differs: true },
      { key: 'sampleRate', text: '96 kHz', differs: true },
      { key: 'bitDepth', text: '24 bit', differs: true },
      { key: 'duration', text: '3:20', differs: false },
    ])
    expect(facts(mp3, g).map((f) => f.key)).toEqual(['format', 'bitrate', 'sampleRate', 'duration'])
  })

  it('tells the page how many groups wait, unfiltered only', async () => {
    vi.useFakeTimers()
    vi.mocked(listDuplicates).mockResolvedValue(listing([group('g1'), group('g2')], 7))
    const { wrapper } = mountIt()
    await flushPromises()
    expect(wrapper.emitted('count')?.at(-1)).toEqual([7])

    vi.mocked(listDuplicates).mockResolvedValue(listing([group('g1')], 1))
    await wrapper.find('.dupes__words input').setValue('blue')
    await vi.advanceTimersByTimeAsync(1000)
    await flushPromises()
    expect(wrapper.emitted('count')?.at(-1)).toEqual([7])
  })

  it('asks for one kind, or for words after a pause, from the first page', async () => {
    vi.useFakeTimers()
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Same recording').trigger('click')
    await flushPromises()
    expect(listDuplicates).toHaveBeenLastCalledWith({
      kind: 'audio',
      library: 0,
      words: '',
      offset: 0,
    })

    await wrapper.find('.dupes__words input').setValue('blue')
    await flushPromises()
    const calls = vi.mocked(listDuplicates).mock.calls.length
    await vi.advanceTimersByTimeAsync(300)
    await flushPromises()
    expect(vi.mocked(listDuplicates).mock.calls.length).toBe(calls + 1)
    expect(listDuplicates).toHaveBeenLastCalledWith({
      kind: 'audio',
      library: 0,
      words: 'blue',
      offset: 0,
    })
  })

  function more(wrapper: Wrapper) {
    return wrapper.findComponent({ name: 'InfiniteScrollTrigger' })
  }

  it('loads the next groups as the list scrolls to its end, each once', async () => {
    vi.mocked(listDuplicates).mockImplementation(async (f) =>
      f.offset ? listing([group('g2'), group('g3')], 3) : listing([group('g1'), group('g2')], 3),
    )
    const { wrapper } = mountIt()
    await flushPromises()
    expect(more(wrapper).props('disabled')).toBe(false)
    more(wrapper).vm.$emit('trigger')
    await flushPromises()
    expect(listDuplicates).toHaveBeenLastCalledWith({ kind: '', library: 0, words: '', offset: 2 })
    // g2 came again, its page shifted by a decision made elsewhere.
    expect(keepButtons(wrapper)).toHaveLength(3)
    expect(more(wrapper).props('disabled')).toBe(true)
  })

  it('says why a decision was refused, and nothing for a group already gone', async () => {
    vi.mocked(resolveDuplicates).mockRejectedValueOnce(
      new ConnectApiError('changed', { detail: 'changed' }),
    )
    const { wrapper, emit } = mountIt()
    await flushPromises()
    await keepButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(emit).toHaveBeenLastCalledWith(
      'toast',
      expect.objectContaining({ message: expect.stringContaining('changed since the last scan') }),
    )

    emit.mockClear()
    vi.mocked(resolveDuplicates).mockRejectedValueOnce(
      new ConnectApiError('gone', { detail: 'gone' }),
    )
    await keepButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(emit).not.toHaveBeenCalled()
    expect(keepButtons(wrapper)).toHaveLength(1)
  })

  it.each([
    ['changed', 'changed since the last scan'],
    ['move_failed', 'could not be moved'],
  ])('says why when refused with %s', async (key, text) => {
    vi.mocked(resolveDuplicates).mockRejectedValueOnce(new ConnectApiError(key, { detail: key }))
    const { wrapper, emit } = mountIt()
    await flushPromises()
    await keepButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(emit).toHaveBeenLastCalledWith(
      'toast',
      expect.objectContaining({ level: 'information', message: expect.stringContaining(text) }),
    )
  })

  it('lists again without a word when the copy chosen went elsewhere', async () => {
    vi.mocked(resolveDuplicates).mockRejectedValueOnce(
      new ConnectApiError('not_in_group', { detail: 'not_in_group' }),
    )
    const { wrapper, emit } = mountIt()
    await flushPromises()
    await keepButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(emit).not.toHaveBeenCalled()
    expect(listDuplicates).toHaveBeenCalledTimes(2)
  })

  it('asks once for a new filter, from the start, however far the list was loaded', async () => {
    vi.mocked(listDuplicates).mockResolvedValue(listing([group('g21')], 41))
    const { wrapper } = mountIt()
    await flushPromises()
    more(wrapper).vm.$emit('trigger')
    await flushPromises()
    vi.mocked(listDuplicates).mockClear()

    await button(wrapper, 'Same file').trigger('click')
    await flushPromises()
    expect(listDuplicates).toHaveBeenCalledTimes(1)
    expect(listDuplicates).toHaveBeenCalledWith({ kind: 'exact', library: 0, words: '', offset: 0 })
  })

  it('shows the list asked for last, not an older answer that came late', async () => {
    const { wrapper } = mountIt()
    await flushPromises()
    let answerOld: (list: DuplicateList) => void = () => {}
    vi.mocked(listDuplicates)
      .mockImplementationOnce(() => new Promise((resolve) => (answerOld = resolve)))
      .mockResolvedValueOnce(listing([group('new')]))
    await button(wrapper, 'Same file').trigger('click')
    await button(wrapper, 'Same recording').trigger('click')
    await flushPromises()
    answerOld(listing([group('old')]))
    await flushPromises()
    expect(wrapper.text()).toContain('B/new.flac')
    expect(wrapper.text()).not.toContain('B/old.flac')
  })

  it('says whether nothing was found at all, or only nothing of what is asked for', async () => {
    vi.mocked(listDuplicates).mockResolvedValue(listing([]))
    const { wrapper } = mountIt()
    await flushPromises()
    expect(wrapper.text()).toContain('No duplicates')
    expect(wrapper.find('.dupes__words').exists()).toBe(false)

    vi.mocked(listDuplicates).mockResolvedValue(listing([group('g1')]))
    const found = mountIt().wrapper
    await flushPromises()
    vi.mocked(listDuplicates).mockResolvedValue(listing([]))
    await button(found, 'Same file').trigger('click')
    await flushPromises()
    expect(found.text()).toContain('No duplicates match this')
    // The way back to all of them.
    expect(found.find('.dupes__words').exists()).toBe(true)
  })

  function apartButtons(wrapper: Wrapper) {
    return wrapper.findAll('button').filter((b) => b.text() === 'Keep both')
  }

  it('keeps a group apart, nothing moved', async () => {
    const { wrapper, emit } = mountIt()
    await flushPromises()
    await apartButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(keepDuplicatesApart).toHaveBeenCalledWith('g1')
    expect(resolveDuplicates).not.toHaveBeenCalled()
    expect(apartButtons(wrapper)).toHaveLength(1)
    expect(emit).not.toHaveBeenCalled()
  })

  it('drops a group without a word when it was gone already', async () => {
    vi.mocked(keepDuplicatesApart).mockRejectedValueOnce(
      new ConnectApiError('gone', { detail: 'gone' }),
    )
    const { wrapper, emit } = mountIt()
    await flushPromises()
    await apartButtons(wrapper)[0]!.trigger('click')
    await flushPromises()
    expect(emit).not.toHaveBeenCalled()
    expect(listDuplicates).toHaveBeenCalledTimes(1)
    expect(apartButtons(wrapper)).toHaveLength(1)
  })

  it('offers the groups kept apart back only while there are any, with a search', async () => {
    const again = 'Include duplicates kept on purpose again'
    const { wrapper } = mountIt()
    await flushPromises()
    expect(() => button(wrapper, again)).toThrow()

    vi.mocked(listDuplicates).mockResolvedValue(listing([group('g1')], 1, true))
    await apartButtons(wrapper)[1]!.trigger('click')
    await flushPromises()
    await button(wrapper, again).trigger('click')
    await flushPromises()
    expect(forgetDuplicatesApart).toHaveBeenCalled()
    // They were never listed: only a search brings them back.
    expect(startDuplicateSearch).toHaveBeenCalled()
  })

  it('plays an excerpt of the copy asked for, the queue left alone', async () => {
    getSong.mockResolvedValue({ id: 'g1-a', title: 'Song' })
    const { wrapper } = mountIt()
    await flushPromises()
    const listen = wrapper
      .findAll('button')
      .filter((b) => b.attributes('aria-label')?.startsWith('Listen'))
    await listen[1]!.trigger('click')
    await flushPromises()
    expect(getSong).toHaveBeenCalledWith('g1-a')
    expect(startPreview).toHaveBeenCalledWith([{ id: 'g1-a', title: 'Song' }])
    expect(resolveDuplicates).not.toHaveBeenCalled()
  })

  it('opens the song menu for the copy right-clicked', async () => {
    getSong.mockResolvedValue({ id: 'g1-a', title: 'Song' })
    const { wrapper } = mountIt()
    await flushPromises()
    await wrapper.findAll('.dupes__copy')[1]!.trigger('contextmenu')
    await flushPromises()
    expect(getSong).toHaveBeenCalledWith('g1-a')
    expect(open).toHaveBeenCalledWith({ id: 'g1-a', title: 'Song' })
  })

  it('accepts every group the filter shows, the pick made or the suggestion, after asking', async () => {
    serve([group('g1'), group('g2'), group('g3')], 2)
    vi.mocked(resolveDuplicates)
      .mockResolvedValueOnce({ kept: copy('x', 'x'), moved: [] })
      .mockRejectedValueOnce(new ConnectApiError('changed', { detail: 'changed' }))
      .mockResolvedValueOnce({ kept: copy('x', 'x'), moved: [] })
    const { wrapper, emit } = mountIt()
    await flushPromises()
    const radios = wrapper.findAll('input[type="radio"]')
    await radios.find((r) => (r.element as HTMLInputElement).value === 'g1-b')!.setValue(true)

    await button(wrapper, 'Accept all suggestions').trigger('click')
    await flushPromises()
    expect(resolveDuplicates).not.toHaveBeenCalled()
    const confirm = wrapper
      .findAllComponents({ name: 'VBtn' })
      .filter((b) => b.text() === 'Accept all suggestions')
      .at(-1)!
    await confirm.trigger('click')
    await flushPromises()

    expect(vi.mocked(resolveDuplicates).mock.calls.map(([id, keep]) => [id, keep])).toEqual([
      ['g1', 'g1-b'],
      ['g2', 'g2-a'],
      ['g3', 'g3-a'],
    ])
    expect(emit).toHaveBeenLastCalledWith(
      'toast',
      expect.objectContaining({ message: expect.stringContaining('1 skipped') }),
    )
  })

  it('accepts songs that only sound alike too, and says that they keep their tags', async () => {
    const alike = (id: string): DuplicateGroup => ({ ...group(id), kind: 'sound' })
    serve([group('g1'), alike('g2'), alike('g3')])
    const { wrapper } = mountIt()
    await flushPromises()
    const radios = wrapper.findAll('input[type="radio"]')
    await radios.find((r) => (r.element as HTMLInputElement).value === 'g3-b')!.setValue(true)
    await button(wrapper, 'Accept all suggestions').trigger('click')
    await flushPromises()
    expect(document.body.textContent + wrapper.text()).toContain(
      i18n.global.t('tools.duplicates.acceptAllSound'),
    )
    await wrapper
      .findAllComponents({ name: 'VBtn' })
      .filter((b) => b.text() === 'Accept all suggestions')
      .at(-1)!
      .trigger('click')
    await flushPromises()
    expect(vi.mocked(resolveDuplicates).mock.calls.map(([id, keep]) => [id, keep])).toEqual([
      ['g1', 'g1-a'],
      ['g2', 'g2-a'],
      ['g3', 'g3-b'],
    ])
  })

  it('accepts only the kinds left ticked', async () => {
    serve([{ ...group('g1'), kind: 'sound' }, group('g2'), { ...group('g3'), kind: 'exact' }])
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Accept all suggestions').trigger('click')
    await flushPromises()
    const rows = [...document.body.querySelectorAll<HTMLElement>('.ask-dialog__option')]
    const label = (kind: string) => i18n.global.t(`tools.duplicates.kindShort.${kind}`)
    // None for a kind there is nothing of.
    expect(rows.some((r) => r.textContent!.includes(label('audio')))).toBe(false)
    rows
      .find((r) => r.textContent!.includes(label('sound')))!
      .querySelector('input')!
      .click()
    await flushPromises()
    await wrapper
      .findAllComponents({ name: 'VBtn' })
      .filter((b) => b.text() === 'Accept all suggestions')
      .at(-1)!
      .trigger('click')
    await flushPromises()
    expect(vi.mocked(resolveDuplicates).mock.calls.map(([id, keep]) => [id, keep])).toEqual([
      ['g3', 'g3-a'],
      ['g2', 'g2-a'],
    ])
  })

  it('names each copy that only sounds alike, and leads to its tags', async () => {
    const alike: DuplicateGroup = { ...group('g1'), kind: 'sound' }
    alike.songs[0] = { ...alike.songs[0]!, title: 'Wrong Name', albumId: 'al-b', misnamed: true }
    vi.mocked(listDuplicates).mockResolvedValue(listing([alike, group('g2')]))
    const { wrapper } = mountIt()
    await flushPromises()
    const copies = wrapper.findAll('.dupes__copy')
    expect(copies[0]!.text()).toContain('Artist – Wrong Name')
    expect(copies[0]!.text()).toContain(i18n.global.t('tools.duplicates.misnamed'))
    expect(copies[1]!.text()).not.toContain(i18n.global.t('tools.duplicates.misnamed'))
    const links = wrapper
      .findAllComponents({ name: 'VBtn' })
      .map((b) => b.props('to') as unknown)
      .filter(Boolean)
    expect(links).toEqual([
      { name: 'tag-album', params: { id: 'al-b' } },
      { name: 'tag-album', params: { id: 'al' } },
    ])
  })

  it('stops accepting when it is called off while it waits', async () => {
    serve([group('g1'), group('g2')])
    vi.mocked(resolveDuplicates).mockRejectedValue(
      new ConnectApiError('x', { detail: 'cancelled' }),
    )
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Accept all suggestions').trigger('click')
    await flushPromises()
    await wrapper
      .findAllComponents({ name: 'VBtn' })
      .filter((b) => b.text() === 'Accept all suggestions')
      .at(-1)!
      .trigger('click')
    await flushPromises()
    expect(resolveDuplicates).toHaveBeenCalledTimes(1)
  })

  it('calls off the one that waits when accepting is stopped', async () => {
    serve([group('g1'), group('g2')])
    let signal: AbortSignal
    vi.mocked(resolveDuplicates).mockImplementation((_id, _keep, turn) => {
      signal = turn.signal
      return new Promise((_, reject) =>
        turn.signal.addEventListener('abort', () =>
          reject(new ConnectApiError('x', { detail: 'cancelled' })),
        ),
      )
    })
    const { wrapper } = mountIt()
    await flushPromises()
    await button(wrapper, 'Accept all suggestions').trigger('click')
    await flushPromises()
    await wrapper
      .findAllComponents({ name: 'VBtn' })
      .filter((b) => b.text() === 'Accept all suggestions')
      .at(-1)!
      .trigger('click')
    await flushPromises()
    await button(wrapper, i18n.global.t('tools.duplicates.acceptAllStop')).trigger('click')
    await flushPromises()
    expect(signal!.aborted).toBe(true)
    expect(resolveDuplicates).toHaveBeenCalledTimes(1)
  })

  describe('with more than one library', () => {
    beforeEach(() => {
      vi.mocked(listLibraries).mockResolvedValue([ownLibrary(1, 'Music'), ownLibrary(2, 'Kids')])
    })

    it('searches what the last search took in, unless changed', async () => {
      vi.mocked(listDuplicates).mockResolvedValue({
        ...listing([group('g1')]),
        scope: { libraries: [2], within: false, all: false },
      })
      const { wrapper } = mountIt()
      await flushPromises()
      expect(wrapper.text()).toContain('Searched in Kids')
      await button(wrapper, 'Search again').trigger('click')
      await flushPromises()
      expect(startDuplicateSearch).toHaveBeenLastCalledWith({ libraries: [2], within: false })
    })

    it('searches every library as all of them, within each when asked', async () => {
      vi.mocked(listDuplicates).mockResolvedValue({
        ...listing([group('g1')]),
        scope: { libraries: [], within: true, all: true },
      })
      const { wrapper } = mountIt()
      await flushPromises()
      expect(wrapper.text()).toContain('each library on its own')
      await button(wrapper, 'Search again').trigger('click')
      await flushPromises()
      expect(startDuplicateSearch).toHaveBeenLastCalledWith({ libraries: [], within: true })
    })

    it('lists the groups of one library when filtered', async () => {
      const { wrapper } = mountIt()
      await flushPromises()
      ;(wrapper.vm as unknown as { library: number }).library = 2
      await flushPromises()
      expect(listDuplicates).toHaveBeenLastCalledWith(expect.objectContaining({ library: 2 }))
    })

    it('says whose reach the copy kept is out of, and leaves it out of accepting all', async () => {
      const far = group('g1')
      far.songs[1]!.losingIfKept = ['ann']
      serve([far, group('g2')])
      const { wrapper, emit } = mountIt()
      await flushPromises()
      expect(wrapper.text()).toContain('Not visible to ann')
      await button(wrapper, 'Accept all suggestions').trigger('click')
      await flushPromises()
      const confirm = [...document.body.querySelectorAll('.v-overlay button')].find(
        (b) => b.textContent?.trim() === 'Accept all suggestions',
      ) as HTMLButtonElement
      confirm.click()
      await flushPromises()
      expect(resolveDuplicates).toHaveBeenCalledTimes(1)
      expect(resolveDuplicates).toHaveBeenCalledWith('g2', 'g2-a', expect.anything())
      expect(emit).toHaveBeenCalledWith(
        'toast',
        expect.objectContaining({ message: expect.stringContaining('One group left to decide') }),
      )
    })

    it('still searches every library when the list does not load', async () => {
      vi.mocked(listDuplicates).mockRejectedValue(new Error('timeout'))
      const { wrapper } = mountIt()
      await flushPromises()
      const start = button(wrapper, 'Find duplicates')
      expect(start.attributes('disabled')).toBeUndefined()
      await start.trigger('click')
      await flushPromises()
      expect(startDuplicateSearch).toHaveBeenLastCalledWith({ libraries: [], within: false })
    })

    it('does not take libraries gone since for every library', async () => {
      vi.mocked(listDuplicates).mockResolvedValue({
        ...listing([]),
        scope: { libraries: [], within: false, all: false },
      })
      const { wrapper } = mountIt()
      await flushPromises()
      expect(wrapper.text()).toContain('The libraries last searched are gone')
      expect(button(wrapper, 'Search again').attributes('disabled')).toBeDefined()
    })

    it('drops searching within once a single library is left', async () => {
      vi.mocked(listDuplicates).mockResolvedValue({
        ...listing([group('g1')]),
        scope: { libraries: [], within: true, all: true },
      })
      const { wrapper } = mountIt()
      await flushPromises()
      const vm = wrapper.vm as unknown as { picked: number[]; within: boolean }
      vm.picked = [1]
      await flushPromises()
      expect(vm.within).toBe(false)
      vm.picked = [1, 2]
      await flushPromises()
      expect(vm.within).toBe(false)
    })

    it('warns about the copy picked, and accepting all leaves it then', async () => {
      const far = group('g1')
      // The suggested copy is in reach; the other one is not.
      far.songs[0]!.losingIfKept = ['ann']
      serve([far])
      const { wrapper, emit } = mountIt()
      await flushPromises()
      expect(wrapper.text()).not.toContain('Not visible to ann')
      await wrapper.findAll('input[type="radio"]')[0]!.setValue(true)
      await flushPromises()
      expect(wrapper.text()).toContain('Not visible to ann')

      await button(wrapper, 'Accept all suggestions').trigger('click')
      await flushPromises()
      const confirm = [...document.body.querySelectorAll('.v-overlay button')].find(
        (b) => b.textContent?.trim() === 'Accept all suggestions',
      ) as HTMLButtonElement
      confirm.click()
      await flushPromises()
      expect(resolveDuplicates).not.toHaveBeenCalled()
      // Only what is left to decide: nothing was accepted to report.
      const messages = emit.mock.calls.map((call) => (call[1] as { message: string }).message)
      expect(messages).toEqual([expect.stringContaining('One group left to decide')])
    })

    it('leaves out groups out of reach on every page when accepting all', async () => {
      const far = group('g1')
      far.songs[1]!.losingIfKept = ['ann']
      serve([far, group('g2')], 1)
      const { wrapper } = mountIt()
      await flushPromises()
      await button(wrapper, 'Accept all suggestions').trigger('click')
      await flushPromises()
      const confirm = [...document.body.querySelectorAll('.v-overlay button')].find(
        (b) => b.textContent?.trim() === 'Accept all suggestions',
      ) as HTMLButtonElement
      confirm.click()
      await flushPromises()
      expect(resolveDuplicates).toHaveBeenCalledTimes(1)
      expect(resolveDuplicates).toHaveBeenCalledWith('g2', 'g2-a', expect.anything())
    })
  })
})
