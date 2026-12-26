import { defineStore } from 'pinia'
import { accountScopedKey } from '@/services/accountKey'
import { pushAccountSettings } from '@/services/connect/accountSettings'
import { getTidySteps, type TidySteps } from '@/services/connect/tidySteps'

const AWAY_KEY = 'beacon.tidy-steps-away'

function loadAway(): boolean {
  try {
    return localStorage.getItem(accountScopedKey(AWAY_KEY)) === 'true'
  } catch {
    return false
  }
}

// Which question is the last: an earlier one answers for nobody.
let asked = 0

/** The steps for tidying up a collection. What they found is the library's;
 * whether they are put away belongs to the account. */
export const useTidyStepsStore = defineStore('tidySteps', {
  state: () => ({
    steps: null as TidySteps | null,
    failed: false,
    away: loadAway(),
  }),
  actions: {
    async load(): Promise<void> {
      const mine = ++asked
      try {
        const steps = await getTidySteps()
        if (mine !== asked) return
        this.steps = steps ?? null
        this.failed = false
      } catch (error) {
        if (mine !== asked) return
        console.warn('[tagging] the steps were not read:', error)
        this.failed = true
      }
    },
    /** For a call that answers with the steps. */
    async change(call: () => Promise<TidySteps>): Promise<void> {
      const mine = ++asked
      const steps = await call()
      if (mine === asked) this.steps = steps
    },
    setAway(away: boolean): void {
      this.away = away
      try {
        localStorage.setItem(accountScopedKey(AWAY_KEY), String(away))
      } catch {
        // Not kept beyond this window then.
      }
      // Best-effort account sync, see services/connect/accountSettings.ts.
      void pushAccountSettings({ tidyStepsAway: away }).catch(() => {})
    },
    reloadForAccount(): void {
      asked += 1
      this.steps = null
      this.failed = false
      this.away = loadAway()
    },
  },
})
