// Deleting songs from a table: offered only to an administrator of the
// own library, and asked for the whole selection when the row is in it.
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
import SongTable from '../SongTable.vue'
import { makeSong } from '@/stores/__tests__/fixtures'
import type { Song } from '@/types/library'

const vuetify = createVuetify({ components, directives })
const mounted: { unmount: () => void }[] = []
const label = () => i18n.global.t('library.delete.menu')

function mountTable(songs: Song[]) {
  const wrapper = mount(SongTable, {
    props: { songs, defaultSortKey: null },
    attachTo: document.body,
    global: { plugins: [vuetify, i18n], mocks: { $emitter: emitter } },
  })
  mounted.push(wrapper)
  return wrapper
}

async function openMenu(wrapper: ReturnType<typeof mountTable>, row: number) {
  await wrapper.findAll('.song-row')[row]!.trigger('contextmenu', { clientX: 10, clientY: 10 })
}

function deleteEntry(): Element | undefined {
  return [...document.querySelectorAll('.v-list-item')].find(
    (item) => item.textContent?.trim() === label(),
  )
}

async function pick(wrapper: ReturnType<typeof mountTable>, index: number) {
  const row = wrapper.findAll('.song-row')[index]!
  await row.trigger('mouseenter')
  await row.get('.song-select-checkbox input').trigger('click')
}

describe('deleting songs from a table', () => {
  const asked = vi.fn()

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(useLibraryStore(), 'fetchPlaylists').mockResolvedValue()
    useAuthStore().$patch({
      isAdmin: true,
      health: { session_server_software: 'beacon', session_library_beside: true } as never,
    })
    asked.mockReset()
    emitter.on('deleteSongs', asked)
  })

  afterEach(() => {
    emitter.off('deleteSongs', asked)
    while (mounted.length) mounted.pop()?.unmount()
    document.body.innerHTML = ''
  })

  it('is not offered to an account that is no administrator', async () => {
    useAuthStore().$patch({ isAdmin: false })
    const wrapper = mountTable([makeSong('a')])
    await openMenu(wrapper, 0)
    expect(deleteEntry()).toBeUndefined()
  })

  it('names one song', async () => {
    const wrapper = mountTable([makeSong('a'), makeSong('b')])
    await openMenu(wrapper, 1)
    deleteEntry()!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(asked).toHaveBeenCalledWith({ songs: ['b'], name: 'Song b' })
  })

  it('is not offered for a selection with a song of a linked server', async () => {
    const wrapper = mountTable([makeSong('a'), makeSong('srv:home:b')])
    await pick(wrapper, 0)
    await pick(wrapper, 1)
    await openMenu(wrapper, 0)
    expect(deleteEntry()).toBeUndefined()
  })

  it('takes the songs deleted, and those of an album deleted, out at once', async () => {
    const songs = [makeSong('a'), makeSong('b'), makeSong('c'), makeSong('d')]
    songs[3]!.albumId = 'gone-album'
    const wrapper = mountTable(songs)
    await pick(wrapper, 1)
    emitter.emit('songsDeleted', { songs: ['a'], albums: [] })
    await wrapper.vm.$nextTick()
    // The row picked moved up; the position it had is another song's now.
    expect(wrapper.find('.song-row--selected').exists()).toBe(false)
    emitter.emit('songsDeleted', { songs: [], albums: ['gone-album'] })
    await wrapper.vm.$nextTick()
    expect(wrapper.findAll('.song-row').map((row) => row.text())).toEqual([
      expect.stringContaining('Song b'),
      expect.stringContaining('Song c'),
    ])
  })

  it('asks for the whole selection the row is part of', async () => {
    const wrapper = mountTable([makeSong('a'), makeSong('b'), makeSong('c')])
    await pick(wrapper, 0)
    await pick(wrapper, 2)
    await openMenu(wrapper, 2)
    deleteEntry()!.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    expect(asked).toHaveBeenCalledWith({ songs: ['a', 'c'], name: undefined })
  })
})
