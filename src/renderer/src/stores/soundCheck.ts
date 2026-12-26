import { defineStore } from 'pinia'
import { isBackingOff } from '@/services/connect/pollGate'
import {
  acceptSound,
  getSoundCheck,
  startSoundCheck,
  stopSoundCheck,
  type SoundCheckStatus,
} from '@/services/connect/soundCheck'
import { forgetLookUps } from '@/services/library/songLookUps'

export const POLL_MS = 3_000

// Outside the state: no business of a component.
let watchers = 0
let timer: ReturnType<typeof setTimeout> | undefined
// Which question is the last: an earlier one answers for nobody.
let asked = 0

/** The check of the library's tags by sound. The library does it whether or
 * not anybody watches; it is followed while a page shows it. */
export const useSoundCheckStore = defineStore('soundCheck', {
  state: () => ({
    status: null as SoundCheckStatus | null,
    failed: false,
    /** Whether the library has answered: no status may be its answer. */
    known: false,
    /** The song last looked at of those found, to be back at it after a look
     * at its album. */
    lastShown: '',
  }),

  actions: {
    /** A page shows it from now on; unwatch() when it is left. */
    watch(): void {
      watchers += 1
      if (watchers === 1) void this.load()
    },

    unwatch(): void {
      watchers = Math.max(0, watchers - 1)
      if (!watchers) clearTimeout(timer)
    },

    async load(): Promise<void> {
      const mine = ++asked
      clearTimeout(timer)
      if (!isBackingOff()) {
        try {
          const status = await getSoundCheck()
          if (mine !== asked) return
          this.status = status ?? null
          this.known = true
          this.failed = false
        } catch (error) {
          if (mine !== asked) return
          console.warn('[tagging] the sound check was not read:', error)
          this.failed = true
        }
      }
      this.arm()
    },

    arm(): void {
      clearTimeout(timer)
      if (watchers && (this.failed || this.status?.running))
        timer = setTimeout(() => void this.load(), POLL_MS)
    },

    async change(call: () => Promise<SoundCheckStatus>): Promise<void> {
      const mine = ++asked
      clearTimeout(timer)
      try {
        const status = await call()
        if (mine === asked) this.status = status
      } finally {
        if (mine === asked) this.arm()
      }
    },

    start(again = false): Promise<void> {
      return this.change(() => startSoundCheck(again))
    },
    stop(): Promise<void> {
      return this.change(stopSoundCheck)
    },
    accept(songs: string[], accepted: boolean): Promise<void> {
      return this.change(() => acceptSound(songs, accepted))
    },

    resetForLogout(): void {
      clearTimeout(timer)
      asked += 1
      this.status = null
      this.failed = false
      this.known = false
      this.lastShown = ''
      forgetLookUps()
    },
  },
})
