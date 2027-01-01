import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { reactive } from 'vue'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import { makeSong } from '@/stores/__tests__/fixtures'
import GenreDetailView from '../GenreDetailView.vue'

const vuetify = createVuetify({ components, directives })

function mountGenre() {
  const $route = reactive({ params: { name: 'Jazz' } })
  const wrapper = mount(GenreDetailView, {
    global: {
      plugins: [vuetify, i18n],
      mocks: { $route },
      stubs: { SongTable: true, StickyFilter: true, DetailHeader: true, PageLoader: true },
    },
  })
  const shows = (name: string): boolean => wrapper.findComponent({ name }).exists()
  return { $route, shows }
}

describe('GenreDetailView while the store is loading', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('keeps its songs on screen while something else is being fetched', async () => {
    const library = useLibraryStore()
    vi.spyOn(library, 'fetchSongsByGenre').mockResolvedValue([makeSong('1')])
    const { shows } = mountGenre()
    await flushPromises()

    library.loadingCount = 1
    await flushPromises()

    expect(shows('SongTable')).toBe(true)
    expect(shows('PageLoader')).toBe(false)
  })

  it('does not show the last genre under the name of the next', async () => {
    const library = useLibraryStore()
    vi.spyOn(library, 'fetchSongsByGenre').mockResolvedValueOnce([makeSong('1')])
    const { $route, shows } = mountGenre()
    await flushPromises()

    vi.mocked(library.fetchSongsByGenre).mockReturnValueOnce(new Promise(() => {}))
    library.loadingCount = 1
    $route.params.name = 'Rock'
    await flushPromises()

    expect(shows('PageLoader')).toBe(true)
    expect(shows('SongTable')).toBe(false)
  })
})
