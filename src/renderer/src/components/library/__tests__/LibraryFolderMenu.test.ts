// The library picker (#108): menus render into an overlay outside the
// component's own tree, so the assertions read the document.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { useAuthStore } from '@/stores/auth'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { LinkedServer } from '@/services/connect/linkedServers'
import LibraryFolderMenu from '../LibraryFolderMenu.vue'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

const vuetify = createVuetify({ components, directives })

/** Opened the way it is in the app: from the button it hangs off. */
async function openMenu(): Promise<void> {
  const wrapper = mount(LibraryFolderMenu, {
    attachTo: document.body,
    global: { plugins: [vuetify, i18n] },
    slots: {
      activator: `<template #activator="{ props }">
        <button class="picker" v-bind="props">Libraries</button>
      </template>`,
    },
  })
  await wrapper.find('.picker').trigger('click')
  await flushPromises()
}

function entry(title: string): HTMLElement {
  const found = [
    ...document.querySelectorAll<HTMLElement>('.v-overlay-container .v-list-item'),
  ].find((item) => item.querySelector('.v-list-item-title')?.textContent?.trim() === title)
  if (!found) throw new Error(`no entry ${title}`)
  return found
}

describe('the library menu', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    useLibraryFoldersStore().setFolders([
      { id: '1', name: 'Official' },
      { id: '2', name: 'Live' },
      { id: '3', name: 'Vinyl' },
    ])
  })

  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('narrows to just the library ticked while all are shown', async () => {
    await openMenu()
    entry('Live').click()
    expect(useLibraryFoldersStore().active).toEqual(['2'])
  })

  it('adds and removes libraries, and is back to all once none is left', async () => {
    const folders = useLibraryFoldersStore()
    folders.adopt(['2'])
    await openMenu()

    entry('Vinyl').click()
    expect(folders.active).toEqual(['2', '3'])
    entry('Live').click()
    entry('Vinyl').click()
    expect(folders.active).toEqual([])
  })

  it('asks how the linked servers are when opened, if there are any', async () => {
    const servers = useLinkedServersStore()
    const load = vi.spyOn(servers, 'load').mockResolvedValue()
    await openMenu()
    expect(load).not.toHaveBeenCalled()
    document.body.innerHTML = ''
    servers.servers = [{ key: 'k', name: 'Attic', state: 'ok' } as LinkedServer]
    await openMenu()
    expect(load).toHaveBeenCalledExactlyOnceWith(true)
  })

  it('goes back to all libraries from its own entry', async () => {
    const folders = useLibraryFoldersStore()
    folders.adopt(['1'])
    await openMenu()
    entry(i18n.global.t('library.allLibraries')).click()
    expect(folders.active).toEqual([])
  })

  describe('with a linked server', () => {
    beforeEach(() => {
      const servers = useLinkedServersStore()
      vi.spyOn(servers, 'load').mockResolvedValue()
      servers.servers = [
        { key: 'k', name: 'Attic', state: 'ok', server_type: 'jellyfin' } as LinkedServer,
      ]
      useAuthStore().serverUrl = 'http://music.local'
    })

    it('narrows to a server with a single library by its one entry', async () => {
      const folders = useLibraryFoldersStore()
      await openMenu()
      entry('Attic').click()
      expect(folders.sources.map((source) => source.server)).toEqual(['k'])
    })

    it("names Beacon's own library instead of its loopback address", async () => {
      const auth = useAuthStore()
      auth.serverUrl = 'http://127.0.0.1:7072'
      await openMenu()
      const headings = document.querySelector('.v-overlay-container')!.textContent!
      expect(headings).toContain('127.0.0.1')

      document.body.innerHTML = ''
      auth.health = { session_server_software: 'beacon' } as typeof auth.health
      await openMenu()
      const named = document.querySelector('.v-overlay-container')!.textContent!
      expect(named).toContain(i18n.global.t('settings.ownLibrary.serverName'))
      expect(named).not.toContain('127.0.0.1')
      expect(document.querySelector('.v-overlay-container .beacon-library-icon')).not.toBeNull()
    })

    it("shows a server's logo on the button, but not Beacon's a second time", () => {
      const auth = useAuthStore()
      auth.serverUrl = 'http://127.0.0.1:7072'
      auth.health = { session_server_software: 'beacon' } as typeof auth.health
      const folders = useLibraryFoldersStore()
      const icon = () =>
        (
          mount(LibraryFolderMenu, { global: { plugins: [vuetify, i18n] } }).vm as unknown as {
            icon: unknown
          }
        ).icon
      const all = icon()
      folders.adopt(['srv:k:*'])
      expect(icon()).toBeTypeOf('object')
      folders.adopt(['1', '2'])
      // Told apart from all libraries being shown, all the same.
      expect(icon()).toBeTypeOf('string')
      expect(icon()).not.toBe(all)
    })

    it('says what is wrong with a server that is off', async () => {
      useLinkedServersStore().servers[0]!.state = 'unreachable'
      await openMenu()
      expect(entry('Attic').textContent).toContain(
        i18n.global.t('settings.linkedState.unreachable'),
      )
    })
  })
})
