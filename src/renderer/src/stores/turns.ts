import { defineStore } from 'pinia'
import { ConnectApiError } from '@/services/connect/http'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import type { Turn, Waiting } from '@/services/connect/tagging'

/** An action that waits for the library to be free. */
export interface WaitingAction {
  key: number
  /** What it is about: an album, a song, a library. */
  name: string
  waiting: Waiting
  /** Called off, and not yet answered. */
  stopping: boolean
}

// Outside the state: what stops a call is no business of a component.
const stops = new Map<number, AbortController>()
let nextKey = 1

/** Called off before it began: nothing was changed. */
export function isCalledOff(error: unknown): boolean {
  return ownLibraryErrorKey(error) === 'cancelled'
}

/**
 * What was asked for while a scan or another change is at the files
 * (docs/plans/waiting-for-a-turn.md). Kept here and not by the dialog it was
 * asked for in, which can be closed meanwhile; WaitingNotice.vue shows it.
 */
export const useTurnsStore = defineStore('turns', {
  state: () => ({
    actions: [] as WaitingAction[],
  }),

  actions: {
    /** Makes a call that may have to wait. Rejects as isCalledOff() when it
     * was called off here or with `signal`. */
    async take<T>(
      name: string,
      call: (turn: Turn) => Promise<T>,
      signal?: AbortSignal,
    ): Promise<T> {
      const key = nextKey++
      const stop = new AbortController()
      const abort = (): void => stop.abort()
      if (signal?.aborted) abort()
      signal?.addEventListener('abort', abort, { once: true })
      stops.set(key, stop)
      const forget = (): void => {
        this.actions = this.actions.filter((action) => action.key !== key)
      }
      try {
        return await call({
          signal: stop.signal,
          onWaiting: (waiting) => {
            const known = this.actions.find((action) => action.key === key)
            if (!waiting || !stops.has(key)) forget()
            else if (known) known.waiting = waiting
            else this.actions.push({ key, name, waiting, stopping: stop.signal.aborted })
          },
        })
      } catch (error) {
        // However it ended: that is what was asked for.
        if (stop.signal.aborted) throw new ConnectApiError('cancelled', { detail: 'cancelled' })
        throw error
      } finally {
        signal?.removeEventListener('abort', abort)
        stops.delete(key)
        forget()
      }
    },

    stop(key: number): void {
      const action = this.actions.find((one) => one.key === key)
      if (action) action.stopping = true
      stops.get(key)?.abort()
    },

    /** Nobody is left who asked for them. */
    resetForLogout(): void {
      stops.forEach((stop) => stop.abort())
      stops.clear()
      this.actions = []
    },
  },
})
