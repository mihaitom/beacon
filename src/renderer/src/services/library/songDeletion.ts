import { EXTERNAL_ID_PREFIX } from '@/services/connect/externalSource'
import { serverOf } from '@/services/serverIds'
import { useAuthStore } from '@/stores/auth'

/** Whether the signed-in account may delete these songs or albums: an
 * administrator of Beacon's own library, and only items of it - not of a
 * linked server, not of an external source (docs/plans/own-library.md,
 * "Deleting songs"). */
export function canDeleteFromOwnLibrary(ids: readonly string[]): boolean {
  const auth = useAuthStore()
  return (
    auth.isOwnLibrary &&
    auth.isAdmin === true &&
    ids.length > 0 &&
    ids.every((id) => !serverOf(id) && !id.startsWith(EXTERNAL_ID_PREFIX))
  )
}
