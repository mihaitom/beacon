/**
 * Thin wrapper around a single <audio> element for local (non-cast)
 * playback. No Vue reactivity here — the playback store owns state and
 * mirrors what this reports via the callbacks below.
 */

import {
  EQ_FREQUENCIES,
  EQ_Q,
  biquadCoefficients,
  headroomDb,
  type EqualizerBand,
} from './equalizer'

/** `bands` split into what the ten fixed peaking nodes can play - one
 * gain per EQ_FREQUENCIES entry - and the rest, which needs filters of its
 * own (an imported profile's). */
export function splitBands(bands: readonly EqualizerBand[]): {
  gains: number[]
  others: EqualizerBand[]
} {
  const gains: (number | undefined)[] = EQ_FREQUENCIES.map(() => undefined)
  const others: EqualizerBand[] = []
  for (const band of bands) {
    const i = EQ_FREQUENCIES.indexOf(band.frequency as (typeof EQ_FREQUENCIES)[number])
    if (!band.type && band.q === EQ_Q && i >= 0 && gains[i] === undefined) gains[i] = band.gain
    else others.push(band)
  }
  return { gains: gains.map((g) => g ?? 0), others }
}

// How quickly an equalizer change settles: short enough to follow a slider
// without lag, long enough that a jump of several dB does not click.
const EQ_RAMP_SECONDS = 0.03

// How far the element's own currentTime may sit from the position load()
// below asked for before the retry considers the early write to have been
// dropped. Not an exact comparison: a browser is free to land a seek on a
// nearby decodable point rather than the exact second requested, and that
// rounding must not read as "the write didn't take".
const SEEK_TOLERANCE_SECONDS = 0.5

// MediaError codes, hardcoded because jsdom has no MediaError global. Only
// NETWORK is worth a reconnect (a playable stream lost mid-fetch, a cellular
// dead spot); the others would fail the same way again.
const MEDIA_ERR_NETWORK = 2
const MEDIA_ERR_DECODE = 3
const MEDIA_ERR_SRC_NOT_SUPPORTED = 4

// A decode error this close to the end is a damaged last frame, not a broken
// song: Electron's Chromium rejects a short final AAC packet that browsers
// and ffmpeg play past (seen 0.2s before the end).
const DECODE_END_TOLERANCE_SECONDS = 1

// A song's reconnect ladder: 1s, 2s, 4s, 8s, 8s, 8s - rides out a short dead
// spot or a media server's restart without hammering a server that isn't
// coming back.
const MAX_RECONNECT_ATTEMPTS = 6
const MAX_RECONNECT_DELAY_SECONDS = 8

// A station's ladder does not end with these steps: its outages (a VPN
// coming back, a network change) outlast 45s, and there is no queue to fall
// back to. It retries every LIVE_RETRY_INTERVAL_SECONDS until the window
// has passed - sound back after ten minutes is still the station the
// listener asked for, after an hour it would be the app deciding to play.
// Past it, onConnectionLost() hands the decision to the listener.
const LIVE_RECONNECT_DELAYS_SECONDS = [1, 2, 4, 8, 15, 15]
const LIVE_RETRY_INTERVAL_SECONDS = 30
const LIVE_RECONNECT_WINDOW_SECONDS = 600

// Reported to the backend's log (withReconnectReason()). Must match
// connect/routes/stream.py's _RECONNECT_REASONS.
type ReconnectReason = 'ended' | 'ended-early' | 'network-error' | 'stalled' | 'absence'

// How long a playing live stream's playhead may stand still before the
// connection counts as dropped, and how often that is checked. Needed
// because a station's usual failure fires no 'error': the connection stays
// open and nothing more arrives. Four seconds because a live stream runs
// its buffer dry now and again, and reconnecting one that was about to
// resume guarantees a gap - also why 'waiting' alone is not a drop. See
// docs/investigations/radio/live-stream-stall-handling.md.
const LIVE_STALL_SECONDS = 4
const LIVE_STALL_CHECK_MS = 1000

// How late a watchdog tick may be before the gap counts as this process not
// having run (machine asleep, timers throttled) rather than as the stream
// standing still - a tick that late has measured nothing about the
// connection. See handleTickAfterAbsence().
const STALL_CHECK_LATE_MS = 3000

// How long a *held* live stream (playLive()'s `holdsConnection`) may stand
// still before it is reconnected. Beacon's relay queues what the station
// sends on the connection already open, so waiting hands a phone back
// exactly the seconds it missed; reconnecting at four seconds would throw
// that queue away. The four-second mark still reports the stall. Twenty
// seconds: past the ~10s gaps a remote network recovers from by itself,
// short of the point where a dead socket (NAT entry dropped, VPN
// reconnected) costs the station - 60s did. A reconnect lands on the
// relay's burst (core/radio_relay.py's _BURST_SECONDS). See
// docs/investigations/radio/live-stream-stall-handling.md.
const LIVE_HOLD_SECONDS = 20

// The same watchdog for a transcode from playFrom(): a held response fed by
// ffmpeg (connect/routes/local_stream.py) fails as quietly as a station.
// Far longer than a station's budget - a transcode is fetched ahead as fast
// as the link allows, so a standing playhead already means the buffer ran
// dry, and a reconnect costs a fresh ffmpeg.
const TRANSCODE_STALL_SECONDS = 15

// How much longer than the playhead moved the wall clock may run between two
// position updates before the difference counts as silence worth reporting
// (see onSilence). Well above the ~250ms between 'timeupdate' events, and
// below anything a listener would call a gap.
const SILENCE_REPORT_SECONDS = 1

// How often a stream may end early and be resumed before it counts as
// broken - see endedEarly() for why this is not the reconnect ladder's count.
const MAX_EARLY_ENDS = 5
const EARLY_END_PROGRESS_SECONDS = 10

// How far before its known end a stream may stop and still count as ended.
// Generous: media servers round the length to the second, and encoders trim
// the odd fraction off the last frame.
const EARLY_END_TOLERANCE_SECONDS = 5

/** Whether the local <audio> element may be routed through a Web Audio
 * graph - which buys the visualizer, ReplayGain and the equalizer, and
 * costs playback under a locked screen: WebKit suspends an element tapped by
 * createMediaElementSource() when the screen locks, where a plain element
 * plays on (checked 2026-08-28 against another web player that builds its
 * graph only with ReplayGain on, and stops under lock exactly then).
 *
 * `pointer: coarse` rather than a width: it is the kind of device that
 * matters, so an iPad in landscape counts and a narrow desktop window or a
 * touch laptop does not. window.api exists only in Electron, where nothing
 * locks the audio away. */
function webAudioAllowed(): boolean {
  try {
    if (window.api) return true
    return !window.matchMedia('(pointer: coarse)').matches
  } catch {
    // Older browser without matchMedia, or a stubbed-out one: keep the
    // long-standing behaviour rather than silently dropping features.
    return true
  }
}

interface Deck {
  audio: HTMLAudioElement
  fade: GainNode
}

// Steps of a fade curve; Web Audio interpolates between them.
const FADE_STEPS = 64

/** Equal power, like connect's own crossfade: two unrelated songs at half
 * their amplitude each would dip in the middle. */
function fadeCurve(level: (progress: number) => number): Float32Array<ArrayBuffer> {
  return Float32Array.from({ length: FADE_STEPS + 1 }, (_, i) => level(i / FADE_STEPS))
}

export class AudioEngine {
  // The element everything below is about. A crossfade by hand puts another
  // in its place - see crossfadeNext().
  private audio: HTMLAudioElement
  // Its way into the graph, moved only by a crossfade.
  private fadeNode: GainNode | null = null
  private outgoing: Deck | null = null
  // Kept for the next crossfade: an element cannot be tapped twice.
  private spare: Deck | null = null
  // Seconds, from crossfadeNext() until the next source is loaded, then
  // until that one is heard.
  private armedFade: number | null = null
  private pendingFade: number | null = null
  private fadeTimer: ReturnType<typeof setTimeout> | null = null
  // The outgoing song's level, against the ReplayGain of the one after it.
  private outgoingLevel = 1
  // Skipped again before the last skip had finished: cuts until a song is
  // heard, so skipping through several stays quick.
  private skippingOn = false
  private audioContext: AudioContext | null = null
  private analyserNode: AnalyserNode | null = null
  private gainNode: GainNode | null = null
  // The equalizer: one fixed peaking band per EQ_FREQUENCIES entry, always
  // in the chain (0 dB is unity), so a change only moves gains and never
  // rewires a playing graph. eqHeadroomNode lowers the whole curve by its
  // loudest point.
  private eqHeadroomNode: GainNode | null = null
  private eqBands: BiquadFilterNode[] = []
  // After the fixed bands: an imported profile's own filters, built per
  // profile and crossfaded in - see setOtherFilters(). Empty is a plain
  // gain node.
  private eqOthers: { key: string; nodes: AudioNode[] } | null = null
  private volumeNode: GainNode | null = null
  // Cancels the pending start-position retry (applyPositionOn()), so a newer
  // load or seek is not overwritten by an older one's late write.
  private cancelStartPositionRetry: (() => void) | null = null
  // Reconnect bookkeeping (reconnectOnDrop()): what to resume and from
  // where, attempts since the last 'playing', the pending backoff timer.
  private reconnectUrl: string | null = null
  private lastKnownPosition = 0
  private reconnectAttempts = 0
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null
  // What reconnectTimer will run, so the 'online' listener can run it now.
  private pendingRetry: (() => void) | null = null
  // When the live stream's current run of attempts began — see
  // LIVE_RECONNECT_WINDOW_SECONDS. Reset with reconnectAttempts.
  private dropStartedAt: number | null = null
  // What onReconnectStateChange was last told, so 'timeupdate' reports
  // "delivering again" once rather than on every event.
  private reconnecting = false
  // Whether sound is meant to be coming out. A drop while it is false is
  // not reconnected (the retry would start playback); the next start()
  // picks it up from droppedWhilePaused.
  private playWanted = false
  private droppedWhilePaused: ReconnectReason | null = null
  // When checkForStall() last ran — see STALL_CHECK_LATE_MS.
  private lastStallCheckAt = 0
  // A station (playLive()): its own reconnect ladder, no start position
  // ever, and the stall watchdog.
  private liveStream = false
  // A transcode from a given second with no length (playFrom()): a
  // reconnect asks for the URL again from where playback had got to.
  private offsetStream = false
  // Whether what is loaded is an HLS playlist for the browser's own player
  // (Safari's), which cannot take a seek before it has media buffered - see
  // writePosition().
  private hlsStream = false
  // Whether what is loaded is a whole mix (services/playback/localMix.ts):
  // the element's clock is the mix's stream time, and the length it works
  // out once the mix ends is the mix's, not the song's.
  private mixStream = false
  // How an offset stream's URL is built for a given second, for a reconnect.
  private urlForPosition: ((seconds: number) => string) | null = null
  // Whether the other end of a live stream is Beacon's relay, holding the
  // station's connection for us - see LIVE_HOLD_SECONDS.
  private holdsConnection = false
  // Added to the element's currentTime (and its buffered ranges) to get the
  // reported position. An offset stream's clock starts at 0 three minutes
  // into a song; a reconnected station's starts at 0 again, while "Live ·
  // 3:41" is how long the listener has been listening.
  private positionOffset = 0
  // The real length of an offset stream, which carries none - only to tell
  // a stream that ended from one that was cut off.
  private expectedDuration: number | null = null
  // How many times the current stream has ended before its length said it
  // should, and the position the last of those resumed from. See
  // MAX_EARLY_ENDS.
  private earlyEnds = 0
  private positionAtLastEarlyEnd = 0
  // The loaded source failed for good - see `failed`.
  private sourceFailed = false
  // Set with sourceFailed when the failure was only the song's last frame
  // (see failedAtSongEnd()): the element never reports `ended` for it.
  private endedByError = false
  // Counts the sources loaded, so a late answer about one can be told from
  // one about the source playing now.
  private sourceSeq = 0
  // The stall watchdog, and when the position last moved.
  private stallTimer: ReturnType<typeof setInterval> | null = null
  private lastProgressAt = 0
  // Playhead and wall clock at a live stream's last position update - see
  // measureSilence(). Cleared by start(): standing still before it is
  // expected, not heard.
  private silenceAnchor: { position: number; at: number } | null = null

  onTimeUpdate: ((position: number) => void) | null = null
  onEnded: (() => void) | null = null
  onError: ((message: string) => void) | null = null
  onDurationChange: ((duration: number) => void) | null = null
  /** Where the buffered stretch around the playhead ends, in onTimeUpdate's
   * seconds - the seek bar's lighter band. See reportBuffered(). */
  onBufferedChange: ((end: number) => void) | null = null
  /** True while a dropped connection is being retried, false once it lands
   * or gives up. Separate from onError because a retry is not a failure;
   * the store shows it for radio only, where a drop is audible at once. */
  onReconnectStateChange: ((reconnecting: boolean) => void) | null = null
  /** Fires when the reconnect ladder has run out, so a station can offer
   * the listener its Reconnect button (RadioLiveStatus.vue). Alongside
   * onError, not instead: giving up is still a playback failure. */
  onConnectionLost: (() => void) | null = null
  /** Fires when what should be playing cannot be played: broken, missing or
   * in a format this browser does not know. Alongside onError, like
   * onConnectionLost, and never for a source that is only loaded - whoever
   * moves on from here starts sound. */
  onUnplayable: (() => void) | null = null
  /** Fires once a live stream's sound is back after a gap, with its length -
   * the one measurement of a gap that holds wherever the listener is; the
   * relay never sees a stall that buffers on the way swallow. */
  onSilence: ((seconds: number) => void) | null = null
  /** Fires each time the element actually starts producing sound - a
   * start, a resume, the next track, a reconnect landing. */
  onPlaying: (() => void) | null = null
  /** Fires when the browser paused the element on its own - Bluetooth or
   * headphones disconnecting, an incoming call - rather than through
   * pause() below. */
  onExternalPause: (() => void) | null = null

  constructor() {
    this.audio = this.createElement()
    // Built now, before anything plays: createMediaElementSource() reroutes
    // the element with an audible dropout on Chromium, which should land on
    // silence rather than a playing song. A failure only costs the graph's
    // features, never plain playback.
    if (webAudioAllowed()) {
      try {
        this.setupAnalyser()
      } catch (error) {
        console.error('[audio-engine] Failed to set up analyser:', error)
      }
    }
    // The network is back: no need to sit out the rest of a backoff step.
    window.addEventListener('online', () => this.retryNow())
  }

  /** An element wired to report as the engine's - only while it is the
   * current one: a song fading out (crossfadeNext()) has nothing to say. */
  private createElement(): HTMLAudioElement {
    const element = new Audio()
    const on = (event: string, listener: () => void): void =>
      element.addEventListener(event, () => {
        if (element === this.audio) listener()
      })
    // Otherwise the analyser taps a "tainted" source (a different port is
    // another origin) and reads back silence. connect's CORS allows the
    // app's origin.
    element.crossOrigin = 'anonymous'
    // Without it some browsers (mobile Chrome on cellular) buffer only
    // enough to start, and a short reception gap becomes a dropout.
    element.preload = 'auto'
    on('timeupdate', () => {
      const position = this.audio.currentTime + this.positionOffset
      // Some platforms keep firing 'timeupdate' at a stalled playhead, so
      // only a position that moved counts as progress.
      if (position !== this.lastKnownPosition) {
        this.lastProgressAt = Date.now()
        if (this.liveStream) this.measureSilence(position)
        // The one sign of delivery that always arrives: 'playing' only
        // follows a stall the element itself noticed, and the watchdog also
        // reports ones it never did.
        this.reportReconnecting(false)
      }
      this.lastKnownPosition = position
      this.onTimeUpdate?.(position)
    })
    on('ended', () => {
      // A station has no end: this is its connection closed cleanly (the
      // station, or the relay restarting). The watchdog cannot catch it -
      // an ended element reads as paused.
      if (this.liveStream && this.reconnectUrl !== null) {
        console.warn(
          `[audio-engine] ${this.reconnectUrl} ended — treating it as a dropped connection`,
        )
        this.reconnectOnDrop('ended')
        return
      }
      // A transcode has no length, so a connection lost mid-track arrives
      // as a clean 'ended'. The track's length is known here, though, and
      // a stream that stopped a minute short of it did not end.
      if (this.endedEarly()) {
        console.warn(
          `[audio-engine] stream ended at ${this.lastKnownPosition.toFixed(1)}s of ` +
            `${this.expectedDuration?.toFixed(1)}s — treating it as a dropped connection`,
        )
        this.earlyEnds++
        this.positionAtLastEarlyEnd = this.lastKnownPosition
        this.reconnectOnDrop('ended-early')
        return
      }
      this.onEnded?.()
    })
    // Playing again resets the ladder, so the next drop gets all its
    // attempts.
    on('playing', () => {
      this.reconnectAttempts = 0
      this.dropStartedAt = null
      // Unconditional, not through reportReconnecting(): the store can show
      // the state on its own (reconnectRadio() sets it before loading).
      this.reconnecting = false
      this.onReconnectStateChange?.(false)
      this.skippingOn = false
      this.beginFade()
      this.onPlaying?.()
    })
    // A pause the browser made (Bluetooth gone, a call). Ours clears
    // playWanted first; a track's end arrives with `ended` set.
    on('pause', () => {
      if (!this.playWanted || !this.audio.paused || this.audio.ended) return
      this.pause()
      this.onExternalPause?.()
    })
    on('error', () => {
      const code = (this.audio.error as { code?: number } | null)?.code
      // A retry answered with a 502 is reported as NOT_SUPPORTED, but the
      // song played before: the server is still away, not the song broken.
      const stillAway = code === MEDIA_ERR_SRC_NOT_SUPPORTED && this.reconnectAttempts > 0
      if ((code === MEDIA_ERR_NETWORK || stillAway) && this.reconnectUrl !== null) {
        console.warn(`[audio-engine] ${this.reconnectUrl} reported a network error — reconnecting`)
        this.reconnectOnDrop('network-error')
        return
      }
      this.reconnectUrl = null
      this.sourceFailed = true
      this.releaseOutgoing()
      if (code === MEDIA_ERR_DECODE && this.failedAtSongEnd()) {
        console.warn('[audio-engine] decode error at the very end, treating the song as ended')
        this.endedByError = true
        this.onEnded?.()
        return
      }
      this.onError?.(this.audio.error?.message ?? 'Playback error')
      const unplayable = code === MEDIA_ERR_DECODE || code === MEDIA_ERR_SRC_NOT_SUPPORTED
      if (unplayable && this.playWanted) this.onUnplayable?.()
    })
    on('durationchange', () => {
      // Never from an offset stream or a mix: the element works out the
      // length of what it was sent (1:10 for a song resumed at 3:00), not
      // the song's.
      if (this.offsetStream || this.mixStream) return
      if (Number.isFinite(this.audio.duration)) this.onDurationChange?.(this.audio.duration)
    })
    // 'progress' as data arrives; 'seeked' for a seek into a stretch
    // already buffered, which fires no 'progress'.
    on('progress', () => {
      this.reportBuffered()
    })
    on('seeked', () => {
      this.reportBuffered()
    })
    return element
  }

  /** Reports the end of the buffered range that contains the playhead - a
   * seek can leave an abandoned range in `buffered` beside the new one. 0
   * when nothing covers it, drawn as no band.
   *
   * Always 0 for an offset stream: without a length the browser cannot map
   * held bytes to seconds, and `buffered` only says how far the demuxer has
   * parsed. Measured on Chromium 151: a flat 2.3-2.4s for a whole track
   * while ~9.5 MiB (seven minutes) was held - a band saying "about to run
   * dry" on a healthy stream. */
  private reportBuffered(): void {
    if (this.offsetStream) {
      this.onBufferedChange?.(0)
      return
    }
    const { buffered, currentTime } = this.audio
    let end = 0
    for (let i = 0; i < buffered.length; i++) {
      if (buffered.start(i) <= currentTime && currentTime <= buffered.end(i)) {
        end = buffered.end(i)
        break
      }
    }
    // 0 means "nothing", not a position to shift.
    this.onBufferedChange?.(end === 0 ? 0 : end + this.positionOffset)
  }

  /** Whether playback had reached the song's last moments. Never for a
   * station or a mix, whose stream does not end with a song. */
  private failedAtSongEnd(): boolean {
    if (this.liveStream || this.mixStream) return false
    const length = this.offsetStream ? this.expectedDuration : this.audio.duration
    if (length === null || !Number.isFinite(length)) return false
    // Failing before playing anything is not an end - under repeat-one it
    // would start over forever.
    if (this.audio.currentTime <= 0) return false
    const position = this.audio.currentTime + this.positionOffset
    return position >= length - DECODE_END_TOLERANCE_SECONDS
  }

  /** Whether the offset stream that just ended was cut off short of the
   * track's length. False without a length to compare against.
   *
   * Its own budget, not the reconnect ladder's: that one resets on
   * 'playing', which a server handing out half a second and hanging up
   * reaches every time. This one resets on real progress
   * (EARLY_END_PROGRESS_SECONDS), so a long track on a flaky link keeps its
   * retries and one that cannot be produced stops after MAX_EARLY_ENDS. */
  private endedEarly(): boolean {
    if (!this.offsetStream || this.reconnectUrl === null) return false
    if (this.expectedDuration === null) return false
    if (this.lastKnownPosition >= this.expectedDuration - EARLY_END_TOLERANCE_SECONDS) return false
    if (this.lastKnownPosition - this.positionAtLastEarlyEnd >= EARLY_END_PROGRESS_SECONDS) {
      this.earlyEnds = 0
    }
    return this.earlyEnds < MAX_EARLY_ENDS
  }

  /** Compares how far the playhead moved with the wall-clock time since the
   * last update - off the element's clock, so it stays exact where timers
   * are throttled. A reconnect in between counts as silence too. */
  private measureSilence(position: number): void {
    const now = Date.now()
    const anchor = this.silenceAnchor
    this.silenceAnchor = { position, at: now }
    if (anchor === null) return
    const silent = (now - anchor.at) / 1000 - (position - anchor.position)
    if (silent >= SILENCE_REPORT_SECONDS) this.onSilence?.(silent)
  }

  /** onReconnectStateChange, only on a change. */
  private reportReconnecting(reconnecting: boolean): void {
    if (this.reconnecting === reconnecting) return
    this.reconnecting = reconnecting
    this.onReconnectStateChange?.(reconnecting)
  }

  /** Reconnects after a dropped connection: the same stream from the last
   * position, with a growing backoff, until the ladder runs out. Quiet
   * while retrying - no onError, so a short tunnel does not flip the UI out
   * of "playing". */
  private reconnectOnDrop(reason: ReconnectReason): void {
    // 'ended' and 'error' can both land for one failed load; a second timer
    // would open two connections.
    if (this.reconnectTimer !== null) return
    // A paused element (after a cast ends, a mix held paused) loses its
    // connection routinely; a retry's play() would start unasked sound.
    if (!this.playWanted) {
      this.droppedWhilePaused = reason
      return
    }
    const delaySeconds = this.nextReconnectDelay()
    if (delaySeconds === null) {
      this.giveUp('after dropped connection')
      return
    }
    this.reportReconnecting(true)
    this.reconnectAttempts++
    const attempt = this.reconnectAttempts
    const retry = (): void => {
      this.reconnectTimer = null
      this.pendingRetry = null
      if (!this.reloadAfterDrop(reason, attempt)) return
      // A connection still down fires 'error' again, which brings the next
      // step.
      void this.audio.play().catch(() => {})
    }
    this.pendingRetry = retry
    this.reconnectTimer = setTimeout(retry, delaySeconds * 1000)
  }

  /** Points the element at the dropped stream again, from where playback
   * had reached - the part of a reconnect that does not start playback.
   * False when there is nothing to reconnect. */
  private reloadAfterDrop(reason: ReconnectReason, attempt: number): boolean {
    const url = this.reconnectUrl
    if (url === null) return false
    this.cancelStartPositionRetry?.()
    if (this.offsetStream && this.urlForPosition) {
      // Nothing to seek back to in a stream without a length: ask for the
      // audio from where playback had got to instead.
      this.positionOffset = this.lastKnownPosition
      this.audio.src = this.urlForPosition(this.lastKnownPosition)
    } else if (this.liveStream) {
      this.audio.src = this.withReconnectReason(url, reason, attempt)
      // Served only from its live edge, so no start position - but the
      // elapsed readout carries over.
      this.positionOffset = this.lastKnownPosition
    } else {
      this.audio.src = url
      this.applyStartPosition(this.lastKnownPosition)
    }
    // A full stall budget of its own, or the watchdog condemns the new
    // connection before its first byte.
    this.lastProgressAt = Date.now()
    this.onBufferedChange?.(0)
    return true
  }

  /** How long to wait before the next attempt, or null when there should
   * be none. Called before the attempt is counted. */
  private nextReconnectDelay(): number | null {
    const attempt = this.reconnectAttempts + 1
    if (!this.liveStream) {
      if (attempt > MAX_RECONNECT_ATTEMPTS) return null
      return Math.min(2 ** (attempt - 1), MAX_RECONNECT_DELAY_SECONDS)
    }
    const now = Date.now()
    this.dropStartedAt ??= now
    if (now - this.dropStartedAt >= LIVE_RECONNECT_WINDOW_SECONDS * 1000) return null
    return LIVE_RECONNECT_DELAYS_SECONDS[attempt - 1] ?? LIVE_RETRY_INTERVAL_SECONDS
  }

  /** Runs a retry that is waiting out its backoff right away. */
  private retryNow(): void {
    const retry = this.pendingRetry
    if (this.reconnectTimer === null || retry === null) return
    clearTimeout(this.reconnectTimer)
    retry()
  }

  /** The relay URL with the reconnect's cause attached, for the backend
   * log - a phone's console is out of reach, and the reconnect is a request
   * to Beacon anyway. A gap in `attempt` shows one that never arrived.
   * Only on Beacon's own relay; a station's address is left alone. */
  private withReconnectReason(url: string, reason: ReconnectReason, attempt: number): string {
    if (!this.holdsConnection) return url
    const separator = url.includes('?') ? '&' : '?'
    return `${url}${separator}reconnect=${reason}&attempt=${attempt}`
  }

  /** Starts watching for a playhead that stopped moving (LIVE_STALL_SECONDS).
   * Armed from start(), so only while sound is wanted - a paused playhead
   * stands still legitimately. A plain file needs none: it has a buffer and
   * an 'error' event of its own. */
  private armStallWatchdog(): void {
    this.disarmStallWatchdog()
    if (!this.watchedForStalls()) return
    this.lastProgressAt = Date.now()
    this.lastStallCheckAt = Date.now()
    this.stallTimer = setInterval(() => this.checkForStall(), LIVE_STALL_CHECK_MS)
  }

  /** The kinds of stream whose failure produces no 'error' event of its
   * own: a station, and a transcode served without a length. */
  private watchedForStalls(): boolean {
    return this.liveStream || this.offsetStream
  }

  /** How long this stream's playhead may stand still before the connection
   * counts as dropped. */
  private stallBudgetSeconds(): number {
    return this.liveStream ? LIVE_STALL_SECONDS : TRANSCODE_STALL_SECONDS
  }

  private disarmStallWatchdog(): void {
    if (this.stallTimer === null) return
    clearInterval(this.stallTimer)
    this.stallTimer = null
  }

  /** One tick of the watchdog; a stall takes the same path as an 'error'. */
  private checkForStall(): void {
    const now = Date.now()
    const sinceLastCheck = now - this.lastStallCheckAt
    this.lastStallCheckAt = now
    // Paused (or between a reconnect's src and its play()), or a retry
    // already waiting. Before the late-tick branch: waking a machine must
    // not start sound paused before it slept.
    if (!this.watchedForStalls() || this.audio.paused) return
    if (this.reconnectUrl === null || this.reconnectTimer !== null) return
    if (sinceLastCheck > LIVE_STALL_CHECK_MS + STALL_CHECK_LATE_MS) {
      this.handleTickAfterAbsence(now, sinceLastCheck)
      return
    }
    const budget = this.stallBudgetSeconds()
    const stalledForMs = now - this.lastProgressAt
    if (stalledForMs < budget * 1000) return

    if (!this.holdsConnection) {
      console.warn(
        `[audio-engine] ${this.reconnectUrl} stopped advancing for ${budget}s — treating it as a dropped connection`,
      )
      this.reconnectOnDrop('stalled')
      return
    }
    // Held: report it and wait - see LIVE_HOLD_SECONDS.
    if (stalledForMs < LIVE_HOLD_SECONDS * 1000) {
      this.reportReconnecting(true)
      return
    }
    console.warn(
      `[audio-engine] ${this.reconnectUrl} held for ${LIVE_HOLD_SECONDS}s with nothing arriving — reconnecting`,
    )
    this.reconnectOnDrop('stalled')
  }

  /** A watchdog tick long after it was due (STALL_CHECK_LATE_MS): the gap
   * timed this process not running, so it does not count towards giving
   * up, and the budget starts again. What can be asked is whether the
   * playhead moved meanwhile. If it did, the stream survived. If not, an
   * unheld connection did not survive being ignored and is reconnected
   * now rather than after another budget of silence. A held one waits
   * while the absence was shorter than LIVE_HOLD_SECONDS - routine on a
   * phone, whose background timers are throttled - since the relay's queue
   * still has the missing seconds. */
  private handleTickAfterAbsence(now: number, absentForMs: number): void {
    this.lastProgressAt = now
    // Off the element, not a 'timeupdate' that may be a minute away.
    if (this.audio.currentTime + this.positionOffset !== this.lastKnownPosition) return
    if (this.holdsConnection && absentForMs < LIVE_HOLD_SECONDS * 1000) {
      this.reportReconnecting(true)
      return
    }
    console.warn(
      `[audio-engine] ${this.reconnectUrl} did not advance while this process was away — reconnecting`,
    )
    this.reconnectOnDrop('absence')
  }

  /** Stops trying: nothing automatic is left to try, and for a station
   * the listener is offered the decision instead (see onConnectionLost). */
  private giveUp(reason: string): void {
    const url = this.reconnectUrl
    this.reconnectUrl = null
    this.sourceFailed = true
    this.releaseOutgoing()
    this.disarmStallWatchdog()
    console.error(`[audio-engine] Giving up on ${url} ${reason}`)
    // Unconditional for the same reason as 'playing' — see the listener.
    this.reconnecting = false
    this.onReconnectStateChange?.(false)
    this.onConnectionLost?.()
    this.onError?.('Playback error: connection lost')
  }

  /** Drops a scheduled retry but keeps the stream reconnectable - what a
   * pause wants: the retry must not bring sound back, a later drop is an
   * ordinary one. */
  private cancelPendingReconnect(): void {
    if (this.reconnectTimer === null) return
    // The connection is still gone: the next start() fetches it again.
    if (this.reconnectUrl !== null) this.droppedWhilePaused ??= 'network-error'
    clearTimeout(this.reconnectTimer)
    this.reconnectTimer = null
    this.pendingRetry = null
    this.reportReconnecting(false)
  }

  /** The same, and nothing may reconnect this stream any more: for a stop or
   * a new source. Not for a pause - a paused transcode is exactly what the
   * far end stops holding open. */
  private cancelReconnect(): void {
    this.cancelPendingReconnect()
    this.reconnectUrl = null
    this.droppedWhilePaused = null
  }

  /** Loads `url` at `startPosition` without starting playback - a paused
   * song restored after a reload. `gain` is the linear ReplayGain factor
   * (services/replayGain.ts), always written so no song inherits the last
   * one's. `hls` marks an HLS playlist, `mix` a whole mix. */
  load(url: string, startPosition = 0, gain = 1, { hls = false, mix = false } = {}): void {
    this.loadSource(url, startPosition, gain, false, false, hls)
    this.mixStream = mix
  }

  /** Loads and starts a transcode that begins at `seconds` and carries no
   * length (routes/local_stream.py with `start`). The element cannot seek
   * in it: its position is its clock plus `seconds`, and a seek or a
   * reconnect fetches the stream again through `urlFor`. The alternative,
   * a declared `bitrate x duration` length, only seeks right where the
   * encoder hits the bitrate exactly - LAME's CBR mp3 and nothing else.
   *
   * `duration` is the track's real length, to tell a cut-off stream from a
   * finished one; without it a truncated stream moves on to the next song. */
  playFrom(
    urlFor: (seconds: number) => string,
    seconds: number,
    gain = 1,
    duration: number | null = null,
  ): void {
    this.loadFrom(urlFor, seconds, gain, duration)
    this.start()
  }

  /** playFrom() without starting playback — the paused-restore counterpart,
   * matching load() against play(). */
  loadFrom(
    urlFor: (seconds: number) => string,
    seconds: number,
    gain = 1,
    duration: number | null = null,
  ): void {
    this.loadSource(urlFor(seconds), seconds, gain, false, true)
    this.urlForPosition = urlFor
    this.expectedDuration = duration
  }

  /** The length of the offset stream that is playing, once it becomes
   * known after the start - a mix (see services/playback/localMix.ts)
   * learns where it ends only while it plays. Until then a mix is started
   * with an infinite one, so a connection that closes early is taken up
   * again rather than ending playback. */
  setExpectedDuration(seconds: number | null): void {
    if (this.offsetStream) this.expectedDuration = seconds
  }

  /** Loads and starts a radio station: no length, no position, no end. No
   * start position is ever written, the stall watchdog runs, and the
   * reconnect ladder is a time window ending in onConnectionLost.
   *
   * `holdsConnection` says the other end is Beacon's relay
   * (/stream/radio-local), queueing the station for this element - a stall
   * then means "wait", not "reconnect". See LIVE_HOLD_SECONDS. */
  playLive(url: string, options: { holdsConnection?: boolean } = {}): void {
    this.loadSource(url, 0, 1, true)
    this.holdsConnection = options.holdsConnection ?? false
    this.start()
  }

  private loadSource(
    url: string,
    startPosition: number,
    gain: number,
    live: boolean,
    offsetStream = false,
    hls = false,
  ): void {
    this.cancelStartPositionRetry?.()
    this.cancelReconnect()
    this.playWanted = false
    this.disarmStallWatchdog()
    this.liveStream = live
    this.holdsConnection = false
    this.offsetStream = offsetStream
    this.hlsStream = hls
    this.mixStream = false
    this.positionOffset = offsetStream ? startPosition : 0
    // Cleared here so no source inherits the last one's; loadFrom() sets
    // both again.
    this.urlForPosition = null
    this.expectedDuration = null
    this.earlyEnds = 0
    this.positionAtLastEarlyEnd = startPosition
    this.sourceFailed = false
    this.endedByError = false
    this.sourceSeq++
    this.reconnectUrl = url
    this.reconnectAttempts = 0
    this.dropStartedAt = null
    this.reconnecting = false
    this.lastKnownPosition = startPosition
    this.swapForFade(hls)
    this.audio.src = url
    // Not for a station (no position) nor an offset stream, whose start is
    // in its URL and which has no length to seek within.
    if (!live && !offsetStream) this.applyStartPosition(startPosition)
    this.setReplayGain(gain)
    // Or the seek bar flashes the previous song's band until 'progress'.
    this.onBufferedChange?.(0)
  }

  /** Writes `position` now and again from 'loadedmetadata' if it did not
   * stick: Chromium applies a currentTime written before metadata, Safari
   * drops it (or throws InvalidStateError) and starts from 0. */
  private applyStartPosition(position: number): void {
    if (position <= 0) return
    this.writePosition(position)
  }

  /** applyStartPosition() without the shortcut: a seek to 0 still moves a
   * playhead that is elsewhere.
   *
   * HLS waits until the player holds media: Safari's HLS player hangs on an
   * earlier seek ('seeking' with no 'seeked', the clock standing still, all
   * later seeks stuck), and on EXT-X-START the same way. Traced on an
   * iPhone, 2026-10-10. */
  private writePosition(position: number): void {
    if (this.hlsStream && this.audio.readyState < HTMLMediaElement.HAVE_FUTURE_DATA) {
      this.applyPositionOn('canplay', position)
      return
    }
    try {
      this.audio.currentTime = position
    } catch (error) {
      // InvalidStateError before metadata, on the browsers the retry is for.
      console.debug('[audio-engine] Deferring start position until metadata:', error)
    }
    this.applyPositionOn('loadedmetadata', position)
  }

  /** Writes `position` once `event` fires, unless the element is already
   * there. seek() and every new source cancel it. */
  private applyPositionOn(event: 'loadedmetadata' | 'canplay', position: number): void {
    const retry = (): void => {
      this.cancelStartPositionRetry = null
      // A seek since then cancelled this, so a difference means the early
      // write was dropped.
      if (Math.abs(this.audio.currentTime - position) > SEEK_TOLERANCE_SECONDS) {
        this.audio.currentTime = position
      }
    }
    this.audio.addEventListener(event, retry, { once: true })
    this.cancelStartPositionRetry = () => {
      this.cancelStartPositionRetry = null
      this.audio.removeEventListener(event, retry)
    }
  }

  play(
    url: string,
    startPosition = 0,
    gain = 1,
    options: { hls?: boolean; mix?: boolean } = {},
  ): void {
    this.load(url, startPosition, gain, options)
    this.start()
  }

  /** The one place play() is called. Its rejection is reported: the
   * autoplay policy's NotAllowedError fires no 'error' event, and would
   * leave the UI playing over silence. */
  private start(): void {
    // The one place sure to run inside the user's gesture.
    this.resumeContext()
    this.playWanted = true
    const dropped = this.droppedWhilePaused
    if (dropped !== null) {
      this.droppedWhilePaused = null
      this.reloadAfterDrop(dropped, this.reconnectAttempts + 1)
    }
    this.armStallWatchdog()
    // Starting, or resuming, takes as long as it takes and is not a gap.
    this.silenceAnchor = null
    const source = this.sourceSeq
    void this.audio.play().catch((error: unknown) => {
      // A source that fails to load rejects this as well as firing 'error',
      // and by then onUnplayable may have started the next one.
      if (source !== this.sourceSeq) return
      // A DOMException, not reliably an Error subclass (jsdom's isn't).
      const { name, message } = (error ?? {}) as { name?: string; message?: string }
      // A new src superseding a pending play() - skipping quickly - not a
      // failure of the track that just started.
      if (name === 'AbortError') return
      // `||`: an empty message is no message.
      this.onError?.(message || 'Playback error')
    })
  }

  /** Whether crossfadeNext() can work here: it takes the graph, which a phone
   * goes without. */
  get canCrossfade(): boolean {
    return this.fadeNode !== null
  }

  /** The next source loaded fades in over the one playing, which goes on
   * from its buffer until then - for a song picked by hand. Does nothing
   * (the next source cuts in as ever) where there is no graph to fade in,
   * nothing is playing, or the last fade is still under way: skipping twice
   * means "get on with it". */
  crossfadeNext(seconds: number): void {
    const busy = this.outgoing !== null || this.armedFade !== null || this.skippingOn
    this.armedFade = null
    if (busy) {
      this.skippingOn = true
      return
    }
    const audible = this.playWanted && !this.audio.paused && !this.audio.ended
    if (!this.fadeNode || !audible || this.liveStream || this.sourceFailed) return
    this.armedFade = seconds
  }

  /** Before a new source is loaded: onto the other element if it is to fade
   * in, the old one playing on beside it. Not for HLS - Safari wants a click
   * for each element it lets play. */
  private swapForFade(hls: boolean): void {
    const seconds = this.armedFade
    this.releaseOutgoing()
    if (seconds === null || hls || !this.fadeNode) return
    const next = this.spare ?? this.createDeck()
    this.spare = null
    this.outgoing = { audio: this.audio, fade: this.fadeNode }
    this.outgoingLevel = 1
    this.audio = next.audio
    this.fadeNode = next.fade
    this.fadeNode.gain.cancelScheduledValues(0)
    this.fadeNode.gain.value = 0
    this.pendingFade = seconds
  }

  /** The new song is heard from here on, however long it took to arrive. */
  private beginFade(): void {
    const seconds = this.pendingFade
    if (seconds === null || !this.outgoing || !this.fadeNode) return
    this.pendingFade = null
    const now = this.audioContext!.currentTime
    const level = this.outgoingLevel
    const quarter = Math.PI / 2
    this.outgoing.fade.gain.setValueCurveAtTime(
      fadeCurve((t) => level * Math.cos(t * quarter)),
      now,
      seconds,
    )
    this.fadeNode.gain.setValueCurveAtTime(
      fadeCurve((t) => Math.sin(t * quarter)),
      now,
      seconds,
    )
    this.fadeTimer = setTimeout(() => {
      this.fadeTimer = null
      this.releaseOutgoing()
    }, seconds * 1000)
  }

  /** Lets go of the song fading out, and of a fade not begun. One cut short
   * leaves the current song at its full level. */
  private releaseOutgoing(): void {
    this.armedFade = null
    this.pendingFade = null
    const cutShort = this.fadeTimer !== null
    if (this.fadeTimer !== null) clearTimeout(this.fadeTimer)
    this.fadeTimer = null
    const deck = this.outgoing
    if (!deck) return
    this.outgoing = null
    this.spare = deck
    deck.audio.pause()
    deck.audio.removeAttribute('src')
    deck.audio.load()
    if (cutShort || this.fadeNode!.gain.value === 0) {
      this.fadeNode!.gain.cancelScheduledValues(0)
      this.fadeNode!.gain.value = 1
    }
  }

  private createDeck(): Deck {
    const audio = this.createElement()
    const fade = this.audioContext!.createGain()
    this.audioContext!.createMediaElementSource(audio).connect(fade)
    fade.connect(this.analyserNode!)
    return { audio, fade }
  }

  /** The song's ReplayGain factor, multiplied with the listener's volume.
   * Assigned, not ramped: it changes at a song boundary. A no-op without a
   * graph. */
  setReplayGain(multiplier: number): void {
    if (!this.gainNode) return
    // One node for both songs, so the one on its way out makes up for the
    // change on its own. Once it is fading its curve is set.
    if (this.pendingFade !== null && this.outgoing && multiplier > 0) {
      this.outgoingLevel *= this.gainNode.gain.value / multiplier
      this.outgoing.fade.gain.value = this.outgoingLevel
    }
    this.gainNode.gain.value = multiplier
  }

  pause(): void {
    // A pending retry must not resume sound; the stream stays
    // reconnectable for the next play.
    this.cancelPendingReconnect()
    this.releaseOutgoing()
    this.playWanted = false
    this.disarmStallWatchdog()
    this.audio.pause()
    this.suspendContext()
  }

  resume(): void {
    this.start()
  }

  stop(): void {
    this.cancelStartPositionRetry?.()
    this.cancelReconnect()
    this.releaseOutgoing()
    this.playWanted = false
    this.disarmStallWatchdog()
    this.audio.pause()
    this.audio.removeAttribute('src')
    this.audio.load()
    this.suspendContext()
  }

  seek(position: number): void {
    // Or a start position still waiting would undo this seek.
    this.cancelStartPositionRetry?.()
    // Seeking back means the song is no longer over; the source stays
    // failed, so play loads it again from here.
    this.endedByError = false
    this.lastKnownPosition = position
    const ready = this.hlsStream
      ? HTMLMediaElement.HAVE_FUTURE_DATA
      : HTMLMediaElement.HAVE_METADATA
    if (this.audio.readyState >= ready) {
      this.audio.currentTime = position
      return
    }
    // Before metadata (an iPhone loads none for a paused element), Safari
    // drops the write - the start position's retry covers it.
    this.writePosition(position)
  }

  /** Through the graph, because iOS ignores writes to the element's
   * `volume`; the element where there is no graph. Ramped: a stepped gain
   * clicks on every slider move. */
  setVolume(volume: number): void {
    const clamped = Math.min(1, Math.max(0, volume))
    if (!this.volumeNode || !this.audioContext) {
      this.audio.volume = clamped
      return
    }
    const now = this.audioContext.currentTime
    this.volumeNode.gain.cancelScheduledValues(now)
    this.volumeNode.gain.setTargetAtTime(clamped, now, 0.015)
  }

  get isPaused(): boolean {
    return this.audio.paused
  }

  /** True once the track has played to its end. A bare play() on an ended
   * element is unreliable across browsers - load it again instead. */
  get hasEnded(): boolean {
    return this.audio.ended || this.endedByError
  }

  /** True once the loaded source has failed for good: an error nothing
   * reconnects, or a reconnect ladder that ran out. Its connection is gone,
   * so resume() plays nothing - the source has to be loaded again. */
  get failed(): boolean {
    return this.sourceFailed
  }

  /** Wakes the graph's context. Built without a user gesture, it starts
   * 'suspended', and with the whole element routed through it that means no
   * sound at all - positions and 'ended' carry on in silence. Chromium
   * resumes it after the first gesture by itself; Safari does not, so
   * start() calls this. */
  private resumeContext(): void {
    if (this.audioContext?.state === 'suspended') void this.audioContext.resume()
  }

  /** The graph runs only while sound is wanted: a context left rendering
   * from a paused element may repeat its last block - heard on iOS as a
   * track's last half-second looping after pause. */
  private suspendContext(): void {
    if (this.audioContext?.state === 'running') void this.audioContext.suspend()
  }

  /** Routes the element through analyser, ReplayGain, equalizer and volume
   * to `destination` - once tapped, the element no longer reaches the
   * speakers by itself. */
  private setupAnalyser(): void {
    this.audioContext = new AudioContext()
    const source = this.audioContext.createMediaElementSource(this.audio)
    this.analyserNode = this.audioContext.createAnalyser()
    // Fine enough for the 1/6-octave bands (services/visualizerBands.ts) to
    // resolve the low end. Not 16384: the window is the time slice (4096 ≈
    // 93ms, 16384 ≈ 372ms), and the longer one visibly smeared kicks and
    // hi-hats. Same as connect/core/audio_analysis.py's cast window.
    this.analyserNode.fftSize = 4096
    // 0.6 read as jumpy. A small effect beside the bars' own easing.
    this.analyserNode.smoothingTimeConstant = 0.7
    // The default -100/-30dB leaves music hovering low in the bars. Matches
    // audio_analysis.py's _MIN_DB/_MAX_DB, so local and cast read alike.
    this.analyserNode.minDecibels = -85
    this.analyserNode.maxDecibels = -25
    // ReplayGain after the analyser, so the visualizer sees the song's own
    // energy. Volume on a node of its own, last: the two are written
    // independently and would overwrite each other's factor on one node.
    this.gainNode = this.audioContext.createGain()
    this.volumeNode = this.audioContext.createGain()
    // After the analyser too: the visualizer and the lights follow the
    // music, not the curve.
    this.eqHeadroomNode = this.audioContext.createGain()
    const fade = this.audioContext.createGain()
    this.eqBands = EQ_FREQUENCIES.map((frequency) => {
      const band = this.audioContext!.createBiquadFilter()
      band.type = 'peaking'
      band.frequency.value = frequency
      band.Q.value = EQ_Q
      band.gain.value = 0
      return band
    })
    source.connect(fade)
    fade.connect(this.analyserNode)
    this.analyserNode.connect(this.gainNode)
    this.gainNode.connect(this.eqHeadroomNode)
    this.eqBands.reduce<AudioNode>((from, band) => {
      from.connect(band)
      return band
    }, this.eqHeadroomNode)
    this.setOtherFilters([])
    this.volumeNode.connect(this.audioContext.destination)
    this.fadeNode = fade
  }

  /** Puts `filters` between the fixed bands and the volume node. Unlike
   * the fixed bands, a filter's shape cannot be eased (Web Audio's own
   * shelves ignore Q, so these are IIRFilterNodes with fixed
   * coefficients): a new set is a new chain, faded in over the old one,
   * which goes once it is silent. Only an imported profile's filters come
   * here, so this happens on picking a profile, not while dragging. */
  private setOtherFilters(filters: readonly EqualizerBand[]): void {
    const context = this.audioContext!
    const key = JSON.stringify(filters)
    if (this.eqOthers?.key === key) return
    const entry = context.createGain()
    const nodes: AudioNode[] = [
      entry,
      ...filters.map((band) => {
        const { feedforward, feedback } = biquadCoefficients(band, context.sampleRate)
        return context.createIIRFilter(feedforward, feedback)
      }),
    ]
    nodes.reduce((from, node) => {
      from.connect(node)
      return node
    })
    this.eqBands.at(-1)!.connect(entry)
    nodes.at(-1)!.connect(this.volumeNode!)
    const previous = this.eqOthers
    this.eqOthers = { key, nodes }
    if (!previous) return
    const now = context.currentTime
    entry.gain.value = 0
    entry.gain.setTargetAtTime(1, now, EQ_RAMP_SECONDS)
    ;(previous.nodes[0] as GainNode).gain.setTargetAtTime(0, now, EQ_RAMP_SECONDS)
    // Ten time constants: a hundred-thousandth of where it started.
    setTimeout(
      () => previous.nodes.forEach((node) => node.disconnect()),
      EQ_RAMP_SECONDS * 10 * 1000,
    )
  }

  /** This device's equalizer curve (services/equalizer.ts's toBands());
   * empty for none. Eased rather than set, since it moves while a slider
   * is dragged with music playing. A no-op without a graph, like
   * ReplayGain. */
  setEqualizer(bands: readonly EqualizerBand[]): void {
    if (!this.audioContext || !this.eqHeadroomNode) return
    const now = this.audioContext.currentTime
    const { gains, others } = splitBands(bands)
    this.eqBands.forEach((node, i) => node.gain.setTargetAtTime(gains[i]!, now, EQ_RAMP_SECONDS))
    this.setOtherFilters(others)
    this.eqHeadroomNode.gain.setTargetAtTime(10 ** (-headroomDb(bands) / 20), now, EQ_RAMP_SECONDS)
  }

  /** Whether this device's volume can be set here at all: on a phone the
   * element's `volume` is read-only and the graph is left out
   * (webAudioAllowed()), so only the hardware buttons can. */
  get canSetVolume(): boolean {
    return this.volumeNode !== null
  }

  /** Seconds received ahead of the playhead. For a station this is exactly
   * how far behind the source the listener is - the burst arrives at once,
   * then plays at 1x - so stores/playback.ts holds a new title back by it.
   * 0 for nothing buffered, and for "no idea". */
  get bufferedAhead(): number {
    const { buffered, currentTime } = this.audio
    for (let i = 0; i < buffered.length; i++) {
      if (buffered.start(i) <= currentTime && currentTime <= buffered.end(i)) {
        return Math.max(0, buffered.end(i) - currentTime)
      }
    }
    return 0
  }

  /** Whether there is a local analyser to read - not where the graph was
   * left out or failed. Casting reads its frames from connect instead. */
  get hasAnalyser(): boolean {
    return this.analyserNode !== null
  }

  /** For the Now Playing visualizer; throws without a graph. */
  getAnalyser(): AnalyserNode {
    if (!this.audioContext || !this.analyserNode) {
      throw new Error('Web Audio analyser unavailable')
    }
    this.resumeContext()
    return this.analyserNode
  }
}

let instance: AudioEngine | null = null

export function getAudioEngine(): AudioEngine {
  if (!instance) instance = new AudioEngine()
  return instance
}

// A hot swap of this file would leave the old, audibly playing instance
// running unreferenced beside a silent new one. Vite has no hot.decline()
// any more, so accepting and invalidating forces a full reload instead.
if (import.meta.hot) {
  import.meta.hot.accept(() => {
    import.meta.hot!.invalidate(
      'services/audioEngine.ts holds a singleton instance that cannot be safely hot-reloaded',
    )
  })
}
