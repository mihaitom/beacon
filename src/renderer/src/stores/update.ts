import { defineStore } from 'pinia'
import { checkForUpdate, defaultChannel, type UpdateChannel } from '@/services/updateCheck'
import { accountScopedKey } from '@/services/accountKey'
import packageJson from '../../../../package.json'

// The key predates the dot - it held the version an update toast was
// dismissed for - and is kept so a version already dismissed there does not
// light the dot up again.
const SEEN_VERSION_KEY = 'beacon.update-dismissed-version'
// Per installation, not per account: it decides what this copy of the app
// installs, whoever is logged in.
const CHANNEL_KEY = 'beacon.update-channel'

function storedChannel(): UpdateChannel {
  const stored = localStorage.getItem(CHANNEL_KEY)
  return stored === 'release' || stored === 'dev' ? stored : defaultChannel(packageJson.version)
}

interface UpdateState {
  available: boolean
  latestVersion: string | null
  releaseUrl: string | null
  // Seeded from localStorage once here (not read live in the unseen getter
  // below) — a getter only re-runs when a *reactive* dependency it read
  // changes, and localStorage isn't one; markSeen() writes through to both
  // this state and localStorage so the dot goes out immediately.
  seenVersion: string | null
  channel: UpdateChannel
}

export const useUpdateStore = defineStore('update', {
  state: (): UpdateState => ({
    available: false,
    latestVersion: null,
    releaseUrl: null,
    seenVersion: localStorage.getItem(accountScopedKey(SEEN_VERSION_KEY)),
    channel: storedChannel(),
  }),
  getters: {
    /** Whether the dot on the settings button should show: a newer version
     * exists and Settings has not been open since. The card on Settings
     * (NewReleaseCard.vue) reads `available` instead - it states a fact,
     * and stays for as long as that fact holds. */
    unseen(state): boolean {
      if (!state.available || !state.latestVersion) return false
      return state.seenVersion !== state.latestVersion
    },
  },
  actions: {
    async check(): Promise<void> {
      const result = await checkForUpdate(packageJson.version, this.channel)
      this.available = result.available
      this.latestVersion = result.latestVersion
      this.releaseUrl = result.releaseUrl
      // The desktop app downloads what the card announces, and installs it
      // on the next quit. Absent in the web build.
      if (result.available && result.tag) void window.api?.updater.download(result.tag)
    },
    async setChannel(channel: UpdateChannel): Promise<void> {
      this.channel = channel
      localStorage.setItem(CHANNEL_KEY, channel)
      await this.check()
    },
    /** Settings has shown the notice for this version. A *newer* version
     * lights the dot again; only this exact one is done with. */
    markSeen(): void {
      if (!this.latestVersion) return
      this.seenVersion = this.latestVersion
      localStorage.setItem(accountScopedKey(SEEN_VERSION_KEY), this.latestVersion)
    },
    /** Re-derives seenVersion for whichever account is *actually* logged in
     * — see services/accountKey.ts's onAccountChange(). This store gets
     * created at app boot (App.vue's created()), before login/restore() has
     * resolved an account, so the state() read above runs too early to see
     * the real account's own value. */
    reload(): void {
      this.seenVersion = localStorage.getItem(accountScopedKey(SEEN_VERSION_KEY))
    },
  },
})
