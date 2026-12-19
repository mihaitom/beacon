// Downloading a song from a linked server into Beacon's own library from
// its row: offered for songs of a server that hands out its files, to the
// library's administrator only.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { useTakeInStore } from '@/stores/takeIn'
import SongTable from '../SongTable.vue'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Song } from '@/types/library'

const vuetify = createVuetify({ components, directives })
const mounted: { unmount: () => void }[] = []

function mountTable(songs: Song[]) {
  const wrapper = mount(SongTable, {
    props: { songs, defaultSortKey: null },
    attachTo: document.body,
    global: { plugins: [vuetify, i18n], mocks: { $emitter: emitter } },
  })
  mounted.push(wrapper)
  return wrapper
}

function downloadButtons(wrapper: ReturnType<typeof mountTable>) {
  const hint = i18n.global.t('library.takeIn.hint')
  return wrapper.findAll(`.song-row button[aria-label="${hint}"]`)
}

describe('downloading a song from its row', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue()
    useAuthStore().$patch({
      isAdmin: true,
      health: { session_server_software: 'beacon', session_library_beside: true } as never,
    })
    useTakeInStore().sources = { friend: true, stingy: false }
  })

  afterEach(() => {
    while (mounted.length) mounted.pop()?.unmount()
    document.body.innerHTML = ''
  })

  it('is offered only for songs of a server that hands out its files', () => {
    const wrapper = mountTable([
      makeSong('srv:friend:a'),
      makeSong('srv:stingy:b'),
      makeSong('mine'),
    ])
    expect(downloadButtons(wrapper)).toHaveLength(1)
  })

  it('is not offered to an account that is no administrator', () => {
    useAuthStore().$patch({ isAdmin: false })
    expect(downloadButtons(mountTable([makeSong('srv:friend:a')]))).toHaveLength(0)
  })

  it('makes room for the button only in a table that shows one', () => {
    const actionsWidth = (songs: Song[]) =>
      (
        mountTable(songs).vm as unknown as {
          resolvedColumns: { cell: string; minWidth?: string }[]
        }
      ).resolvedColumns.find((c) => c.cell === 'actions')!.minWidth
    expect(actionsWidth([makeSong('srv:friend:a')])).not.toBe(actionsWidth([makeSong('mine')]))
  })

  it('downloads the song', async () => {
    const download = vi.spyOn(useTakeInStore(), 'download').mockResolvedValue()
    const wrapper = mountTable([makeSong('srv:friend:a')])
    await downloadButtons(wrapper)[0]!.trigger('click')
    expect(download).toHaveBeenCalledWith({
      server: 'friend',
      songs: ['srv:friend:a'],
      name: 'Song srv:friend:a',
    })
  })
})
