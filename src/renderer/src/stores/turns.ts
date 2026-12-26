import { defineStore } from 'pinia'
import { ConnectApiError } from '@/services/connect/http'
import { ownLibraryErrorKey } from '@/services/connect/ownLibraryError'
import { isOutcomeUnknown, type Turn, type Waiting } from '@/services/connect/patiently'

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
// The calls themselves, for a logout to wait for.
const calls = new Set<Promise<unknown>>()
let nextKey = 1

/** Signing out must not hang on a library that is gone. */
const LOGOUT_WAITS_MS = 2000

/** The key of an action to be taken, for whoever shows how it stands. */
export function newTurn(): number {
  return nextKey++
}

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
     * was called off here or with `signal`; an answer that got lost stays
     * one, as nobody knows what became of it. */
    async take<T>(
      name: string,
      call: (turn: Turn) => Promise<T>,
      { signal, key = newTurn() }: { signal?: AbortSignal; key?: number } = {},
    ): Promise<T> {
      const stop = new AbortController()
      const abort = (): void => stop.abort()
      if (signal?.aborted) abort()
      signal?.addEventListener('abort', abort, { once: true })
      stops.set(key, stop)
      const forget = (): void => {
        this.actions = this.actions.filter((action) => action.key !== key)
      }
      try {
        const calling = call({
          signal: stop.signal,
          onWaiting: (waiting) => {
            const known = this.actions.find((action) => action.key === key)
            if (!waiting || !stops.has(key)) forget()
            else if (known) known.waiting = waiting
            else this.actions.push({ key, name, waiting, stopping: stop.signal.aborted })
          },
        })
        calls.add(calling)
        const settled = (): void => void calls.delete(calling)
        calling.then(settled, settled)
        return await calling
      } catch (error) {
        const loggedOut = !stops.has(key)
        if (loggedOut || (stop.signal.aborted && !isOutcomeUnknown(error)))
          throw new ConnectApiError('cancelled', { detail: 'cancelled' })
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

    /** Nobody is left who asked for them. To be waited for before the sign-in
     * is given back: calling off takes one that still holds. */
    async resetForLogout(): Promise<void> {
      stops.forEach((stop) => stop.abort())
      stops.clear()
      this.actions = []
      if (!calls.size) return
      let timer: ReturnType<typeof setTimeout> | undefined
      const enough = new Promise((resolve) => (timer = setTimeout(resolve, LOGOUT_WAITS_MS)))
      await Promise.race([Promise.allSettled(calls), enough])
      clearTimeout(timer)
    },
  },
})
