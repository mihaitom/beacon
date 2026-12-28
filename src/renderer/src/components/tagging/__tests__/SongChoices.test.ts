// The songs a file may be, to be told apart by ear and by length.
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { findPreview } from '@/services/connect/previews'
import type { SongAlbums, SongOption } from '@/services/connect/tagging'
import { usePlaybackStore } from '@/stores/playback'
import ListRow from '@/components/tools/ListRow.vue'
import SongChoices from '../SongChoices.vue'

vi.mock('@/services/connect/previews', () => ({ findPreview: vi.fn() }))

const vuetify = createVuetify({ components, directives })
const song = (name: string, ...lengths: number[]): SongAlbums => ({
  song: `Band feat. Guest - ${name}`,
  by: 'Band',
  entries: 3,
  fits: true,
  options: lengths.map(
    (length) => ({ title: name, artist: 'Band feat. Guest', length }) as SongOption,
  ),
})

const mountFor = (...songs: SongAlbums[]) =>
  mount(SongChoices, {
    props: { songs, duration: 200 },
    global: { plugins: [vuetify, i18n] },
  })

beforeEach(() => {
  setActivePinia(createPinia())
  vi.mocked(findPreview).mockReset()
})

it('holds the length of each song against the file', () => {
  const rows = mountFor(
    song('One', 300, 202),
    song('Two', 280),
    song('Three', 0),
    song('Four', 190),
  )
  const said = rows.findAllComponents(ListRow).map((row) => row.text())
  expect(said[0]).toMatch(/3:22.*Length fits/)
  expect(said[1]).toMatch(/4:40.*1:20 longer/)
  expect(said[2]).not.toMatch(/fits|longer|shorter/)
  expect(said[3]).toMatch(/3:10.*0:10 shorter/)
})

it('plays a clip of a song without choosing it', async () => {
  const playback = usePlaybackStore()
  playback.startTracksPreview = vi.fn()
  vi.mocked(findPreview).mockResolvedValue('deezer:42')
  const wrapper = mountFor(song('One', 200))
  const [listen, pick] = wrapper.findAll('button')
  await listen!.trigger('click')
  await flushPromises()
  // The shops know the song under its first artist.
  expect(findPreview).toHaveBeenCalledWith({ artist: 'Band', title: 'One' })
  expect(playback.startTracksPreview).toHaveBeenCalledWith([
    expect.objectContaining({ id: 'deezer:42', title: 'One' }),
  ])
  expect(wrapper.emitted('pick')).toBeUndefined()
  await pick!.trigger('click')
  expect(wrapper.emitted('pick')).toHaveLength(1)
})

it('plays nothing where there is no clip, and does not ask again', async () => {
  const playback = usePlaybackStore()
  playback.startTracksPreview = vi.fn()
  vi.mocked(findPreview).mockResolvedValue(null)
  const wrapper = mountFor(song('One', 200))
  await wrapper.find('button').trigger('click')
  await flushPromises()
  expect(playback.startTracksPreview).not.toHaveBeenCalled()
  // Only the one that picks it is left.
  expect(wrapper.findAll('button').map((b) => b.attributes('aria-pressed'))).toEqual(['false'])
})
