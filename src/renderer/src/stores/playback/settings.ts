/** Standing preferences: Autoplay, ReplayGain and stream quality. */
import { getAudioEngine } from '@/services/audioEngine'
import { needsMeasuring, type ReplayGainMode } from '@/services/replayGain'
import { sanitizeReplayGain, saveReplayGain } from '@/services/playback/replayGainSetting'
import { loadMeasuredLoudness } from '@/services/connect/loudness'
import { bitrateFor, save as saveStreamQuality, type StreamFormat } from '@/services/streamQuality'
import { useAutoplayStore } from '../autoplay'
import { getLocalMix } from '@/services/playback/localMix'
import type { PlaybackContext } from './context'

export interface SettingsActions {
  setAutoplayEnabled(value: boolean): void
  setReplayGainMode(mode: ReplayGainMode): void
  setReplayGainPreamp(db: number): void
  adoptReplayGain(value: unknown): void
  applyReplayGain(): void
  measureLoudness(started?: boolean): Promise<void> | null
  setLocalQuality(format: StreamFormat, bitrate?: number): void
  persistQuality(): void
}

// How long a song without ReplayGain holds up its own start while connect
// measures it: a Deezer preview takes a fraction of a second, a whole song
// about one. Past this it starts at the preamp's level and is corrected as
// soon as the measurement is in.
const MEASURE_WAIT_MS = 3000

export const settingsActions: SettingsActions & ThisType<PlaybackContext> = {
  /** The Autoplay toggle. While casting this is a setting of the session
   * rather than of this device (see adoptCastQueue(), which adopts it
   * from the status the same way it does shuffle/repeat), so switching it
   * has to reach connect right away instead of riding along with whatever
   * queue update happens to come next — until it does, the backend keeps
   * topping the queue up from the old value. That part is skipped when
   * not casting, since syncCastQueue() returns early then. */
  setAutoplayEnabled(value: boolean): void {
    useAutoplayStore().setEnabled(value)
    this.syncCastQueue()
    // Switching it on has to top up here and not wait for the usual
    // trigger, a song change: on the last song of the queue there is no
    // next song change coming, so playback would stop anyway with the
    // toggle sitting visibly on.
    if (value) void this.maybeAutoplay()
  },

  /** Settings-driven — applies immediately to local playback (a live Web
   * Audio GainNode, see AudioEngine.setReplayGain()), so switching modes
   * doesn't need a skip to take effect there. Casting can't be updated
   * live the same way — connect/playback.ts's `gain` is baked into
   * ffmpeg's `volume` filter argument when the stream starts (see
   * core/streamer.py), not a value the running stream can be told to
   * change — so a mode switch while casting only takes effect from the
   * next song start onward, same as any other cast-side setting would.
   * connect starts those songs itself, so it is told the new mode now. */
  setReplayGainMode(mode: ReplayGainMode): void {
    this.adoptReplayGain({ mode, preamp: this.replayGainPreamp })
  },

  /** Same timing as setReplayGainMode(). */
  setReplayGainPreamp(db: number): void {
    this.adoptReplayGain({ mode: this.replayGainMode, preamp: db })
  },

  /** Both setters above, and the value another device synced (see
   * services/accountScopedStores.ts) - which arrives on every return to
   * the window, so an unchanged one does nothing at all. */
  adoptReplayGain(value: unknown): void {
    const next = sanitizeReplayGain(value)
    if (next.mode === this.replayGainMode && next.preamp === this.replayGainPreamp) return
    const modeChanged = next.mode !== this.replayGainMode
    this.replayGainMode = next.mode
    this.replayGainPreamp = next.preamp
    saveReplayGain(next)
    this.applyReplayGain()
    if (modeChanged) void this.measureLoudness(true)
  },

  /** Puts the current ReplayGain settings into effect - see
   * setReplayGainMode(). */
  applyReplayGain(): void {
    if (this.isCasting) this.syncCastQueue()
    // A mix applies gain per song itself and is told the new values for
    // the songs still to come; the element's own stays flat.
    else if (getLocalMix().active) this.syncLocalMixQueue()
    else getAudioEngine().setReplayGain(this.replayGainMultiplier)
  },

  /** Has connect measure the current song and the next one where they come
   * without ReplayGain (services/replayGain.ts's needsMeasuring()). Waits
   * for the current one, so a caller about to start it starts it at its
   * own level. `started` says the song is playing already: its gain is
   * then corrected whenever the measurement arrives. Otherwise only one
   * that arrives too late is - correcting it early would change the
   * level of the song still playing before it. Null, without waiting at
   * all, when the current song needs no measuring. */
  measureLoudness(started = false): Promise<void> | null {
    const settings = this.replayGainSettings
    const next = this.queue[this.currentIndex + 1]
    if (next && needsMeasuring(next, settings)) void loadMeasuredLoudness(next.id)
    const song = this.currentSong
    if (!song || !needsMeasuring(song, settings)) return null
    let late = started
    const measured = loadMeasuredLoudness(song.id).then(() => {
      if (late && this.currentSong?.id === song.id) this.applyReplayGain()
    })
    const waited = new Promise<void>((resolve) => setTimeout(resolve, MEASURE_WAIT_MS))
    return Promise.race([measured, waited]).then(() => {
      late = true
    })
  },

  /** Settings-driven. Takes effect from the next song start onward rather
   * than immediately: the running `<audio>` element is already fetching a
   * URL that encodes the old choice, and reloading it mid-track to apply
   * a quality change would cost an audible gap for no benefit. Same
   * timing as setReplayGainMode() has while casting, and for the same
   * kind of reason. */
  setLocalQuality(format: StreamFormat, bitrate?: number): void {
    this.localQuality = {
      format,
      bitrate: bitrate ?? bitrateFor(format, this.localQuality.bitrate),
    }
    this.persistQuality()
  },

  persistQuality(): void {
    saveStreamQuality({ local: this.localQuality })
  },
}
