// An album taken apart: each song is recognised, chosen or put aside, and
// only what was decided gets written.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import { ConnectApiError } from '@/services/connect/http'
import {
  findSongs,
  getAcoustId,
  listenToSongs,
  readTags,
  searchSong,
  type FoundSong,
  type HeardSounds,
  type SongAlbums,
  type SongOption,
  type TagFile,
} from '@/services/connect/tagging'
import { forgetSounds } from '@/services/library/heardSounds'
import { assignSongs } from '@/services/library/songAssigning'
import { useAuthStore } from '@/stores/auth'
import SongAssignDetail from '@/components/tagging/SongAssignDetail.vue'
import SongAssignRow from '@/components/tagging/SongAssignRow.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import TagSongsView from '../TagSongsView.vue'

vi.mock('@/services/connect/tagging', async (importActual) => ({
  ...(await importActual<typeof import('@/services/connect/tagging')>()),
  readTags: vi.fn(),
  getAcoustId: vi.fn(),
  listenToSongs: vi.fn(),
  findSongs: vi.fn(),
  searchSong: vi.fn(),
  fetchEditionCover: vi.fn().mockResolvedValue(''),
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

async function open(query = ''): Promise<void> {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: { template: '<p />' } },
      { path: '/tools/albums/:id/songs', name: 'tag-songs', component: TagSongsView },
    ],
  })
  await router.push(`/tools/albums/al/songs${query}`)
  wrapper = mount(TagSongsView, {
    global: {
      plugins: [createVuetify({ components, directives }), i18n, router],
      stubs: { ListenButton: true },
    },
  })
  await flushPromises()
}

const row = (at: number) => wrapper.findAllComponents(SongAssignRow)[at]!
const detail = () => wrapper.findComponent(SongAssignDetail)
const show = (at: number) => row(at).trigger('click')

async function click(text: string, within: { findAll: VueWrapper['findAll'] } = wrapper) {
  await within
    .findAll('button')
    .find((b) => b.text().includes(text))!
    .trigger('click')
  await flushPromises()
}

const saveButton = (n: number) =>
  wrapper.findAll('button').find((b) => b.text() === t('tagging.single.save', { n }, n))

const assigned = () => vi.mocked(assignSongs).mock.calls.at(-1)![0]

beforeEach(() => {
  setActivePinia(createPinia())
  forgetSounds()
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
  vi.mocked(assignSongs)
    .mockReset()
    .mockResolvedValue({ written: ['a'], failed: {} })
})

afterEach(() => wrapper.unmount())

describe('TagSongsView', () => {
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
    await click(t('tagging.single.toClear'), detail())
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
        songs: [
          songOf([optionOf('r1')]),
          songOf([optionOf('r5', 'Other')], { song: 'Artist - Other' }),
          songOf([optionOf('r6', 'Third')], { song: 'Artist - Third', fits: false }),
        ],
      },
    })
    await open()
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

  it('finds a song by its name where nobody knows its sound', async () => {
    const typed = songOf([optionOf('r9', 'Typed')], { song: 'Artist - Typed', entries: 0 })
    vi.mocked(searchSong).mockResolvedValue([typed])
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

  it('drops a song that went into the trash', async () => {
    const asked = vi.fn()
    emitter.on('deleteSongs', asked)
    await open()
    await show(2)
    await click(t('tagging.single.toTrash'), detail())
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
    vi.mocked(assignSongs).mockResolvedValue({ written: [], failed: { a: error } })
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
})
