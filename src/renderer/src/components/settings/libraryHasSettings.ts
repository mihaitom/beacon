import type { useAuthStore } from '@/stores/auth'

/** Whether LibrarySection has anything for this account: the scan where
 * the server lets it start one, Beacon's own refresh on Jellyfin. The
 * Settings page asks the same to decide whether the tab exists. */
export function libraryHasSettings(auth: ReturnType<typeof useAuthStore>): boolean {
  return auth.capabilities.libraryScan || auth.serverType === 'jellyfin'
}
