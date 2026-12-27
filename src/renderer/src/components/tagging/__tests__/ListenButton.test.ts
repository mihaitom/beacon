// Listening to a song while its tags are put right.
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { emitter } from '@/emitter'
import { i18n } from '@/i18n'
import type { TagFile } from '@/services/connect/tagging'
import { listeningId, songsToHear } from '@/services/library/listening'
import { isExternalSong } from '@/services/playback/preview'
import { useLibraryStore } from '@/stores/library'
import { usePartyStore } from '@/stores/party'
import { usePlaybackStore } from '@/stores/playback'
import type { Song } from '@/types/library'
import ListenButton from '../ListenButton.vue'

const vuetify = createVuetify({ components, directives })
const file = (id: string, change: Partial<TagFile> = {}): TagFile => ({
  id,
  albumId: 'al',
  path: `New/${id}.flac`,
  library: '',
  libraryId: 0,
  revision: 'r',
  duration: 200,
  fields: { title: [`Title ${id}`], albumartist: ['Band'] },
  hasCover: false,
  locked: '',
  ...change,
})

beforeEach(() => setActivePinia(createPinia()))

function mountFor(load: () => Promise<Song[]>) {
  return mount(ListenButton, {
    props: { songId: 'import:a', name: 'A', load },
    global: { plugins: [vuetify, i18n] },
  })
}

it('plays a song that waits in the import folder, and ends it with a second click', async () => {
  const playback = usePlaybackStore()
  const play = vi.fn(async (songs: Song[]) => {
    playback.preview = { songs, picks: [0], index: 0, resumeAt: 0, whole: false }
  })
  playback.startTracksPreview = play
  playback.endPreview = vi.fn()
  const wrapper = mountFor(() => songsToHear([file('a')], true))
  await wrapper.find('button').trigger('click')
  await flushPromises()
  const [song] = play.mock.calls[0]![0]
  expect(song).toMatchObject({ id: 'import:a', title: 'Title a', artist: 'Band', duration: 200 })
  // Nothing to star, rate or queue: no server knows it.
  expect(isExternalSong(song)).toBe(true)
  await wrapper.find('button').trigger('click')
  expect(playback.endPreview).toHaveBeenCalled()
  expect(play).toHaveBeenCalledTimes(1)
})

it('says so when the song is gone', async () => {
  const toast = vi.fn()
  emitter.on('toast', toast)
  await mountFor(() => Promise.reject(new Error('gone')))
    .find('button')
    .trigger('click')
  await flushPromises()
  expect(toast).toHaveBeenCalledWith(expect.objectContaining({ level: 'error' }))
  emitter.off('toast', toast)
})

it('is not offered while party guests would hear it', () => {
  usePartyStore().$patch({ enabled: true, hostedHere: true })
  const wrapper = mountFor(vi.fn())
  expect(wrapper.find('button').attributes('disabled')).toBeDefined()
})

it('takes the songs of the library as they are, and only those asked for', async () => {
  const songs = ['a', 'b', 'c'].map((id) => ({ id }) as Song)
  const library = useLibraryStore()
  library.fetchAlbum = vi.fn().mockResolvedValue({ songs })
  const heard = await songsToHear(
    [file('a'), file('b'), file('c', { locked: 'unreadable' })],
    false,
  )
  expect(heard.map(({ id }) => id)).toEqual(['a', 'b'])
  expect(library.fetchAlbum).toHaveBeenCalledTimes(1)
  expect(listeningId(file('a'), false)).toBe('a')
})

it('stays silent when the songs come after something else was chosen', async () => {
  const playback = usePlaybackStore()
  const play = vi.fn()
  playback.startTracksPreview = play
  const answers: ((songs: Song[]) => void)[] = []
  const load = () => new Promise<Song[]>((resolve) => answers.push(resolve))
  const first = mountFor(load)
  const second = mountFor(load)
  await first.find('button').trigger('click')
  await second.find('button').trigger('click')
  answers[1]!([{ id: 'second' } as Song])
  await flushPromises()
  answers[0]!([{ id: 'first' } as Song])
  await flushPromises()
  expect(play.mock.calls).toEqual([[[{ id: 'second' }]]])
})

it('stays silent when the page was left meanwhile', async () => {
  const play = vi.fn()
  usePlaybackStore().startTracksPreview = play
  let answer!: (songs: Song[]) => void
  await mountFor(() => new Promise((resolve) => (answer = resolve)))
    .find('button')
    .trigger('click')
  window.location.hash = '#/elsewhere'
  answer([{ id: 'a' } as Song])
  await flushPromises()
  expect(play).not.toHaveBeenCalled()
  window.location.hash = ''
})

it('shows which album is playing, also in a row drawn anew', async () => {
  const playback = usePlaybackStore()
  playback.startPreview = vi.fn(async (songs: Song[]) => {
    playback.preview = { songs, picks: [1], index: 0, resumeAt: 0, whole: true }
  })
  const load = async () => [{ id: 's1' }, { id: 's2' }] as Song[]
  const show = (songId: string) =>
    mount(ListenButton, {
      props: { songId, name: 'A', load },
      global: { plugins: [vuetify, i18n] },
    })
  await show('album').find('button').trigger('click')
  await flushPromises()
  expect(show('album').attributes('title')).toBe(i18n.global.t('library.previewStop'))
  expect(show('other').attributes('title')).toBe(i18n.global.t('library.preview'))
})
