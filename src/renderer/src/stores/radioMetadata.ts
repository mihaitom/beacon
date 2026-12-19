import { defineStore } from 'pinia'
import { getAudioEngine } from '@/services/audioEngine'
import { pollingAllowed } from '@/services/connect/pollGate'
import {
  fetchRadioMetadata,
  fetchRadioTitleHistory,
  searchRadioTitleHistory,
  RADIO_TITLE_PAGE_SIZE,
  type RadioTitleEntry,
} from '@/services/connect/radioMetadata'
import { createSequenceGuard } from '@/services/playback/sequenceGuard'
import { exactMatchingEnabled } from '@/services/textSearch'
import { usePlaybackStore } from './playback'

// A title held back until this device's buffer has played out to it - see
// poll(). Kept so a repeat poll does not re-arm the hold, with the station
// it belongs to.
let pendingTitle: { title: string | null; url: string } | null = null
let pendingTitleTimer: ReturnType<typeof setTimeout> | null = null

// A loadOlder() page is out. Not state: nothing renders it.
let pageInFlight = false

// Only the newest search writes, or a slow "wond" lands under "wonder".
const searchGuard = createSequenceGuard()

// The faster poll after a station starts (startCatchup()): about 20s of
// it, enough for a slow relay to connect, before the 8s interval takes
// over.
const CATCHUP_INTERVAL_MS = 1000
const CATCHUP_TRIES = 20

let catchupTimer: ReturnType<typeof setInterval> | null = null

function stopCatchup(): void {
  if (catchupTimer !== null) clearInterval(catchupTimer)
  catchupTimer = null
}

// A ceiling on the title hold in poll(). The buffer is normally a few
// seconds; a title held for a minute is worse than one shown early.
const MAX_TITLE_HOLD_SECONDS = 30

export interface RadioMetadataState {
  /** The station's ICY "now playing" tag; null before the first one and
   * for a station without any. */
  nowPlaying: string | null
  /** The titles the station has played, newest first, as far as fetched:
   * the first poll brings the newest page, later polls only what is newer,
   * scrolling back loadOlder(). Kept per station by the backend.
   *
   * Almost unfiltered: programme names and slogans come through the same
   * field in the same "Artist - Title" shape as songs, so nothing can drop
   * one without the other. Only ad breaks are dropped, by the backend
   * (connect/core/radio_ads.py). */
  titleLog: RadioTitleEntry[]
  /** Whether titleLog reaches back to the start of the backend's log - known
   * from a page that came back short. */
  titleLogComplete: boolean
  /** A search over the station's whole log and what it matched, beside
   * titleLog rather than filtering it, so dropping the search needs no
   * refetch. */
  searchQuery: string
  searchResults: RadioTitleEntry[]
  /** A search is out - shown as such, not as "nothing found". */
  searchPending: boolean
  /** What the station declares in its ICY headers (kbps, codec) - the
   * station's own, not what Beacon re-encodes it to. Null where it declares
   * nothing. */
  bitrate: number | null
  codec: string | null
  /** What Beacon's relay hands this device and why, where it does not pass
   * the station through - for the stream panel during local playback. */
  relayBitrate: number | null
  relayReason: string | null
  relayContentType: string | null
}

/** What the backend knows about the station that is playing: its tag, its
 * title log, what it broadcasts at. Not playback state, so not in the
 * playback store; it reads playback.radioStation and never writes it. The
 * poll runs from the playback store's init(). */
export const useRadioMetadataStore = defineStore('radioMetadata', {
  state: (): RadioMetadataState => ({
    nowPlaying: null,
    titleLog: [],
    titleLogComplete: false,
    searchQuery: '',
    searchResults: [],
    searchPending: false,
    bitrate: null,
    codec: null,
    relayBitrate: null,
    relayReason: null,
    relayContentType: null,
  }),

  getters: {
    /** Whitespace alone is not a search, and must not hide the log. */
    hasActiveSearch: (state): boolean => state.searchQuery.trim() !== '',
  },

  actions: {
    /** One round of the metadata poll: the title, the log since its newest
     * entry, the bitrate. From connect's own watch - an <audio> element
     * never sees ICY data. A no-op without a station. */
    poll(): void {
      const playback = usePlaybackStore()
      const station = playback.radioStation
      if (!station) return
      // Without a newest entry the backend sends a page. A title being held
      // back is not in the log yet, so it is simply delivered again.
      fetchRadioMetadata(this.titleLog[0]?.at)
        .then((metadata) => {
          // Both sides may have moved on: this client to another station,
          // or the backend not yet to this one - a relayed station becomes
          // current there only once the relay has connected, and until then
          // it answers for the previous station. Applied, that history stuck
          // under this station's name for good, since later polls only ask
          // for newer entries. A null url (nothing current there yet, or an
          // older connect) is no mismatch.
          if (playback.radioStation?.streamUrl !== station.streamUrl) return
          if (metadata.url !== null && metadata.url !== station.streamUrl) return
          // Only an answer naming this station ends the catch-up; a null one
          // means the backend is not there yet.
          if (metadata.url === station.streamUrl) stopCatchup()
          // These describe the station, not a moment in it: no hold.
          this.bitrate = metadata.bitrate
          this.codec = metadata.codec
          this.relayBitrate = metadata.relayBitrate
          this.relayReason = metadata.relayReason
          this.relayContentType = metadata.relayContentType

          const showTitle = () => {
            this.nowPlaying = metadata.title
            this.applyDelta(metadata.history)
          }
          // The log does not wait on the buffer, except for the held title,
          // so its top row never runs ahead of the line above it. The page's
          // own length decides completeness.
          const applyLog = (heldTitle: string | null): void => {
            if (heldTitle === null) {
              this.applyDelta(metadata.history)
              return
            }
            this.applyDelta(
              metadata.history.filter(
                (entry, index) => !(index === 0 && entry.title === heldTitle),
              ),
              metadata.history.length,
            )
          }
          // No new title; the log still moves.
          if (metadata.title === this.nowPlaying || metadata.title === pendingTitle?.title) {
            if (pendingTitleTimer === null) this.applyDelta(metadata.history)
            else applyLog(metadata.title)
            return
          }

          // The tag is read at the live edge while this device plays out of
          // a buffer, so it is held back by what is buffered ahead
          // (bufferedAhead). Not while casting: the speaker's buffer cannot
          // be measured from here.
          //
          // Measured 2026-09-06 on a relayed station: 2.4s half a minute
          // in, 0.3s twelve minutes in - the relay delivers at exactly 1x,
          // so the head start only shrinks. Not the whole gap: with 2.4s
          // held a track change still showed 4s early. The rest lies
          // between the relay's demuxer and ffmpeg's output and is not
          // measured yet - measure it before adding a constant.
          const holdSeconds = playback.isCasting
            ? 0
            : Math.min(getAudioEngine().bufferedAhead, MAX_TITLE_HOLD_SECONDS)
          if (holdSeconds <= 0) {
            this.cancelPendingTitle()
            showTitle()
            return
          }
          this.cancelPendingTitle()
          pendingTitle = { title: metadata.title, url: station.streamUrl }
          // Bring in whatever the hold is not about while the title waits.
          applyLog(metadata.title)
          pendingTitleTimer = setTimeout(() => {
            pendingTitleTimer = null
            pendingTitle = null
            // A station change during the hold.
            if (playback.radioStation?.streamUrl !== station.streamUrl) return
            showTitle()
          }, holdSeconds * 1000)
        })
        .catch(() => {})
    },

    /** Drops a held title unshown - the buffer it was lined up with is
     * going away. */
    cancelPendingTitle(): void {
      if (pendingTitleTimer !== null) clearTimeout(pendingTitleTimer)
      pendingTitleTimer = null
      pendingTitle = null
    },

    /** Polls every second until the backend names the station just started
     * - it only knows it once the relay has connected, so the first poll is
     * usually answered for the previous one. Gives up after CATCHUP_TRIES,
     * for a stream that never comes up. */
    startCatchup(): void {
      stopCatchup()
      let tries = 0
      const tick = () => {
        if (!usePlaybackStore().radioStation || ++tries > CATCHUP_TRIES) {
          stopCatchup()
          return
        }
        // A hidden window polls again when it comes back.
        if (pollingAllowed()) this.poll()
      }
      catchupTimer = setInterval(tick, CATCHUP_INTERVAL_MS)
      tick()
    },

    /** Drops everything: the station it describes is no longer current. A
     * caller starting a new station arms the catch-up again after this. */
    reset(): void {
      stopCatchup()
      this.cancelPendingTitle()
      this.nowPlaying = null
      this.bitrate = null
      this.codec = null
      this.relayBitrate = null
      this.relayReason = null
      this.relayContentType = null
      this.titleLog = []
      this.titleLogComplete = false
      pageInFlight = false
      this.clearSearch()
    },

    /** Puts what a poll brought (newest first) on top of the log - only
     * what is newer than its head, so an overtaken answer or a repeat adds
     * nothing. A short first page is the whole log; `pageLength` is the page
     * as sent, before the held title was taken out. */
    applyDelta(entries: RadioTitleEntry[], pageLength = entries.length): void {
      const head = this.titleLog[0]
      if (!head) {
        this.titleLog = entries
        this.titleLogComplete = pageLength < RADIO_TITLE_PAGE_SIZE
        return
      }
      const fresh = entries.filter((entry) => entry.at > head.at)
      if (fresh.length) this.titleLog = [...fresh, ...this.titleLog]
    },

    /** Fetches the page before the oldest title held, as the reader scrolls
     * to the end (RadioTitleLog.vue). Safe on every scroll event; a failed
     * page is simply asked for again on the next. */
    async loadOlder(): Promise<void> {
      if (this.titleLogComplete || pageInFlight) return
      const oldest = this.titleLog[this.titleLog.length - 1]
      const playback = usePlaybackStore()
      const station = playback.radioStation
      if (!oldest || !station) return

      pageInFlight = true
      try {
        const page = await fetchRadioTitleHistory(oldest.at)
        // Either side may have moved on - see poll().
        if (playback.radioStation?.streamUrl !== station.streamUrl) return
        if (page.url !== null && page.url !== station.streamUrl) return
        if (page.history.length) this.titleLog = [...this.titleLog, ...page.history]
        if (page.history.length < RADIO_TITLE_PAGE_SIZE) this.titleLogComplete = true
      } catch (error) {
        console.error('[radio-metadata] Failed to load older titles:', error)
      } finally {
        pageInFlight = false
      }
    },

    /** Searches the station's whole log on the backend - this client holds
     * only the pages scrolled through. An empty query drops the search. */
    async search(query: string): Promise<void> {
      const trimmed = query.trim()
      // The raw text: the field displays it, and trimming it there ate the
      // space in "kate bush" as it was typed. Only the request is trimmed.
      this.searchQuery = query
      const token = searchGuard.begin()
      if (!trimmed) {
        // begin() also cancels a request still out.
        this.searchResults = []
        this.searchPending = false
        return
      }

      const playback = usePlaybackStore()
      const station = playback.radioStation
      if (!station) return
      this.searchPending = true
      try {
        const page = await searchRadioTitleHistory(trimmed, exactMatchingEnabled())
        if (!searchGuard.isCurrent(token)) return
        if (playback.radioStation?.streamUrl !== station.streamUrl) return
        if (page.url !== null && page.url !== station.streamUrl) return
        this.searchResults = page.history
      } catch (error) {
        console.error('[radio-metadata] Title search failed:', error)
      } finally {
        // Only the latest search owns the pending state.
        if (searchGuard.isCurrent(token)) this.searchPending = false
      }
    },

    clearSearch(): void {
      void this.search('')
    },
  },
})
