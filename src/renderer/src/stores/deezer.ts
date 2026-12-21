import { defineStore } from 'pinia'
import { getDeezerStatus } from '@/services/connect/deezer'

const TTL_MS = 10 * 60_000

let pending: Promise<void> | null = null

/** Whether Deezer still answers, its public API being announced to end in
 * January 2027, and whether anyone has previews: Deezer, or the iTunes Store
 * after it. What needs them is not offered without, rather than failing on a
 * click. Taken as there until connect says
 * otherwise, so nothing flickers in on every page. */
export const useDeezerStore = defineStore('deezer', {
  state: () => ({
    available: true,
    previews: true,
    checkedAt: 0,
  }),
  actions: {
    /** Asks connect when the last answer has run out. A failure changes
     * nothing: it says something about connect, not about Deezer. */
    async ensure(now = Date.now()): Promise<void> {
      if (this.checkedAt && now - this.checkedAt < TTL_MS) return
      pending ??= getDeezerStatus()
        .then((status) => {
          this.available = status.available
          this.previews = status.previews
          this.checkedAt = now
        })
        .catch((error) => console.error('[deezer] Status check failed:', error))
        .finally(() => {
          pending = null
        })
      return pending
    },
  },
})
