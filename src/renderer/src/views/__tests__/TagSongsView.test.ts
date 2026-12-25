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
  type HeardSounds,
  type SongOption,
  type TagFile,
} from '@/services/connect/tagging'
import { forgetSounds } from '@/services/library/heardSounds'
import { assignSongs } from '@/services/library/songAssigning'
import { useAuthStore } from '@/stores/auth'
import SongAssignRow from '@/components/tagging/SongAssignRow.vue'
import SoundSays from '@/components/tagging/SoundSays.vue'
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
  vi.mocked(findSongs)
    .mockReset()
    .mockResolvedValue({
      songs: {
        a: { clear: true, options: [optionOf('r1'), optionOf('r2')] },
        b: { clear: false, options: [optionOf('r3')] },
      },
      verdicts: { a: 'other' },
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
    await click(t('tagging.single.choose'), row(0))
    await click('Album r2', row(0))
    await click(t('tagging.single.choose'), row(2))
    await click(t('tagging.single.toClear'), row(2))
    await saveButton(2)!.trigger('click')
    expect(assigned().choices).toMatchObject({
      a: { kind: 'song', option: { release: 'r2' } },
      c: { kind: 'clear' },
    })
  })

  it('judges the sound by the song chosen, not by the old tags', async () => {
    const songs = [{ id: 'x', title: 'Song', artists: [{ id: '', name: 'Artist' }] }]
    vi.mocked(listenToSongs).mockResolvedValue({ ...sounds, a: { id: 'a', sure: true, songs } })
    vi.mocked(searchSong).mockResolvedValue([optionOf('r9', 'Another')])
    await open()
    const verdict = () => row(0).findComponent(SoundSays).props('verdict')
    expect(verdict()).toBe('same')
    await click(t('tagging.single.choose'), row(0))
    await row(0).find('form').trigger('submit')
    await flushPromises()
    await click('Album r9', row(0))
    expect(verdict()).toBe('other')
    await click(t('tagging.single.choose'), row(0))
    await click(t('tagging.single.toKeep'), row(0))
    expect(verdict()).toBe('other')
  })

  it('starts the search with the song heard, else with the tags', async () => {
    await open()
    const typed = async (at: number) => {
      await click(t('tagging.single.choose'), row(at))
      return row(at)
        .findAll('input')
        .map(({ element }) => element.value)
    }
    expect(await typed(0)).toEqual(['Artist', 'Song'])
    expect(await typed(2)).toEqual(['', 'Title c'])
  })

  it('finds a song by its name where nobody knows its sound', async () => {
    vi.mocked(searchSong).mockResolvedValue([optionOf('r9', 'Typed')])
    await open()
    await click(t('tagging.single.choose'), row(2))
    const [artist, title] = row(2).findAll('input')
    await artist!.setValue('Artist')
    await title!.setValue('Typed')
    await row(2).find('form').trigger('submit')
    await flushPromises()
    expect(searchSong).toHaveBeenCalledWith({ artist: 'Artist', title: 'Typed', duration: 200 })
    await click('Album r9', row(2))
    expect(saveButton(2)).toBeDefined()
  })

  it('drops a song that went into the trash', async () => {
    const asked = vi.fn()
    emitter.on('deleteSongs', asked)
    await open()
    await click(t('tagging.single.choose'), row(2))
    await click(t('tagging.single.toTrash'), row(2))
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
    expect(row(0).text()).toContain(t('tagging.refused.changed'))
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
