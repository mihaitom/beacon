import { watch } from 'vue'
import { useLibraryStore } from '@/stores/library'
import { residencyKey } from '@/stores/library/residency'
import { useLibraryFoldersStore } from '@/stores/libraryFolders'
import { usePartyStore } from '@/stores/party'
import { serverOf } from '@/services/serverIds'

/** What follows the libraries the user shows: which part of each catalogue
 * the library store keeps in memory (stores/library/residency.ts), and what
 * a running party's guests may use - never more than the host shows (see
 * stores/party.ts). */
export function initLibraryChoiceFollowers(): void {
  const library = useLibraryStore()
  const folders = useLibraryFoldersStore()
  const party = usePartyStore()
  watch(
    () => residencyKey([...new Set(library.folderMembership.map((entry) => serverOf(entry.id)))]),
    () => void library.applyResidency(),
  )
  watch(
    () => JSON.stringify(party.guestLibraryFolders),
    () => {
      if (party.enabled && party.hostedHere && folders.folders.length) party.applySettings()
    },
  )
}
