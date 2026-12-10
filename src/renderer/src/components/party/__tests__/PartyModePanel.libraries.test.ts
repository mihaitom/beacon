import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { i18n } from '@/i18n'
import { emitter } from '@/emitter'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { usePartyStore } from '@/stores/party'
import PartyModePanel from '../PartyModePanel.vue'

vi.mock('qrcode', () => ({ default: { toCanvas: vi.fn().mockResolvedValue(undefined) } }))
vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

interface PanelVm {
  guestFolderItems: { id: string }[]
  guestsGetNothing: boolean
  chooseGuestFolders(ids: string[]): void
}

const vuetify = createVuetify({ components, directives })

function mountPanel(): PanelVm {
  const wrapper = mount(PartyModePanel, {
    global: { plugins: [vuetify, i18n], mocks: { $emitter: emitter } },
  })
  return wrapper.vm as unknown as PanelVm
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  vi.spyOn(usePartyStore(), 'refreshStatus').mockResolvedValue()
  const folders = useLibraryFoldersStore()
  folders.setFolders([
    { id: '1', name: 'Official' },
    { id: '2', name: 'Live' },
    { id: '3', name: 'Bootlegs' },
  ])
  folders.adopt(['1', '2'])
})

describe("the guests' libraries", () => {
  it('are picked from what the host shows', () => {
    expect(mountPanel().guestFolderItems.map(({ id }) => id)).toEqual(['1', '2'])
  })

  it('keep a tick on a library the host has switched off', () => {
    const party = usePartyStore()
    party.saveSettings({ libraryFolders: ['2', '3'] })

    mountPanel().chooseGuestFolders(['1'])

    expect([...party.settings.libraryFolders].sort()).toEqual(['1', '3'])
  })

  it('say so when nothing is left for the guests', () => {
    usePartyStore().saveSettings({ libraryFolders: ['3'] })
    expect(mountPanel().guestsGetNothing).toBe(true)
  })
})
