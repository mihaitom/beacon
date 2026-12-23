// The menus of songs and albums a list only knows the ids of.
import { beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useLibraryStore } from '@/stores/library'
import type { Album, Song } from '@/types/library'
import LibraryItemMenu from '../LibraryItemMenu.vue'

const opened = vi.fn()
const menu = (name: string, prop: string) => ({
  name,
  props: [prop],
  template: '<i />',
  methods: {
    open() {
      opened(name, (this as unknown as Record<string, { id: string }>)[prop]!.id)
    },
  },
})
const event = new MouseEvent('contextmenu')

beforeEach(() => {
  setActivePinia(createPinia())
  opened.mockReset()
})

function mountMenu() {
  return mount(LibraryItemMenu, {
    global: {
      stubs: {
        SongContextMenu: menu('SongContextMenu', 'song'),
        AlbumContextMenu: menu('AlbumContextMenu', 'album'),
      },
    },
  }).vm
}

it('opens the menu of what was clicked last, however long the first one took', async () => {
  const library = useLibraryStore()
  let late: (album: Album) => void = () => {}
  library.fetchAlbum = vi.fn(() => new Promise<Album>((resolve) => (late = resolve)))
  library.client = vi.fn(() => ({ getSong: async (id: string) => ({ id }) as Song })) as never
  const vm = mountMenu()
  void vm.openAlbum(event, 'slow')
  await vm.openSong(event, 'song')
  late({ id: 'slow' } as Album)
  await flushPromises()
  expect(opened.mock.calls).toEqual([['SongContextMenu', 'song']])
})

it('opens none for an album that is gone', async () => {
  useLibraryStore().fetchAlbum = vi.fn().mockRejectedValue(new Error('gone'))
  await mountMenu().openAlbum(event, 'x')
  expect(opened).not.toHaveBeenCalled()
})
