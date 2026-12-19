import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { useLibraryStore } from '@/stores/library'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { usePartyStore } from '@/stores/party'
import { initLibraryChoiceFollowers } from '../followLibraryChoice'

vi.mock('@/services/connect/accountSettings', () => ({
  pushAccountSettings: vi.fn().mockResolvedValue({}),
}))

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  useLibraryFoldersStore().setFolders([
    { id: '1', name: 'Official' },
    { id: '2', name: 'Live' },
  ])
})

describe('following the libraries the user shows', () => {
  it('narrows what is in memory when the choice changes', async () => {
    const applyResidency = vi.spyOn(useLibraryStore(), 'applyResidency').mockResolvedValue()
    initLibraryChoiceFollowers()

    useLibraryFoldersStore().adopt(['1'])
    await flushPromises()

    expect(applyResidency).toHaveBeenCalledTimes(1)
  })

  it("hands a party this window hosts the guests' new libraries", async () => {
    vi.spyOn(useLibraryStore(), 'applyResidency').mockResolvedValue()
    const party = usePartyStore()
    party.enabled = true
    party.hostedHere = true
    const applySettings = vi.spyOn(party, 'applySettings').mockImplementation(() => {})
    initLibraryChoiceFollowers()

    useLibraryFoldersStore().adopt(['2'])
    await flushPromises()

    expect(applySettings).toHaveBeenCalledTimes(1)
    expect(party.guestLibraryFolders).toEqual(['2'])
  })

  it('leaves a party another window hosts alone', async () => {
    vi.spyOn(useLibraryStore(), 'applyResidency').mockResolvedValue()
    const party = usePartyStore()
    party.enabled = true
    const applySettings = vi.spyOn(party, 'applySettings').mockImplementation(() => {})
    initLibraryChoiceFollowers()

    useLibraryFoldersStore().adopt(['2'])
    await flushPromises()

    expect(applySettings).not.toHaveBeenCalled()
  })
})
