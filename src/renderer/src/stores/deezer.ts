import { defineStore } from 'pinia'
import { getDeezerStatus } from '@/services/connect/deezer'

const TTL_MS = 10 * 60_000

let pending: Promise<void> | null = null

/** Whether Deezer still answers, and with previews: its public API is
 * announced to end in January 2027. What needs it is not offered without it,
 * rather than failing on a click. Taken as there until connect says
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
