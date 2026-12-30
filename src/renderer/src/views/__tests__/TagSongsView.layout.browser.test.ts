// Real-browser test: the whole row picks an entry, but for the buttons in it,
// and in a narrow window the decided song makes way for the next.
import { afterEach, expect, it, vi } from 'vitest'
import { page } from 'vitest/browser'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import 'vuetify/styles'
import '@/assets/base.css'
import { i18n } from '@/i18n'
import { chooseForSound, listOtherSongs, type OtherSong } from '@/services/connect/soundCheck'
import { listTidyVersions } from '@/services/connect/tidySteps'
import type { FoundSong, SongOption, TagFile } from '@/services/connect/tagging'
import { lookUpSongs } from '@/services/library/songLookUps'
import { useAuthStore } from '@/stores/auth'
import { useSoundCheckStore } from '@/stores/soundCheck'
import TagSongsView from '../TagSongsView.vue'

vi.mock('@/services/library/editionCovers', () => ({ editionCover: vi.fn(async () => '') }))
vi.mock('@/services/library/songLookUps', { spy: true })
vi.mock('@/services/connect/soundCheck', { spy: true })
vi.mock('@/services/connect/tidySteps', { spy: true })

const IDS = Array.from({ length: 30 }, (_, n) => `s${n}`)

const file = (id: string) =>
  ({
    id,
    path: `Madonna/Celebration/${id}.flac`,
    revision: '1',
    albumId: 'al',
    duration: 200,
    locked: '',
    fields: { title: [`Song ${id}`], artist: ['Madonna'], album: ['Celebration'] },
  }) as unknown as TagFile

const option = (id: string, album: string): SongOption =>
  ({
    release: `${id}-${album}`,
    track: id,
    title: `Real ${id}`,
    artist: 'Madonna',
    albumArtist: 'Madonna',
    album,
    date: '1989-03-21',
    types: ['Album'],
    length: 202,
  }) as unknown as SongOption

const other = (name: string, id: string, ...albums: string[]) => ({
  song: `Madonna - ${name}`,
  by: 'Madonna',
  entries: 3,
  fits: true,
  options: albums.map((album) => option(id, album)),
})

const found = (id: string): FoundSong => {
  const songs = [
    other(`Real ${id}`, id, 'Like a Prayer', 'The Immaculate Collection'),
    other(`Other ${id}`, `o${id}`, 'Celebration'),
  ]
  if (id !== 's1') return { songs, clear: false } as unknown as FoundSong
  const copy = { id: 'x', path: 'Madonna/Like a Prayer/02.flac', format: 'FLAC', duration: 200 }
  const mine = { ...copy, id, path: 'Madonna/Celebration/s1.mp3', format: 'MP3', bitrate: 192 }
  const files = [
    { ...copy, artist: 'Madonna', title: 'Real s1', album: 'Like a Prayer', tags: 'right' },
    {
      ...mine,
      artist: 'Madonna',
      title: 'Song s1',
      album: 'Celebration',
      tags: 'wrong',
      worse: true,
    },
  ]
  return { songs, clear: false, elsewhere: { files } } as unknown as FoundSong
}

let wrapper: VueWrapper

afterEach(() => {
  wrapper.unmount()
  document.body.innerHTML = ''
})

const settle = async () => {
  await new Promise((resolve) => setTimeout(resolve, 100))
  await flushPromises()
}

async function open(width: number): Promise<void> {
  await page.viewport(width, 900)
  setActivePinia(createPinia())
  const auth = useAuthStore()
  auth.isAdmin = true
  auth.health = {
    session_server_software: 'beacon',
    session_library_beside: true,
  } as typeof auth.health
  useSoundCheckStore().load = async () => {}
  vi.mocked(chooseForSound).mockResolvedValue(undefined as never)
  vi.mocked(listOtherSongs).mockResolvedValue(
    IDS.map((id) => ({ id, heardArtist: 'Madonna', heardTitle: `Real ${id}` }) as OtherSong),
  )
  vi.mocked(listTidyVersions).mockResolvedValue([])
  vi.mocked(lookUpSongs).mockImplementation(async (ids) =>
    ids.map((id) => ({ file: file(id), found: found(id) }) as never),
  )
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:id*', name: 'tag-album', component: { template: '<div />' } }],
  })
  wrapper = mount(TagSongsView, {
    attachTo: document.body,
    props: { all: true },
    global: {
      plugins: [
        createVuetify({ components, directives, theme: { defaultTheme: 'dark' } }),
        i18n,
        router,
      ],
      stubs: { SoundCheckPanel: true },
    },
  })
  await settle()
  // Those with a choice to make.
  await wrapper.findAll('.v-chip').at(-1)!.trigger('click')
  await settle()
}

const list = () => wrapper.find<HTMLElement>('.list-detail__list').element
const detail = () => wrapper.find<HTMLElement>('.list-detail__detail')
const rows = () => wrapper.findAll<HTMLElement>('[data-list-row]')
const picks = () => detail().findAll<HTMLElement>('.list-row--pickable')
/** What a click there lands on. */
const at = (x: number, y: number) => document.elementFromPoint(x, y)!.closest('button')

it('takes a click anywhere on a row to pick it, but for its own buttons', async () => {
  await open(1300)
  const album = picks().find((row) => row.text().includes('Immaculate'))!.element
  album.scrollIntoView({ block: 'center' })
  const { left, right, top, height } = album.getBoundingClientRect()
  const middle = top + height / 2
  const main = album.querySelector('button[aria-pressed]')
  for (const x of [left + 3, left + 30, right - 20]) expect(at(x, middle)).toBe(main)
  const tracks = album.querySelector('button[aria-expanded]')!
  const box = tracks.getBoundingClientRect()
  expect(at(box.left + box.width / 2, middle)).toBe(tracks)

  const song = picks()[0]!.element
  const cover = song.querySelector('.list-row__cover')!.getBoundingClientRect()
  expect(at(cover.left + 20, cover.top + 20)).toBe(song.querySelector('.list-row__cover button'))
})

it('cuts a long title off before the artist', async () => {
  await open(1300)
  const by = wrapper.find('.list-row .name-and-artist').element as HTMLElement
  by.firstElementChild!.textContent = 'A very long title '.repeat(9)
  const artist = by.lastElementChild as HTMLElement
  expect(artist.textContent).toContain('Madonna')
  expect(artist.scrollWidth).toBeLessThanOrEqual(artist.clientWidth)
  expect(artist.getBoundingClientRect().right).toBeLessThanOrEqual(
    by.getBoundingClientRect().right + 1,
  )
})

it('goes on to the next song in place of the decided one where there is one at a time', async () => {
  await open(700)
  expect(detail().element.offsetHeight).toBe(0)
  await rows()[3]!.trigger('click')
  await settle()
  expect(list().offsetHeight).toBe(0)
  const album = picks().find((row) => row.text().includes('Immaculate'))!
  await album.find('button[aria-pressed]').trigger('click')
  await settle()
  expect(detail().text()).toContain('Song s5')
  const { top } = detail().element.getBoundingClientRect()
  expect(top).toBeGreaterThanOrEqual(0)
  expect(top).toBeLessThan(innerHeight / 2)
  await detail().find('.list-detail__back button').trigger('click')
  await settle()
  expect(list().offsetHeight).toBeGreaterThan(0)
  expect(document.activeElement).toBe(rows()[4]!.element)
})
