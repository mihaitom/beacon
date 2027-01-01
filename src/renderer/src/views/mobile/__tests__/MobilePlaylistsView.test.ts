import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useLibraryStore } from '@/stores/library'
import type { Playlist } from '@/types/library'
import MobilePlaylistsView from '../MobilePlaylistsView.vue'

const vuetify = createVuetify({ components, directives })

describe('MobilePlaylistsView while the store is loading', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('shows the spinner only until there are playlists', async () => {
    const library = useLibraryStore()
    vi.spyOn(library, 'fetchPlaylists').mockResolvedValue()
    library.loadingCount = 1
    const wrapper = mount(MobilePlaylistsView, {
      global: {
        plugins: [vuetify, i18n],
        stubs: { MobilePlaylistRow: true, StickyFilter: true },
      },
    })
    const spins = (): boolean => wrapper.findComponent({ name: 'VProgressCircular' }).exists()
    expect(spins()).toBe(true)
    expect(wrapper.findComponent({ name: 'EmptyState' }).exists()).toBe(false)

    library.playlists = [{ id: 'p', name: 'Mix', songs: [] } as unknown as Playlist]
    await wrapper.vm.$nextTick()
    expect(spins()).toBe(false)
  })
})
