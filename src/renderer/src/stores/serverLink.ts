import { defineStore } from 'pinia'
import type { AccountSettingsPayload } from '@/services/connect/accountSettings'
import type { ServerLinkStatus } from '@/services/connect/serverLink'

/** What Settings can mark as kept in step with the paired server: an
 * account setting by its synced name, or the added servers, which the
 * pairing shares on their own rather than as a setting. */
export type SharedSetting = keyof AccountSettingsPayload | 'linkedServers'

/** This desktop's pairing with a Beacon server, as ServerLinkSection.vue
 * last read it - kept here so every setting it shares can say so. */
export const useServerLinkStore = defineStore('serverLink', {
  state: () => ({
    status: null as ServerLinkStatus | null,
  }),
  getters: {
    /** Paired for the account signed in here: one paired for another
     * shares nothing of this one's. */
    sharing(state): boolean {
      return !!state.status?.linked && state.status.state !== 'other_account'
    },
  },
  actions: {
    shares(setting: SharedSetting): boolean {
      if (!this.sharing) return false
      if (setting === 'linkedServers') return true
      return this.status?.shared_settings?.includes(setting) ?? false
    },
  },
})
