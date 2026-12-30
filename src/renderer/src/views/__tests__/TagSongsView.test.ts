// An album taken apart: each song is recognised, chosen or put aside, and
// only what was decided gets written.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { saveBlob } from '@/services/download'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  findSongs,
  getAcoustId,
  listenToSongs,
  loadRelease,
  readTags,
  searchSong,
  type FoundSong,
  type HeardSounds,
  type ReleaseMatch,
  type SongAlbums,
  type SongFile,
  type SongOption,
  type TagFile,
} from '@/services/connect/tagging'
import {
  acceptSound,
  chooseForSound,
  getSoundCheck,
  listOtherSongs,
  type OtherSong,
  type SoundCheckStatus,
} from '@/services/connect/soundCheck'
import { bulkAlbum, bulkRun } from '@/services/connect/__tests__/bulkFixtures'
import { getBulkRun, settleBulk } from '@/services/connect/tagBulk'
import { forgetSounds } from '@/services/library/heardSounds'
import { listTidyVersions, type TidyLeft } from '@/services/connect/tidySteps'
import { forgetLookUps } from '@/services/library/songLookUps'
import { assignSongs } from '@/services/library/songAssigning'
import { fileName } from '@/services/library/tagEditing'
import { useAuthStore } from '@/stores/auth'
import { useSongAssignStore } from '@/stores/songAssign'
import { useSoundCheckStore } from '@/stores/soundCheck'
import SongAssignDetail from '@/components/tagging/SongAssignDetail.vue'
import SongAssignRow from '@/components/tagging/SongAssignRow.vue'
import SongThere from '@/components/tagging/SongThere.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import TagSongsView from '../TagSongsView.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  readTags: vi.fn(),
  listTagChanges: vi.fn().mockResolvedValue({ changes: [] }),
  getAcoustId: vi.fn(),
  listenToSongs: vi.fn(),
  loadRelease: vi.fn(),
  findSongs: vi.fn(),
  searchSong: vi.fn(),
  fetchEditionCover: vi.fn().mockResolvedValue(''),
}))
vi.mock('@/services/download', () => ({ saveBlob: vi.fn() }))
vi.mock('@/services/connect/ownLibrary', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/ownLibrary')>()),
  getOwnLibrarySettings: vi.fn().mockResolvedValue({}),
  listLibraries: vi.fn().mockResolvedValue([]),
}))
vi.mock('@/services/connect/soundCheck', () => ({
  acceptSound: vi.fn(),
  chooseForSound: vi.fn(),
  getSoundCheck: vi.fn(),
  listOtherSongs: vi.fn(),
}))
vi.mock('@/services/connect/tidySteps', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tidySteps')>()),
  listTidyVersions: vi.fn(),
}))
vi.mock('@/services/connect/tagBulk', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagBulk')>()),
  getBulkRun: vi.fn(),
  settleBulk: vi.fn(),
}))
vi.mock('@/services/library/songAssigning', async (importActual) => ({
  ...(await importActual<typeof import('@/services/library/songAssigning')>()),
  assignSongs: vi.fn(),
}))

const t = i18n.global.t

const fileOf = (id: string, albumId = 'al') =>
  ({
    id,
    albumId,
    path: `F/${id}.mp3`,
    duration: 200,
    revision: 'r',
    locked: '',
    fields: { title: [`Title ${id}`], album: ['Forever'] },
  }) as unknown as TagFile

const optionOf = (release: string, title = 'Song'): SongOption => ({
  title,
  artist: 'Artist',
  length: 200,
  track: 't',
  release,
  album: `Album ${release}`,
  albumArtist: 'Artist',
  date: '1999',
  types: ['Album'],
})

const songOf = (options: SongOption[], change: Partial<SongAlbums> = {}): SongAlbums => ({
  song: 'Artist - Song',
  by: 'Artist',
  entries: 3,
  fits: true,
  options,
  ...change,
})

const found = (songs: Record<string, FoundSong>) =>
  vi.mocked(findSongs).mockResolvedValue({ songs })

const sounds = Object.fromEntries(
  ['a', 'b', 'c'].map((id) => [id, { id, sure: true, songs: [] }]),
) as HeardSounds

let wrapper: VueWrapper

async function open(query = '', all = false, loose = false): Promise<void> {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<p />' } },
      { path: '/tools/:tool?', name: 'tools', component: { template: '<p />' } },
      { path: '/tools/albums/:id', name: 'tag-album', component: { template: '<p />' } },
      { path: '/tools/albums/:id/songs', name: 'tag-songs', component: TagSongsView },
    ],
  })
  await router.push(`/tools/albums/al/songs${query}`)
  wrapper = mount(TagSongsView, {
    props: { all, loose },
    global: {
      plugins: [createVuetify({ components, directives }), i18n, router],
      // The check has its own test (SoundCheckPanel.test.ts).
      stubs: { ListenButton: true, SoundCheckPanel: true },
    },
  })
  await flushPromises()
}

const row = (at: number) => wrapper.findAllComponents(SongAssignRow)[at]!
const detail = () => wrapper.findComponent(SongAssignDetail)
const show = (at: number) => row(at).find('[data-list-row]').trigger('click')

async function click(text: string, within: { findAll: VueWrapper['findAll'] } = wrapper) {
  await within
    .findAll('button')
    .find((b) => b.text().includes(text))!
    .trigger('click')
  await flushPromises()
}

/** One of the ways out below what is offered. */
async function except(text: string) {
  await detail().find('.song-detail__menu').trigger('click')
  await flushPromises()
  const items = [...document.querySelectorAll<HTMLElement>('.v-list-item')]
  items
    .filter((item) => item.textContent?.trim() === text)
    .at(-1)!
    .click()
  await flushPromises()
}

const filePick = (id: string) =>
  detail()
    .findComponent(SongThere)
    .findAll('button[aria-pressed]')
    .find((pick) => pick.text().includes(`B/${id}.mp3`))!

/** Keeps this file of the song shown, else the one it is about. */
async function keepFile(id: string = detail().props('file').id) {
  await filePick(id).trigger('click')
  await flushPromises()
}

/** Keeps all, with the one shown on another album. */
const keepAll = () =>
  except(t('tagging.single.keepAll', { file: fileName(detail().props('file').path) }))

const saveButton = (n: number) =>
  wrapper.findAll('button').find((b) => b.text() === t('tagging.single.save', { n }, n))

const assigned = () => vi.mocked(assignSongs).mock.calls.at(-1)![0]

beforeEach(() => {
  setActivePinia(createPinia())
  forgetSounds()
  forgetLookUps()
  useAuthStore().$patch({ isAdmin: true, health: { session_library_beside: true } as never })
  vi.mocked(readTags)
    .mockReset()
    .mockResolvedValue(['a', 'b', 'c'].map((id) => fileOf(id)))
  vi.mocked(getAcoustId).mockReset().mockResolvedValue({ state: 'linked' })
  vi.mocked(listenToSongs).mockReset().mockResolvedValue(sounds)
  vi.mocked(findSongs).mockReset()
  found({
    a: { clear: true, songs: [songOf([optionOf('r1'), optionOf('r2')])] },
    b: { clear: false, songs: [songOf([optionOf('r3')])] },
  })
  vi.mocked(searchSong).mockReset()
  vi.mocked(acceptSound).mockReset()
  vi.mocked(chooseForSound).mockReset()
  vi.mocked(listOtherSongs).mockReset()
  vi.mocked(listTidyVersions).mockReset().mockResolvedValue([])
  vi.mocked(getSoundCheck).mockReset().mockResolvedValue(undefined)
  vi.mocked(assignSongs)
    .mockReset()
    .mockResolvedValue({ written: ['a'], dropped: [], failed: {} })
})

afterEach(() => wrapper.unmount())

describe('TagSongsView', () => {
  it('tells files of the same name apart by their own', async () => {
    const twin = { title: ['Westerland'], artist: ['Die Ärzte'] }
    vi.mocked(readTags).mockResolvedValue([
      { ...fileOf('a'), fields: twin, duration: 595 },
      { ...fileOf('b'), fields: twin, duration: 288 },
      fileOf('c'),
    ])
    found({})
    await open()
    expect(row(0).text()).toContain('9:55 · a.mp3')
    expect(row(1).text()).toContain('4:48 · b.mp3')
    expect(row(2).text()).not.toContain('3:20')
  })

  it('suggests what there is no doubt about, and leaves the rest alone', async () => {
    await open()
    expect(row(0).text()).toContain('Album r1')
    expect(row(1).text()).toContain(t('tagging.single.open'))
    expect(row(2).text()).toContain(t('tagging.single.keep'))
    await saveButton(1)!.trigger('click')
    expect(assigned().files.map(({ id }) => id)).toEqual(['a'])
    expect(assigned().choices.a).toMatchObject({ kind: 'song', option: { release: 'r1' } })
  })

  it('is about the songs named in the address, else about the whole album', async () => {
    await open()
    expect(readTags).toHaveBeenLastCalledWith({ albums: ['al'] })
    wrapper.unmount()
    await open('?song=a&song=b')
    expect(readTags).toHaveBeenLastCalledWith({ songs: ['a', 'b'] })
  })

  it('takes another album, or no tags at all, when told to', async () => {
    await open()
    await show(0)
    await click('Album r2', detail())
    await show(2)
    await except(t('tagging.single.unknown'))
    await saveButton(2)!.trigger('click')
    expect(assigned().choices).toMatchObject({
      a: { kind: 'song', option: { release: 'r2' } },
      c: { kind: 'clear' },
    })
  })

  it('shows the first song to decide on, and stays at one somebody is at', async () => {
    await open()
    expect(detail().props('file').id).toBe('b')
    await click('Album r3', detail())
    expect(detail().props('file').id).toBe('b')
  })

  it('takes the album of another song with it, unless something speaks against that', async () => {
    found({
      a: {
        clear: true,
        one: true,
        songs: [
          songOf([optionOf('r1')]),
          songOf([optionOf('r5', 'Other')], { song: 'Artist - Other' }),
          songOf([optionOf('r6', 'Third')], { song: 'Artist - Third', fits: false }),
        ],
      },
    })
    await open()
    await except(t('tagging.single.searchOther'))
    await click('Artist - Other', detail())
    expect(row(0).props('choice')).toMatchObject({ option: { release: 'r5' } })
    await click('Artist - Third', detail())
    expect(row(0).props('choice')).toEqual({ kind: 'open' })
    expect(detail().text()).toContain('Album r6')
    expect(saveButton(1)).toBeUndefined()
  })

  it('says what completes an album there and what would be there twice', async () => {
    const there = (double: string) => ({ there: { songs: 3, of: 12, double } })
    found({
      a: { clear: true, songs: [songOf([{ ...optionOf('r1'), ...there('') }])] },
      b: {
        clear: false,
        songs: [songOf([{ ...optionOf('r3'), ...there('F/old.mp3') }], { fits: false })],
      },
    })
    await open()
    expect(row(0).text()).toContain(t('tagging.single.completes'))
    expect(detail().text()).toContain(t('tagging.single.twice', { file: 'old.mp3' }))
    expect(wrapper.text()).toContain(t('tagging.single.sum.open', { n: 1 }, 1))
    await click('Album r3', detail())
    expect(row(1).text()).toContain(t('tagging.single.double'))
    expect(wrapper.text()).toContain(t('tagging.single.sum.double', { n: 1 }, 1))
    await show(0)
    expect(detail().text()).toContain(t('tagging.match.completes', { n: 3, total: 12 }))
  })

  it('shows the tracks of an album without choosing it, asked for only then', async () => {
    const track = (id: string, title: string) => ({ id, title, disc: 1, number: '1', artist: 'A' })
    vi.mocked(loadRelease).mockResolvedValue({
      release: { artist: 'A', label: 'Harbour Records' },
      tracks: [track('t', 'Song'), track('u', 'Lanterns')],
      there: { u: { id: 'x' } },
    } as unknown as ReleaseMatch)
    await open()
    expect(loadRelease).not.toHaveBeenCalled()
    await detail()
      .find(`[title="${t('tagging.single.tracks')}"]`)
      .trigger('click')
    await flushPromises()
    expect(loadRelease).toHaveBeenCalledWith(
      expect.objectContaining({ release: 'r3', chosen: { b: 't' } }),
    )
    expect(detail().text()).toContain('Harbour Records')
    const tracks = detail().findAll('ol li')
    expect(tracks.map((one) => one.attributes('aria-current'))).toEqual(['true', undefined])
    const ticked = tracks.map((one) => one.find(`[title="${t('tagging.fit.say.there')}"]`).exists())
    expect(ticked).toEqual([false, true])
    expect(row(1).props('choice')).toEqual({ kind: 'open' })
  })

  it('finds a song by its name where nobody knows its sound', async () => {
    const typed = songOf([optionOf('r9', 'Typed')], { song: 'Artist - Typed', entries: 0 })
    vi.mocked(searchSong).mockResolvedValue({ songs: [typed], musicbrainz: true })
    await open()
    await show(2)
    const [artist, title] = detail().findAll('input')
    expect(title!.element.value).toBe('Title c')
    await artist!.setValue('Artist')
    await title!.setValue('Typed')
    await detail().find('form').trigger('submit')
    await flushPromises()
    expect(searchSong).toHaveBeenCalledWith({
      artist: 'Artist',
      title: 'Typed',
      duration: 200,
      file: 'c',
    })
    // Still there after a look at another song.
    await show(0)
    await show(2)
    await click('Album r9', detail())
    expect(saveButton(2)).toBeDefined()
  })

  it.each([true, false])('says when only the shops answered (%s)', async (musicbrainz) => {
    const typed = songOf([{ ...optionOf('deezer:9', 'Typed'), source: 'deezer' }], {
      song: 'Artist - Typed',
      entries: 0,
    })
    vi.mocked(searchSong).mockResolvedValue({ songs: [typed], musicbrainz })
    await open()
    await show(2)
    await detail().find('form').trigger('submit')
    await flushPromises()
    expect(detail().text()).toContain(t('tagging.single.from.deezer'))
    expect(detail().text().includes(t('tagging.single.onlyShops'))).toBe(!musicbrainz)
    await click('Album deezer:9', detail())
    expect(saveButton(2)).toBeDefined()
  })

  it('drops a song that went into the trash', async () => {
    const asked = vi.fn()
    emitter.on('deleteSongs', asked)
    await open()
    await show(2)
    await except(t('tagging.single.toTrash'))
    expect(asked).toHaveBeenCalledWith({ songs: ['c'], name: 'Title c' })
    expect(wrapper.findAllComponents(SongAssignRow)).toHaveLength(3)
    emitter.emit('songsDeleted', { songs: ['c'], albums: [] })
    await flushPromises()
    expect(wrapper.findAllComponents(SongAssignRow)).toHaveLength(2)
    emitter.off('deleteSongs', asked)
  })

  it('leads on to moving the files, by the albums they are in now', async () => {
    const renaming = vi.fn()
    emitter.on('renameFiles', renaming)
    await open()
    vi.mocked(readTags).mockResolvedValue([fileOf('a', 'new'), fileOf('b'), fileOf('c')])
    await saveButton(1)!.trigger('click')
    await flushPromises()
    expect(row(0).text()).toContain(t('tagging.written'))
    await click(t('tagging.rename.menu'))
    expect(renaming).toHaveBeenCalledWith({ albums: ['new'], name: 'Forever' })
    emitter.off('renameFiles', renaming)
  })

  it('says at the song why it was not changed, and can try again', async () => {
    const error = new ConnectApiError('x', { detail: 'changed' })
    vi.mocked(assignSongs).mockResolvedValue({ written: [], dropped: [], failed: { a: error } })
    await open()
    await saveButton(1)!.trigger('click')
    await flushPromises()
    await show(0)
    expect(detail().text()).toContain(t('tagging.refused.changed'))
    expect(saveButton(1)!.attributes('disabled')).toBeUndefined()
  })

  it('asks for the AcoustID key first, and goes on with it', async () => {
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'unlinked' })
    await open()
    expect(listenToSongs).not.toHaveBeenCalled()
    vi.mocked(getAcoustId).mockResolvedValue({ state: 'linked' })
    wrapper.findComponent(TagAcoustId).vm.$emit('update:link', { state: 'linked' })
    await flushPromises()
    expect(row(0).text()).toContain('Album r1')
  })

  it('still lets songs be chosen when AcoustID or MusicBrainz is away', async () => {
    vi.mocked(findSongs).mockRejectedValueOnce(
      new ConnectApiError('x', { detail: 'musicbrainz_unreachable' }),
    )
    await open()
    expect(wrapper.text()).toContain(t('tagging.refused.musicbrainz_unreachable'))
    expect(wrapper.findAllComponents(SongAssignRow)).toHaveLength(3)
    await click(t('common.retry'))
    expect(row(0).text()).toContain('Album r1')
  })

  describe('about all loose songs of a run', () => {
    const loose = (id: string, songs = 1) =>
      bulkAlbum(id, { name: '[standalone recordings]', state: 'none', release: '', songs })
    /** Which songs the library has, by album. */
    let there: Record<string, string[]>

    beforeEach(() => {
      there = { u: ['a'], v: ['b', 'c'] }
      vi.mocked(settleBulk).mockReset().mockResolvedValue(null)
      const run = bulkRun([loose('u'), bulkAlbum('real'), loose('v', 2)])
      vi.mocked(getBulkRun).mockReset().mockResolvedValue(run)
      vi.mocked(readTags).mockImplementation(async ({ songs, albums }) => {
        const files = Object.entries(there).flatMap(([album, ids]) =>
          ids
            .filter((id) => albums?.includes(album) || songs?.includes(id))
            .map((id) => fileOf(id, album)),
        )
        if (!files.length) throw new ConnectApiError('gone', {}, 404)
        return files
      })
    })
    const ids = () => wrapper.findAllComponents(SongAssignRow).map((r) => r.props('file').id)

    it('has them in one list, whatever they were filed under', async () => {
      found(
        Object.fromEntries(
          ['a', 'b', 'c'].map((id) => [id, { clear: true, songs: [songOf([optionOf('r1')])] }]),
        ),
      )
      await open('', false, true)
      expect(ids()).toEqual(['a', 'b', 'c'])
      expect(saveButton(3)).toBeDefined()
      expect(chooseForSound).not.toHaveBeenCalled()
    })

    it('shows those no album is known for apart, so that none seems to be missing', async () => {
      found({ a: { clear: true, songs: [songOf([optionOf('r1')])] } })
      await open('', false, true)
      const chip = wrapper
        .findAllComponents({ name: 'VChip' })
        .find((one) => one.text().includes(t('tagging.single.groups.none')))!
      expect(chip.text()).toContain('2')
      await chip.trigger('click')
      expect(ids()).toEqual(['b', 'c'])
    })

    it('puts an album aside that has no songs left, and says when none has', async () => {
      there = {}
      await open('', false, true)
      expect(settleBulk).toHaveBeenCalledWith(['u', 'v'])
      expect(wrapper.text()).toContain(t('tagging.bulk.looseNone'))
    })

    it('puts an album aside once its songs were written onto others', async () => {
      await open('', false, true)
      expect(settleBulk).not.toHaveBeenCalled()
      there = { new: ['a'], v: ['b', 'c'] }
      await click(t('tagging.single.save', { n: 1 }, 1))
      expect(settleBulk).toHaveBeenCalledWith(['u'])
    })

    it('goes on with the next albums, no more songs at once than are looked up', async () => {
      const many = Array.from({ length: 40 }, (_, n) => `s${n}`)
      there = { u: many, v: ['b', 'c'], w: many.map((id) => `w${id}`) }
      vi.mocked(getBulkRun).mockResolvedValue(
        bulkRun([loose('u', 40), loose('v', 2), loose('w', 40)]),
      )
      await open('', false, true)
      const asked = vi
        .mocked(readTags)
        .mock.calls.flatMap(([{ albums }]) => (albums ? [albums] : []))
      expect(asked).toEqual([['u', 'v'], ['w']])
      expect(findSongs).toHaveBeenCalledTimes(2)
    })

    it('says so where the run cannot be read', async () => {
      vi.mocked(getBulkRun).mockRejectedValue(new Error('away'))
      await open('', false, true)
      expect(wrapper.find('[role="alert"]').exists()).toBe(true)
    })
  })

  it('has a group for files with the tags of another one, and says which that is', async () => {
    const rival = { id: 'x', path: 'F/x.mp3', sure: true, alike: false }
    vi.mocked(listOtherSongs).mockResolvedValue([
      { id: 'a', rival },
      { id: 'b', rival: { ...rival, sure: false } },
      { id: 'c' },
    ] as OtherSong[])
    await open('', true)
    expect(vi.mocked(findSongs).mock.calls[0]![3]).toEqual({ a: true, b: false })
    await wrapper
      .findAll('.v-chip')
      .find((chip) => chip.text().includes(t('tagging.single.groups.rival')))!
      .trigger('click')
    await flushPromises()
    expect(wrapper.findAllComponents(SongAssignRow).map((r) => r.props('file').id)).toEqual([
      'a',
      'b',
    ])
    // They may be one song twice after all.
    expect(wrapper.find('a[href="/tools/duplicates"]').exists()).toBe(true)
    await show(0)
    expect(detail().text()).toContain(t('tools.sound.rival.theirs'))
    expect(detail().text()).toContain('F/x.mp3')
    await show(1)
    expect(detail().text()).toContain(t('tools.sound.rival.either'))
    // Its tags may be right, so they are not struck out.
    expect(detail().find('.song-detail__title--wrong').exists()).toBe(false)
  })

  describe('about every song that sounds like another one', () => {
    const copy = (id: string, change: Partial<SongFile> = {}): SongFile => ({
      id,
      title: 'Song',
      artist: 'Artist',
      album: 'Best',
      path: `B/${id}.mp3`,
      library: 'Music',
      format: 'MP3',
      bitrate: 128,
      duration: 200,
      tags: 'right',
      worse: false,
      losing: [],
      ...change,
    })
    /** Song `id` with wrong tags, worse than `x`, which has the right ones. */
    const twice = (id: string, others = [copy('x')], best = 'x', mine: Partial<SongFile> = {}) => {
      const files = [copy(id, { tags: 'wrong', worse: best !== id, ...mine }), ...others]
      return { clear: true, songs: [songOf([optionOf('r1')])], elsewhere: { files, best } }
    }
    const wrong = (id: string, change: Partial<SongFile> = {}) =>
      copy(id, { tags: 'wrong', ...change })
    const group = (key: string) =>
      wrapper
        .findAllComponents({ name: 'VChip' })
        .find((chip) => chip.text().includes(t(`tagging.single.groups.${key}`)))!
        .trigger('click')
    const rows = () => wrapper.findAllComponents(SongAssignRow).map((r) => r.props('file').id)
    const openAll = async (
      ids: string[],
      kept: Record<string, unknown> = {},
      albumOf: (id: string) => string = () => '',
    ) => {
      const songs = ids.map((id) => ({ id, choice: kept[id], albumId: albumOf(id) }) as OtherSong)
      vi.mocked(listOtherSongs).mockResolvedValue(songs)
      vi.mocked(readTags).mockImplementation(async ({ songs }) => songs!.map((id) => fileOf(id)))
      vi.mocked(listenToSongs).mockImplementation(async (songs) =>
        Object.fromEntries(songs.map((id) => [id, { id, sure: true, songs: [] }])),
      )
      await open('', true)
    }
    const doubtful: FoundSong = { clear: false, songs: [songOf([optionOf('r3')])] }

    it('parts them into what is clear, what is there already and what is to be chosen', async () => {
      found({
        a: { clear: true, songs: [songOf([optionOf('r1')])] },
        b: twice('b'),
        c: doubtful,
      })
      await openAll(['a', 'b', 'c', 'd'])
      expect(rows()).toEqual(['a'])
      expect(saveButton(1)).toBeDefined()
      await group('there')
      expect(rows()).toEqual(['b'])
      expect(detail().text()).toContain('B/x.mp3')
      await group('open')
      expect(rows()).toEqual(['c', 'd'])
    })

    it.each([
      ['the same library', 'Music', false],
      ['two libraries', 'Kids', true],
    ])('names the library of files in %s: %s, %s', async (_, library, named) => {
      found({ a: twice('a', [copy('x', { library })]) })
      await openAll(['a'])
      await group('there')
      expect(detail().text().includes('Music')).toBe(named)
      expect(detail().text().includes('Kids')).toBe(named)
    })

    it('keeps the best of every song at once, where nobody has to look', async () => {
      const unclear = { ...twice('d', [wrong('y')], 'y'), clear: false }
      found({
        a: twice('a', [copy('x', { worse: true })], 'a'),
        b: twice('b'),
        c: twice('c', [copy('x', { losing: ['ann'] })]),
        d: unclear,
      })
      await openAll(['a', 'b', 'c', 'd'])
      expect(rows()).toEqual(['a', 'b', 'c', 'd'])
      expect(saveButton(0)!.attributes('disabled')).toBeDefined()
      await click(t('tagging.single.keepBetter', { n: 2 }, 2))
      // The others are for somebody to look at.
      expect(wrapper.text()).not.toContain(t('tagging.single.keepBetter', { n: 2 }, 2))
      expect(row(0).props('choice')).toMatchObject({ kind: 'one', keep: 'a' })
      expect(row(1).props('choice')).toMatchObject({ kind: 'one', keep: 'x' })
      expect(row(2).props('choice').kind).toBe('there')
      expect(row(3).props('choice').kind).toBe('there')
      expect(chooseForSound).toHaveBeenCalledTimes(2)
    })

    it('has a file with the tags of another one among those there twice, one by one', async () => {
      found({ a: twice('a'), b: twice('b'), c: doubtful })
      await openAll(['a', 'b', 'c'])
      wrapper.unmount()
      const rival = { id: 'z', path: 'F/z.mp3', sure: true, alike: false }
      vi.mocked(listOtherSongs).mockResolvedValue([
        { id: 'a', rival },
        { id: 'b' },
        { id: 'c', rival },
      ] as OtherSong[])
      await open('', true)
      await group('rival')
      expect(rows()).toEqual(['c'])
      await group('there')
      expect(rows()).toEqual(['a', 'b'])
      await click(t('tagging.single.keepBetter', { n: 1 }, 1))
      expect(row(0).props('choice').kind).toBe('there')
      expect(row(1).props('choice')).toMatchObject({ kind: 'one', keep: 'x' })
    })

    it('does not throw a file with the tags of another one away with the best of a song', async () => {
      // Both are listed, and only one has the tags of another file.
      found({ a: twice('a', [copy('b')], 'b'), b: twice('b', [copy('a')], 'b') })
      await openAll(['a', 'b'])
      wrapper.unmount()
      vi.mocked(listOtherSongs).mockResolvedValue([
        { id: 'a', rival: { id: 'z', path: 'F/z.mp3', sure: true, alike: false } },
        { id: 'b' },
      ] as OtherSong[])
      await open('', true)
      await group('there')
      expect(wrapper.text()).not.toContain(t('tagging.single.keepBetter', { n: 1 }, 1))
    })

    it('knows a file with the tags of another one from the library too', async () => {
      // Of loose songs, and of a file that is not listed itself.
      found({ a: twice('a', [copy('x', { rival: true })]), b: twice('b') })
      await openAll(['a', 'b'])
      await group('there')
      await click(t('tagging.single.keepBetter', { n: 1 }, 1))
      expect(row(0).props('choice').kind).toBe('there')
      expect(row(1).props('choice').kind).toBe('one')
    })

    it('completes an album rather than calling the song one too many', async () => {
      const there = { songs: 3, of: 12, double: '' }
      const songs = [songOf([{ ...optionOf('r1'), there }])]
      found({ a: { ...twice('a'), songs }, b: { ...twice('b', [wrong('c')]), songs } })
      await openAll(['a', 'b'])
      expect(rows()).toEqual(['a'])
      expect(row(0).props('choice')).toMatchObject({ kind: 'song', option: { release: 'r1' } })
      // Two with wrong tags would both be put onto it.
      await group('there')
      expect(rows()).toEqual(['b'])
    })

    it('goes on once the file to stay is clicked, and saves it like that', async () => {
      found({ a: twice('a'), b: twice('b'), c: twice('c') })
      await openAll(['a', 'b', 'c'])
      expect(detail().text()).not.toContain('Album r1')
      await keepFile('x')
      expect(detail().props('file').id).toBe('b')
      await keepFile()
      expect(detail().props('file').id).toBe('c')
      // Changing one's mind is no reason to leave the song.
      await show(0)
      await keepFile()
      await keepFile('x')
      expect(detail().props('file').id).toBe('a')
      await click(t('tagging.single.save', { n: 1 }, 1))
      expect(assigned().files.map(({ id }) => id)).toEqual(['a', 'b'])
      expect(assigned().choices).toMatchObject({
        a: { kind: 'one', keep: 'x' },
        b: { kind: 'one', keep: 'b' },
      })
    })

    it('decides once for all files of a song in the list', async () => {
      const files = (id: string, other: string) => twice(id, [wrong(other), copy('x')])
      found({ a: files('a', 'b'), b: files('b', 'a'), c: twice('c') })
      await openAll(['a', 'b', 'c'])
      await keepFile('x')
      expect(row(1).props('choice')).toMatchObject({ kind: 'one', keep: 'x' })
      expect(detail().props('file').id).toBe('c')
      expect(chooseForSound).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).toContain(t('tagging.single.dropN', { n: 2 }, 2))
      // One that gets an album of its own does not go with the others.
      await show(1)
      await keepAll()
      expect(row(0).props('choice')).toMatchObject({ kind: 'one', keep: 'x' })
      await click(t('tagging.single.dropN', { n: 1 }, 1))
      const { a } = assigned().choices
      expect(a!.kind === 'one' && a!.files.map(({ id }) => id)).toEqual(['a', 'x'])
    })

    it('throws no file away that is to stay, with or without an album for it', async () => {
      const double = { songs: 3, of: 3, double: 'B/x.mp3' }
      const songs = [songOf([{ ...optionOf('r1'), there: double }])]
      const files = (id: string, other: string) => ({
        ...twice(id, [wrong(other), copy('x')]),
        clear: false,
        songs,
      })
      const all = { a: files('a', 'b'), b: files('b', 'a') }
      found(all)
      await openAll(['a', 'b'])
      await keepFile('x')
      await show(1)
      await keepAll()
      expect(row(1).props('choice').kind).toBe('open')
      const kept = Object.fromEntries(vi.mocked(chooseForSound).mock.calls) as Record<
        string,
        object
      >
      await show(0)
      expect(detail().text().split(t('tagging.single.stays'))).toHaveLength(3)
      const drops = () => {
        const { a } = assigned().choices
        return a!.kind === 'one' && a!.files.map(({ id }) => id)
      }
      await click(t('tagging.single.dropN', { n: 1 }, 1))
      expect(drops()).toEqual(['a', 'x'])
      // Nor another time.
      wrapper.unmount()
      vi.mocked(assignSongs).mockClear()
      found(all)
      await openAll(['a', 'b'], kept)
      await click(t('tagging.single.dropN', { n: 1 }, 1))
      expect(drops()).toEqual(['a', 'x'])
    })

    it('has a song know of the files that were only found with another one', async () => {
      const there = { songs: 3, of: 12, double: '' }
      const alone = { clear: true, songs: [songOf([{ ...optionOf('r1'), there }])] }
      found({ a: twice('a', [wrong('b'), copy('x')]), b: alone })
      await openAll(['a', 'b'])
      expect(rows()).toEqual(['a', 'b'])
      await keepFile('x')
      expect(row(1).props('choice')).toMatchObject({ kind: 'one', keep: 'x' })
      await click(t('tagging.single.dropN', { n: 2 }, 2))
      expect(Object.values(assigned().choices).map(({ kind }) => kind)).toEqual(['one', 'one'])
    })

    it('counts a song until its album is chosen too', async () => {
      found({ a: { ...twice('a', [wrong('z')], 'a'), clear: false } })
      await openAll(['a'])
      const chip = () =>
        wrapper.findAll('.v-chip').find((c) => c.text().includes(t('tagging.single.groups.there')))!
      await keepFile()
      expect(chip().text()).toContain('1')
      await click('Album r1', detail())
      expect(chip().text()).toContain('0')
    })

    it('asks anew for the others once the one kept goes its own way', async () => {
      const files = (id: string, other: string) => twice(id, [wrong(other), copy('x')])
      found({ a: files('a', 'b'), b: files('b', 'a') })
      await openAll(['a', 'b'])
      await keepFile()
      expect(row(1).props('choice')).toMatchObject({ kind: 'one', keep: 'a' })
      await show(0)
      await keepAll()
      expect(row(1).props('choice').kind).toBe('there')
    })

    it('has the album chosen too where no file has the right tags', async () => {
      const two = (id: string, other: string) => ({
        ...twice(id, [wrong(other)], id),
        clear: false,
        songs: [songOf([optionOf('r1'), optionOf('r2')])],
      })
      found({ a: two('a', 'b'), b: two('b', 'a'), c: two('c', 'z') })
      await openAll(['a', 'b', 'c'])
      expect(detail().text()).toContain(t('tagging.single.noneRight'))
      expect(detail().text()).not.toContain('Album r2')
      await keepFile('b')
      expect(detail().props('file').id).toBe('a')
      expect(saveButton(0)!.attributes('disabled')).toBeDefined()
      await click('Album r2', detail())
      expect(row(1).props('choice')).toMatchObject({ keep: 'b', option: { release: 'r2' } })
      expect(detail().props('file').id).toBe('c')
      await click(t('tagging.single.save', { n: 1 }, 1))
      expect(assigned().files.map(({ id }) => id)).toEqual(['a', 'b'])
    })

    it('lets all files stay, this one on an album without the song', async () => {
      const there = { songs: 3, of: 3, double: 'B/x.mp3' }
      const songs = [songOf([{ ...optionOf('r1'), there }, optionOf('r2')])]
      found({ a: { ...twice('a'), clear: false, songs }, b: { ...twice('b'), songs: [] } })
      await openAll(['a', 'b'])
      await keepAll()
      expect(row(0).props('choice')).toMatchObject({ kind: 'song', option: { release: 'r2' } })
      await show(1)
      await keepAll()
      expect(detail().find('form').exists()).toBe(true)
    })

    it('lets a file that cannot be written go, but not stay', async () => {
      found({ a: twice('a') })
      vi.mocked(listOtherSongs).mockResolvedValue([{ id: 'a' } as OtherSong])
      vi.mocked(readTags).mockResolvedValue([{ ...fileOf('a'), locked: 'read_only' }])
      await open('', true)
      expect(filePick('a').attributes('disabled')).toBeDefined()
      await keepFile('x')
      expect(row(0).props('choice')).toMatchObject({ kind: 'one', keep: 'x' })
      await click(t('tagging.single.dropN', { n: 1 }, 1))
      expect(assigned().files.map(({ id }) => id)).toEqual(['a'])
    })

    it('settles a song with the album that was suggested along with it', async () => {
      const other = songOf([optionOf('r5')], { song: 'Artist - Other' })
      const two = { clear: false, songs: [songOf([optionOf('r3')]), other] }
      found({ a: two, b: two, c: two })
      await openAll(['a', 'b', 'c'])
      await click('Artist - Other', detail())
      expect(detail().text()).toContain(t('tagging.single.chosenHint'))
      await click('Album r5', detail())
      expect(detail().props('file').id).toBe('b')
      await click('Artist - Other', detail())
      await click(t('tagging.single.next'), detail())
      expect(detail().props('file').id).toBe('c')
      expect(saveButton(2)).toBeDefined()
    })

    it('goes on to the next song once one is settled, not when only the song is', async () => {
      const other = songOf([optionOf('r5')], { song: 'Artist - Other' })
      const two = { clear: false, songs: [songOf([optionOf('r3')]), other] }
      found({ a: two, b: two, c: two })
      await openAll(['a', 'b', 'c'])
      await show(1)
      await click('Artist - Other', detail())
      expect(detail().props('file').id).toBe('b')
      await show(2)
      await click('Album r3', detail())
      expect(detail().props('file').id).toBe('a')
    })

    it('offers other songs only where there is a doubt, or when asked to', async () => {
      const other = songOf([optionOf('r5')], { song: 'Artist - Other' })
      const songs = [songOf([optionOf('r3')]), other]
      found({ a: { clear: true, one: true, songs }, b: { clear: false, songs } })
      await openAll(['a', 'b'])
      await group('open')
      expect(detail().text()).toContain('Artist - Other')
      await group('clear')
      expect(detail().text()).not.toContain('Artist - Other')
      await except(t('tagging.single.searchOther'))
      expect(detail().find('form').exists()).toBe(true)
      await click('Artist - Other', detail())
      await click('Album r5', detail())
      expect(row(0).props('choice')).toMatchObject({ option: { release: 'r5' } })
    })

    it('leaves files of another length to the user, and shows the lengths', async () => {
      found({
        a: twice('a', [copy('x', { duration: 204 })]),
        b: twice('b', [copy('y', { duration: 202 })], 'y'),
      })
      await openAll(['a', 'b'])
      expect(detail().text()).toContain('3:24')
      await click(t('tagging.single.keepBetter', { n: 1 }, 1))
      expect(row(0).props('choice').kind).toBe('there')
      expect(row(1).props('choice')).toMatchObject({ kind: 'one', keep: 'y' })
    })

    it('tells files of the same name apart by their whole path', async () => {
      const there = [copy('x', { path: 'One/Best/a.mp3' }), copy('y', { path: 'Two/Best/a.mp3' })]
      found({ a: twice('a', there) })
      await openAll(['a'])
      expect(detail().text()).toContain('One/Best/a.mp3')
      expect(detail().text()).toContain('Two/Best/a.mp3')
    })

    it('takes a song whose tags are right off the list for good, and back', async () => {
      found({ a: doubtful, b: doubtful })
      await openAll(['a', 'b'])
      await except(t('tagging.single.tagsRight'))
      expect(acceptSound).toHaveBeenLastCalledWith(['a'], true)
      await show(0)
      await click('Album r3', detail())
      expect(acceptSound).toHaveBeenLastCalledWith(['a'], false)
    })

    it('goes on with what was chosen another time', async () => {
      const there = { songs: 3, of: 12, double: '' }
      found({
        a: { clear: false, songs: [songOf([optionOf('r3'), { ...optionOf('r4'), there }])] },
        b: doubtful,
        c: doubtful,
      })
      const chosen = (release: string) => ({ kind: 'song', option: optionOf(release, 'Typed') })
      vi.mocked(readTags).mockImplementation(async ({ songs }) => songs!.map((id) => fileOf(id)))
      await openAll(['a', 'b', 'c'], { a: chosen('r4'), b: chosen('r9'), c: { kind: 'other' } })
      // With what the library has of it by now.
      expect(row(0).props('choice')).toMatchObject({ option: { release: 'r4', there } })
      expect(row(2).props('choice')).toEqual({ kind: 'open' })
      // Found by its name then, and still to be seen among the albums.
      await show(1)
      expect(detail().text()).toContain('Album r9')
      expect(saveButton(2)).toBeDefined()
    })

    it('forgets which file was to stay once there are others', async () => {
      found({ a: twice('a'), b: twice('b') })
      const kept = (...ids: string[]) => ({
        kind: 'one',
        keep: 'x',
        files: ids.map((id) => ({ id })),
      })
      await openAll(['a', 'b'], { a: kept('x', 'a'), b: kept('x', 'b', 'z') })
      const { files } = twice('a').elsewhere
      expect(row(0).props('choice')).toEqual({ kind: 'one', keep: 'x', files })
      expect(row(1).props('choice').kind).toBe('there')
    })

    it('keeps what is chosen, and says so when that fails', async () => {
      const said = vi.fn()
      emitter.on('toast', said)
      found({ a: doubtful, b: doubtful })
      await openAll(['a', 'b'])
      await click('Album r3', detail())
      expect(chooseForSound).toHaveBeenLastCalledWith(
        'a',
        expect.objectContaining({ kind: 'song', option: optionOf('r3') }),
      )
      vi.mocked(chooseForSound).mockRejectedValue(new Error('away'))
      await except(t('tagging.single.unknown'))
      expect(row(1).props('choice')).toEqual({ kind: 'open' })
      expect(said).toHaveBeenCalledOnce()
      emitter.off('toast', said)
    })

    const status = (other: number) =>
      ({ songs: 5000, checked: 5000, other, unknown: 0, unreadable: 0 }) as SoundCheckStatus
    const toRefresh = () =>
      wrapper.findAll('button').filter((b) => b.text() === t('tools.sound.refresh'))

    it('adds what the check finds meanwhile only when asked, and keeps the rest', async () => {
      found({ a: doubtful, b: doubtful, c: doubtful })
      vi.mocked(getSoundCheck).mockResolvedValue(status(2))
      await openAll(['a', 'b'])
      expect(toRefresh()).toHaveLength(0)
      // Off the list, which leaves nothing new to be shown.
      vi.mocked(acceptSound).mockResolvedValue(status(1))
      await except(t('tagging.single.tagsRight'))
      expect(toRefresh()).toHaveLength(0)

      vi.mocked(getSoundCheck).mockResolvedValue(status(2))
      vi.mocked(listOtherSongs).mockResolvedValue([{ id: 'b' }, { id: 'c' }] as OtherSong[])
      await useSoundCheckStore().load()
      await flushPromises()
      expect(rows()).toEqual(['a', 'b'])
      await toRefresh()[0]!.trigger('click')
      await flushPromises()
      expect(rows()).toEqual(['a', 'b', 'c'])
      expect(row(0).props('choice')).toEqual({ kind: 'keep' })
      expect(toRefresh()).toHaveLength(0)
    })

    it('says that there are more than one answer holds, and leads to them', async () => {
      vi.mocked(getSoundCheck).mockResolvedValue(status(1500))
      vi.mocked(findSongs).mockRejectedValue(new Error('away')) // A thousand rows take seconds.
      await openAll(Array.from({ length: 1000 }, (_, i) => String(i)))
      expect(wrapper.text()).toContain(t('tools.sound.cut', { n: '1,000', of: '1,500' }))
      expect(toRefresh()).toHaveLength(0)
      vi.mocked(getSoundCheck).mockResolvedValue(status(1499))
      emitter.emit('songsDeleted', { songs: ['1'], albums: [], artists: [] } as never)
      await flushPromises()
      await click(t('common.retry'))
      expect(toRefresh()).toHaveLength(1)
      // connect takes no more than a thousand.
      const more = Array.from({ length: 1000 }, (_, i) => ({ id: String(i + 2) }) as OtherSong)
      vi.mocked(listOtherSongs).mockResolvedValue([{ id: 'new' } as OtherSong, ...more])
      await toRefresh()[0]!.trigger('click')
      await flushPromises()
      expect(vi.mocked(findSongs).mock.lastCall![2]).toHaveLength(1000)
    })

    it('counts what was written as off the list, and as being where it is now', async () => {
      found({ a: { clear: true, songs: [songOf([optionOf('r1')])] }, b: doubtful, c: doubtful })
      vi.mocked(getSoundCheck).mockResolvedValue(status(2))
      await openAll(['a', 'b'])
      vi.mocked(getSoundCheck).mockResolvedValue(status(1))
      await saveButton(1)!.trigger('click')
      await flushPromises()
      expect(toRefresh()).toHaveLength(0)
      // One new, which makes as many as at first.
      vi.mocked(getSoundCheck).mockResolvedValue(status(2))
      vi.mocked(listOtherSongs).mockResolvedValue([{ id: 'b' }, { id: 'c' }] as OtherSong[])
      await useSoundCheckStore().load()
      await flushPromises()
      await toRefresh()[0]!.trigger('click')
      await flushPromises()
      expect(vi.mocked(findSongs).mock.lastCall![2]).toEqual(['b', 'c'])
    })

    it('keeps the last of several choices, and both halves of one or neither', async () => {
      found({ a: doubtful })
      await openAll(['a'])
      let through = () => {}
      vi.mocked(chooseForSound).mockImplementationOnce(() => new Promise((ok) => (through = ok)))
      await click('Album r3', detail())
      await except(t('tagging.single.unknown'))
      expect(chooseForSound).toHaveBeenCalledTimes(1)
      through()
      await flushPromises()
      expect(chooseForSound).toHaveBeenLastCalledWith('a', { kind: 'clear' })
      vi.mocked(acceptSound).mockRejectedValue(new Error('away'))
      await except(t('tagging.single.tagsRight'))
      expect(row(0).props('choice')).toEqual({ kind: 'clear' })
      expect(chooseForSound).toHaveBeenLastCalledWith('a', { kind: 'clear' })
    })

    it('leads to the album of a song, and is back at the song afterwards', async () => {
      found({ a: { clear: true, songs: [songOf([optionOf('r1')])] }, b: doubtful, c: doubtful })
      await openAll(['a', 'b', 'c'])
      await group('open')
      await show(1)
      expect(detail().find('a').attributes('href')).toBe('/tools/albums/al')
      wrapper.unmount()
      await openAll(['a', 'b', 'c'])
      expect(detail().props('file').id).toBe('c')
    })

    it('says that nothing sounds different only once something was checked', async () => {
      vi.mocked(getSoundCheck).mockResolvedValue({ ...status(0), checked: 0 })
      await openAll([])
      expect(wrapper.text()).not.toContain(t('tools.sound.noneOther'))
      wrapper.unmount()
      vi.mocked(getSoundCheck).mockResolvedValue(status(0))
      await openAll([])
      expect(wrapper.text()).toContain(t('tools.sound.noneOther'))
    })

    it('is for administrators of the own library only', async () => {
      useAuthStore().$patch({ isAdmin: false })
      await openAll(['a'])
      expect(listOtherSongs).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain(t('tools.notAllowed'))
      useAuthStore().$patch({ isAdmin: true })
      await flushPromises()
      expect(rows()).toEqual(['a'])
    })

    it('looks them up part by part, and goes on after a failure where it was', async () => {
      const ids = Array.from({ length: 60 }, (_, i) => `s${i}`)
      const away = new ConnectApiError('x', { detail: 'musicbrainz_unreachable' })
      vi.mocked(findSongs)
        .mockResolvedValueOnce({ songs: {} })
        .mockRejectedValueOnce(away)
        .mockResolvedValue({ songs: {} })
      await openAll(ids)
      expect(rows()).toEqual(ids.slice(0, 50))
      await click(t('common.retry'))
      expect(rows()).toEqual(ids)
      const [files, , beside] = vi.mocked(findSongs).mock.lastCall!
      expect(files.map(({ id }) => id)).toEqual(ids.slice(50))
      expect(beside).toEqual(ids)
    })

    it('counts the versions nobody is asked about as in no place, until one is right', async () => {
      vi.mocked(findSongs).mockResolvedValue({ songs: {} })
      const version = { id: 'v', name: 'Mix', artist: 'Band', coverArt: '' } as TidyLeft
      vi.mocked(listTidyVersions).mockResolvedValue([version])
      await openAll(['a'])
      expect(vi.mocked(findSongs).mock.lastCall![2]).toEqual(['a', 'v'])
      expect(rows()).toEqual(['a'])
      await click(t('tools.steps.sound.versions', { n: '1' }, 1))
      expect(wrapper.text()).toContain('Mix')
      await click(t('tools.steps.sound.right'))
      expect(acceptSound).toHaveBeenLastCalledWith(['v'], true)
      expect(wrapper.text()).not.toContain('Mix')
      expect(detail().props('beside')).toEqual(['a'])
    })

    it('looks the songs of an album up together, unless there are too many', async () => {
      vi.mocked(findSongs).mockResolvedValue({ songs: {} })
      const parts = async (...albums: number[]) => {
        vi.mocked(findSongs).mockClear()
        forgetLookUps()
        const ids = albums.flatMap((n, album) =>
          Array.from({ length: n }, (_, i) => `${album}-${i}`),
        )
        await openAll(ids, {}, (id) => id.split('-')[0]!)
        wrapper.unmount()
        return vi.mocked(findSongs).mock.calls.map(([files]) => files.length)
      }
      expect(await parts(45, 10, 5)).toEqual([45, 15])
      expect(await parts(50, 3)).toEqual([50, 3])
      expect(await parts(60)).toEqual([50, 10])
    })

    describe('left while they are looked up', () => {
      const ids = Array.from({ length: 120 }, (_, i) => `s${i}`)
      const lookedUp = () =>
        vi.mocked(findSongs).mock.calls.flatMap(([files]) => files.map(({ id }) => id))
      let answer = () => {}

      beforeEach(async () => {
        vi.mocked(findSongs).mockImplementation(
          () => new Promise((resolve) => (answer = () => resolve({ songs: {} }))),
        )
        await openAll(ids)
        wrapper.unmount()
      })
      const next = async () => {
        answer()
        await flushPromises()
      }

      it('goes on, and is found again where it is', async () => {
        await next()
        await openAll(ids)
        expect(rows()).toEqual(ids.slice(0, 50))
        await next()
        await next()
        expect(rows()).toEqual(ids)
        // None twice, though two pages asked.
        expect(lookedUp()).toEqual(ids)
      })

      it('looks them up again once tags have changed', async () => {
        await next()
        emitter.emit('tagsChanged', { songs: ['x'], albums: [] })
        await openAll(ids)
        expect(rows()).toEqual([])
      })

      it('ends with the account', async () => {
        useSoundCheckStore().resetForLogout()
        await next()
        expect(lookedUp()).toEqual(ids.slice(0, 50))
      })
    })

    it('keeps what was chosen after one save through the next', async () => {
      const clear = { clear: true, songs: [songOf([optionOf('r1')])] }
      found({ a: clear, b: clear })
      vi.mocked(assignSongs).mockResolvedValue({
        written: [],
        dropped: [],
        failed: { a: new Error('x') },
      })
      await openAll(['a', 'b'])
      await saveButton(2)!.trigger('click')
      await flushPromises()
      await show(0)
      await except(t('tagging.single.tagsRight'))
      await saveButton(1)!.trigger('click')
      await flushPromises()
      expect(assigned().files.map(({ id }) => id)).toEqual(['b'])
      expect(row(0).props('choice')).toEqual({ kind: 'keep' })
    })

    describe('left while songs are written', () => {
      const clear = { clear: true, songs: [songOf([optionOf('r1')])] }
      const toasts: unknown[] = []
      const heard = (toast: unknown): void => void toasts.push(toast)
      let end: (so: Awaited<ReturnType<typeof assignSongs>>) => void

      beforeEach(async () => {
        toasts.length = 0
        emitter.on('toast', heard)
        found({ a: clear, b: clear, c: clear })
        vi.mocked(assignSongs).mockImplementation((_, onProgress) => {
          onProgress!(1, { written: ['a'], dropped: [], failed: {} })
          return new Promise((resolve) => (end = resolve))
        })
        await openAll(['a', 'b', 'c'])
        await saveButton(3)!.trigger('click')
        await flushPromises()
        wrapper.unmount()
      })
      afterEach(() => emitter.off('toast', heard))

      it('shows how far it is to who comes back, and can still be stopped', async () => {
        await openAll(['b', 'c'])
        const saving = t('tagging.single.saving', { done: '1', total: '3' })
        expect(wrapper.text()).toContain(saving)
        expect(saveButton(2)).toBeUndefined()
        await click(t('importing.stop'))
        expect(vi.mocked(assignSongs).mock.lastCall![2]!()).toBe(false)
        end({ written: ['a', 'b'], dropped: [], failed: {} })
        await flushPromises()
        expect(wrapper.text()).not.toContain(saving)
        expect(row(0).text()).toContain(t('tagging.written'))
        expect(saveButton(1)).toBeDefined()
        expect(toasts).toEqual([])
      })

      it('says how it went where nobody is there, and keeps what failed', async () => {
        end({ written: ['a', 'b'], dropped: [], failed: { c: new Error('x') } })
        await flushPromises()
        expect(toasts).toHaveLength(1)
        await openAll(['c'])
        expect(row(0).props('failed')).toBe(true)
        expect(wrapper.text()).toContain(t('tagging.rename.menu'))
        // Seen once, it is over.
        wrapper.unmount()
        await openAll(['c'])
        expect(row(0).props('failed')).toBe(false)
      })

      it('ends with the account, without a word', async () => {
        useSongAssignStore().resetForLogout()
        expect(vi.mocked(assignSongs).mock.lastCall![2]!()).toBe(false)
        end({ written: ['a'], dropped: [], failed: {} })
        await flushPromises()
        expect(toasts).toEqual([])
      })
    })

    it('shows what is written as it goes, lets others be chosen and can be stopped', async () => {
      const clear = { clear: true, songs: [songOf([optionOf('r1')])] }
      found({ a: clear, b: clear, c: doubtful })
      let end = () => {}
      vi.mocked(assignSongs).mockImplementation(async (_, onProgress) => {
        onProgress!(1, { written: ['a'], dropped: [], failed: {} })
        await new Promise<void>((resolve) => (end = resolve))
        return { written: ['a'], dropped: [], failed: {} }
      })
      await openAll(['a', 'b', 'c'])
      await saveButton(2)!.trigger('click')
      await flushPromises()
      expect(row(0).text()).toContain(t('tagging.written'))
      await group('open')
      await click('Album r3', detail())
      expect(row(0).props('choice')).toMatchObject({ kind: 'song' })
      const goOn = vi.mocked(assignSongs).mock.lastCall![2]!
      expect(goOn()).toBe(true)
      await click(t('importing.stop'))
      expect(goOn()).toBe(false)
      end()
      await flushPromises()
      // The one stopped before, and the one chosen meanwhile.
      expect(saveButton(2)).toBeDefined()
    })
  })
})

describe('reporting a problem', () => {
  it('saves a file about the song shown and no other', async () => {
    vi.mocked(readTags).mockResolvedValue([fileOf('a'), fileOf('b')])
    found({ b: { clear: false, songs: [songOf([optionOf('r1')])] } })
    await open()
    await show(1)
    await except(t('tagging.report.title'))
    const save = [...document.querySelectorAll('button')].filter(
      (b) => b.textContent?.trim() === t('tagging.report.save'),
    )
    save.at(-1)!.click()
    const [blob] = vi.mocked(saveBlob).mock.calls.at(-1)!
    const report = JSON.parse(await blob.text())
    expect(report.files).toMatchObject([{ id: 'b' }])
    expect(report.found.songs[0].options[0].release).toBe('r1')
    expect(report.sound).toEqual(sounds.b)
  })
})
