<template>
  <!-- The image is only shown once this component has actually fetched it
   - (see loadCandidates), which is deliberate and is the whole point of the
   - component. It renders on every row of every grid and list in the app,
   - so what it does while scrolling decides what the app does to the
   - network. Three separate limits apply, and each exists because the one
   - before it wasn't enough:
   -
   -   * only covers the scroll comes to rest on are fetched at all
   -     (LOAD_SETTLE_MS) - one still in memory costs nobody anything and is
   -     shown as soon as it is in view (showHeld),
   -   * at most MAX_CONCURRENT_LOADS are in flight across the whole app,
   -   * and a fetch is aborted the moment its cover stops being rendered.
   -
   - What it looks like is CoverFrame's, which is pure presentation here: it
   - always receives an object URL for an image already in memory, so v-img's
   - `eager` costs nothing and its own intersection handling would only get
   - in the way. -->
  <cover-frame
    ref="root"
    :src="displaySrc"
    :lazy-src="lazySrc"
    :pending="current !== null"
    :still="!inView"
    :instant="instant"
    :size="size"
    :rounded="rounded"
    :contain="contain"
    :fallback-icon="fallbackIcon"
    @error="onImageError"
  />
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { useLibraryStore } from '@/stores/library'
import CoverFrame from './CoverFrame.vue'
import {
  fetchArtistImageBatched,
  fetchCoverArtBatched,
  heldArtistImage,
  heldCoverArt,
  NoArtistImageError,
  NoCoverArtError,
} from '@/services/connect/coverArtBatch'
import { fetchRadioFaviconBatched, NoRadioFaviconError } from '@/services/connect/radioFaviconBatch'
import type { RadioFaviconRequest } from '@/services/connect/radio'

// Starts the request a little before the cover actually scrolls into view,
// so it's already there (or close to it) by the time it would otherwise pop
// in, rather than only starting the fetch as it crosses the viewport edge.
// How long to wait before trying again after a cover failed for a reason
// that could plausibly succeed on a retry (see isTransient below). Without
// this, a single failed attempt left the cover empty until its candidates
// changed — which for a list row is the next scroll past it, but for the
// player bar's or Home's radio logo is the next station change, i.e. for as
// long as the station keeps playing. A backend restart, a timeout or one
// 500 therefore read as a permanently missing logo. Backing off and giving
// up after three keeps that from turning into a poll against something
// that is genuinely never coming back.
const RETRY_DELAYS_MS = [2000, 8000, 30000]

const LAZY_ROOT_MARGIN = '400px 0px'

// How long a cover has to stay within that margin before it is requested at
// all. Entering the viewport is not the same as being looked at: scrolling a
// 15,000-song list from top to bottom sweeps every row through it, and
// requesting on entry alone means every one of those rows fetches its art
// for a list the user never stopped at - measured live on 2026-08-22 as
// exactly that, one request per song for a single fast scroll. A row passed
// at scrolling speed is on screen for a frame or two, far below this, so its
// timer is cancelled by the exit before it ever fires.
//
// Kept short enough to stay invisible in normal scrolling: paired with
// LAZY_ROOT_MARGIN's 400px of lead, a cover has this long *plus* the time it
// takes to travel those 400px before anyone can see whether it arrived.
const LOAD_SETTLE_MS = 150

// The only resolutions ever asked of the media server, ascending. A box
// asks for the first one that covers it.
//
// Not the box's own pixel size, which is what this used to send: this
// component is used at a dozen different sizes across the app (32, 36, 40,
// 44, 48, 52, 56, 72, 132, 160, 180, 200 and Now Playing's
// viewport-relative one), so one album cover was stored, cached and resized
// as up to a dozen separate images — one per place it happens to be shown.
// Every cache in the path is keyed by the size that was asked for: this
// app's own two (see coverArtBatch.ts and artworkStore.ts), connect's
// (routes/coverart.py) and the media server's own resize cache. Four
// buckets instead of twelve means each of them holds two to three times as
// many *albums* for the same space, and the media server resizes each cover
// a handful of times ever rather than once per place it appears.
//
// Rounding up rather than down, so an image is never smaller than the box
// showing it. That also sharpens the small ones: a 40px row on a 2x display
// was being handed exactly 40 pixels to fill 80 with.
//
// 1280 is the odd one out: nothing in the browsing UI is anywhere near that
// big, and it exists for the artwork viewer alone (ArtworkLightbox.vue),
// which fills most of the window with one deliberately-opened picture and
// would otherwise be showing a 640px cover blown up. It costs one extra
// stored copy per cover somebody actually opens, which is a very different
// volume from a grid fetching a screenful at a time.
const FETCH_SIZES = [64, 160, 320, 640, 1280]

/** The tier the artwork viewer asks for (see the `fullSize` prop), and the
 * largest one anything that merely *browses* ever needs — a CSS-string size
 * settles for that rather than pulling the viewer's copy into a grid. */
export const FULL_SIZE_FETCH = 1280
const BROWSING_MAX_FETCH = 640

function fetchSizeFor(wanted: number): number {
  return FETCH_SIZES.find((size) => size >= wanted) ?? FETCH_SIZES[FETCH_SIZES.length - 1]!
}

// How many covers may be fetching at once, across the whole app.
//
// Nothing in the browser enforces this any more. Under HTTP/1.1 the
// six-connections-per-origin limit quietly did it for us; over HTTP/2 the
// browser multiplexes as many requests as it is handed, so a list settling
// with sixty covers on screen sends sixty at once - and in a deployment
// where the app and the media server sit behind the same reverse proxy,
// each of those crosses it twice and pays an authorisation round trip each
// time. On 2026-08-23 that burst took a household's playback down: the
// proxy's authorisation middleware stopped answering in time, failed closed,
// and every request through it - including the *casting streams' own media
// fetches* - was denied for as long as the burst lasted. See
// docs/investigations/casting/mid-track-drop/reverse-proxy-403.md, "The mechanism".
//
// The number itself is a compromise, and worth re-deriving rather than
// guessing at if it ever needs changing. A cover takes roughly one proxy
// round trip (~106 ms measured), so a limit of N produces about 10·N
// requests per second from the app, and the proxy sees twice that because
// every one of them crosses it a second time on the backend's behalf. The
// outage peaked at 142 requests per second - sustained for minutes, because
// nothing cancelled. Twelve puts the ceiling near that peak but only in
// bursts that now end the moment the scroll moves on, and fills a large
// grid in half the time six did.
//
// The limit is cheap insurance, not the load-bearing part: the viewport
// gate and the cancellation below are what actually keep the request count
// down, and a client that only ever fetches covers it is about to show,
// and stops fetching the moment it isn't, stays well clear of the ceiling
// on its own. This only bounds what a burst can do before those two take
// effect.
export const MAX_CONCURRENT_LOADS = 12
let inFlight = 0
const waiting: Array<() => void> = []

/** Runs `start` once a slot is free. Returns a cancel function for a cover
 * that is scrolled away or unmounted while still queued - without it, a fast
 * scroll through a long list would still fetch every cover it passed, just
 * more slowly. */
function takeLoadSlot(start: () => void): () => void {
  if (inFlight < MAX_CONCURRENT_LOADS) {
    inFlight += 1
    start()
    return () => {}
  }
  waiting.push(start)
  return () => {
    const at = waiting.indexOf(start)
    if (at >= 0) waiting.splice(at, 1)
  }
}

/** Hands the slot straight to whoever is waiting, so the queue keeps moving
 * without an extra scheduling turn. Only ever called by a slot holder. */
function releaseLoadSlot(): void {
  const next = waiting.shift()
  if (next) next()
  else inFlight -= 1
}

/** One thing this component could show, in the order it will try them.
 * Exactly one of the three routes is taken per candidate:
 *
 *   - `favicon` — a radio station's logo, resolved in a batch with every
 *     other station on screen (radioFaviconBatch.ts),
 *   - `coverArtId` — album art, batched the same way (coverArtBatch.ts),
 *   - neither — a plain URL: one of our own (a radio logo's legacy
 *     single-image endpoint) is fetched directly, one on a foreign host
 *     (an artist photo on someone else's CDN) is resolved by the backend,
 *     batched and cached like everything else. See fetchCandidate. */
interface Candidate {
  url: string
  coverArtId: string | null
  favicon: RadioFaviconRequest | null
}

/** Whether two candidate lists ask for the same pictures, at whatever size.
 * By the whole address rather than the cover's id, which is only unique
 * within one media server. */
function samePictures(a: Candidate[], b: Candidate[]): boolean {
  const pictures = (list: Candidate[]): string =>
    JSON.stringify(list.map((c) => [c.url.replace(/([?&]size=)\d+/, '$1'), c.favicon]))
  return pictures(a) === pictures(b)
}

/** A failed cover fetch, carrying the status it failed with — `undefined`
 * for a request that never got an answer at all (offline, connection
 * reset, a backend restarting mid-request). Both shapes matter: only the
 * status tells a "this cover does not exist" apart from a "this cover
 * could not be reached just now". */
class CoverFetchError extends Error {
  constructor(readonly status?: number) {
    super(`Cover fetch failed${status === undefined ? '' : ` (HTTP ${status})`}`)
    this.name = 'CoverFetchError'
  }
}

/** Whether failing this way is worth another attempt later. A 404 means
 * the image genuinely isn't there and never will be; anything the server
 * couldn't answer (5xx), asked us to slow down for (408/429), or that
 * never reached it at all is a condition that passes. */
function isTransient(error: unknown): boolean {
  if ((error as Error)?.name === 'AbortError') return false
  // A settled "there is no artwork for this", not a failure to repeat — the
  // batch endpoints say so explicitly (see NoRadioFaviconError and the two
  // next to it), and retrying one would be a poll against an answer that
  // will not change. Most artists have no photo at all, so that one is the
  // normal case rather than the exception.
  if (error instanceof NoRadioFaviconError) return false
  if (error instanceof NoCoverArtError) return false
  if (error instanceof NoArtistImageError) return false
  if (!(error instanceof CoverFetchError)) return true
  if (error.status === undefined) return true
  return error.status >= 500 || error.status === 408 || error.status === 429
}

async function fetchDirect(url: string, signal: AbortSignal): Promise<Blob> {
  let response: Response
  try {
    response = await fetch(url, { signal, priority: 'low' } as RequestInit)
  } catch (error) {
    // An aborted fetch must stay an AbortError — loadCandidates() tells its
    // two abort cases apart by name, and neither is a failure of this URL.
    if ((error as Error)?.name === 'AbortError') throw error
    throw new CoverFetchError()
  }
  if (!response.ok) throw new CoverFetchError(response.status)
  return response.blob()
}

export default {
  name: 'CoverArt',
  components: { CoverFrame },
  props: {
    coverArtId: {
      type: String as PropType<string | null>,
      default: null,
    },
    /** GuestCover's ready URL, which the shared Now Playing hands every
     * cover component alongside coverArtId - unused here. Declared so it
     * stops at this component: left undeclared it fell through to
     * CoverFrame's own `src` prop and overrode the image fetched here with
     * the host's null, leaving Now Playing on its skeleton for good. */
    src: {
      type: String as PropType<string | null>,
      default: null,
    },
    /** A ready-made image URL — tried before coverArtId when given (e.g.
     * Navidrome's artistImageUrl, a real photo rather than an album-cover
     * placeholder, and usually a pre-signed URL on a host of its own). Many
     * artists have no photo and this comes back empty — falls back to
     * coverArtId, then to the icon placeholder. One on a foreign host is
     * resolved by the backend in a batch, same as everything else here; see
     * fetchCandidate. */
    imageUrl: {
      type: String as PropType<string | null>,
      default: null,
    },
    // A plain number is pixels (unchanged behavior everywhere else); a
    // string is used as-is as a raw CSS size (e.g. NowPlayingView.vue's
    // own "70vh" — sizing its big artwork off the viewport instead of a
    // fixed pixel figure that reads too small on a tall window and too
    // large on a short one). CoverFrame sizes the box and the fallback icon
    // from it; fetchSize below picks the resolution requested from the
    // media server.
    size: {
      type: [Number, String] as PropType<number | string>,
      default: 160,
    },
    /** The pixels a CSS-sized box reaches at most, where that is known and
     * well under the browsing maximum: a wall of covers as wide as their
     * column would otherwise each fetch the 640 tier. */
    fetchAs: {
      type: Number,
      default: undefined,
    },
    /** Ask for the full-size tier (FULL_SIZE_FETCH) rather than deriving a
     * tier from the box. For the artwork viewer alone: its box is a CSS
     * string, which has no pixel figure to round up from and so settles for
     * the largest size the browsing UI ever needs — and that is exactly the
     * one place showing a single picture on purpose rather than a
     * screenful. */
    fullSize: {
      type: Boolean,
      default: false,
    },
    /** A ready-made URL for a smaller copy of the same picture, shown
     * while the real one is still being fetched. Handed straight to
     * v-img's own `lazy-src`, which is what makes the swap a cross-fade:
     * it keeps the small image on screen until the real one has decoded
     * and then transitions between them, both inside the same element.
     * Rendering the two as separate elements instead — which this did at
     * first — has Vue unmount one and mount the other, and that shows as a
     * flicker at exactly the moment the better picture arrives.
     *
     * Only ever set by the artwork viewer (ArtworkLightbox.vue), which is
     * opened from somewhere that already has the small version on screen;
     * every other caller renders at a size its own fetch reaches quickly
     * enough for a skeleton to be the honest answer. */
    lazySrc: {
      type: String,
      default: '',
    },
    rounded: {
      type: Boolean,
      default: false,
    },
    /** Fit the whole image inside the box instead of filling it by cropping.
     * Off by default: album and playlist art is square, so filling is both
     * correct and what keeps a grid looking like a grid. A radio station's
     * logo is the exception — it is whatever shape the station made it,
     * frequently a wide banner, and cropping one to a square cuts the name
     * off its own logo (reported live 2026-09-03 on the Now Playing
     * screen). */
    contain: {
      type: Boolean,
      default: false,
    },
    /** A radio station's logo to resolve, instead of an image URL. Batched
     * with every other station on screen rather than fetched one URL at a
     * time — see radioFaviconBatch.ts for why that distinction matters
     * enough to be its own prop. Tried before coverArtId, same as imageUrl,
     * and mutually exclusive with it in practice (a station has no album
     * art and a song has no homepage). */
    radioFavicon: {
      type: Object as PropType<RadioFaviconRequest | null>,
      default: null,
    },
    /** Icon shown when there's no cover (and no imageUrl fallback either) —
     * albums/songs want the generic record icon, but other kinds of
     * covers (playlists, ...) read oddly with that, so it's overridable. */
    fallbackIcon: {
      type: String,
      default: 'mdi-album',
    },
  },
  emits: {
    /** A resolved radio logo turned out to be a shape floating on
     * transparency rather than a filled rectangle. NowPlayingView.vue drops
     * its card treatment (shadow, background box) for one that is — boxing
     * a transparent PNG in a card built for opaque album art shows the
     * app's own background through the "card" as a muddy tint.
     *
     * Emitted rather than sampled by the parent: the answer arrives with
     * the image in the same batch entry, and asking for it separately meant
     * a second request per station against a URL already in hand. */
    transparency: (value: boolean) => typeof value === 'boolean',
    /** What this cover is actually showing now — an object URL for the
     * image it fetched and holds, or null while there is nothing.
     * HeroBand.vue paints its
     * blurred backdrop from it: a radio logo has no URL of its own to
     * derive one from any more (it is resolved in a batch, not fetched from
     * an address), and reporting what loaded is both what still works for
     * that and what keeps the backdrop from being painted from a URL that
     * turned out to 404. */
    loaded: (src: string | null) => src === null || typeof src === 'string',
  },
  data() {
    return {
      // Index into the candidate list below — advances when a fetch fails
      // until exhausted, at which point `url` returns null (icon
      // placeholder).
      failedCount: 0,
      // The fetched image, as an object URL. Null until it has arrived, so
      // the skeleton stays up for exactly as long as there is nothing to
      // show. Revoked whenever it's replaced or the component goes away —
      // an object URL keeps its blob alive until it is.
      objectUrl: null as string | null,
      // Whether that image was in memory when the cover came into view - a
      // fade is for one that arrives while somebody is looking.
      instant: false,
      // The in-flight fetch, so it can be aborted. This is why the fetching
      // isn't left to v-img: a request nobody is waiting for any more should
      // stop costing bandwidth, a connection and (in the deployment above)
      // an authorisation lookup — and it should hand its concurrency slot to
      // the next cover immediately rather than when it happens to finish.
      controller: null as AbortController | null,
      // Whether this cover is currently within LAZY_ROOT_MARGIN of the
      // viewport, as last reported by the observer below. Kept separately
      // rather than asked for on demand, because the observer is deliberately
      // torn down the moment it has nothing left to decide (see
      // setObjectUrl/queueLoad) — this keeps its final answer, which stays
      // true for a cover that simply never leaves the screen.
      inView: false,
      observer: null as IntersectionObserver | null,
      settleTimer: null as number | null,
      holdsLoadSlot: false,
      cancelQueued: null as (() => void) | null,
      // How many times this cover has already been retried after a
      // transient failure — indexes RETRY_DELAYS_MS, and being past its end
      // is what stops the retrying. Reset on success and whenever the
      // candidates change (a different cover starts with a clean budget).
      retryCount: 0,
      retryTimer: null as number | null,
    }
  },
  computed: {
    // What resolution to actually request from the media server — one of
    // FETCH_SIZES above, never the box's own size. A CSS size string (e.g.
    // "70vh") has no pixel figure to derive this from at all, so it takes
    // the largest browsing bucket, which is generous enough for that
    // caller's biggest realistic on-screen size; `fullSize` is how the one
    // caller that needs more than that says so.
    fetchSize(): number {
      if (this.fullSize) return FULL_SIZE_FETCH
      if (typeof this.size === 'number') return fetchSizeFor(this.size)
      return this.fetchAs ? fetchSizeFor(this.fetchAs) : BROWSING_MAX_FETCH
    },
    // Each entry carries what decides its network path (see Candidate) —
    // loadCandidates() reads that rather than trying to tell the routes
    // apart by inspecting the URL.
    candidates(): Candidate[] {
      const coverArtUrl = this.coverArtId
        ? useLibraryStore().client().coverArtUrl(this.coverArtId, this.fetchSize)
        : null
      const entries: Array<Candidate | null> = [
        this.radioFavicon ? { url: '', coverArtId: null, favicon: this.radioFavicon } : null,
        this.imageUrl ? { url: this.imageUrl, coverArtId: null, favicon: null } : null,
        coverArtUrl ? { url: coverArtUrl, coverArtId: this.coverArtId, favicon: null } : null,
      ]
      return entries.filter((e): e is Candidate => e !== null)
    },
    /** What is being tried right now, or null once every candidate is
     * spent. A radio favicon has no URL of its own to stand in for this —
     * it is identified by what it asks for, not by where it lives — which
     * is why this is the candidate itself rather than a URL string. */
    current(): Candidate | null {
      return this.candidates[this.failedCount] ?? null
    },
    /** What the <img> actually shows: the image this component fetched and
     * holds in memory, whichever route it came by. */
    displaySrc(): string | null {
      return this.objectUrl
    },
  },
  watch: {
    displaySrc(src: string | null) {
      this.$emit('loaded', src)
    },
    // candidates() also depends on useLibraryStore().client(), which reads
    // the *current* auth store state on every call — not just imageUrl/
    // coverArtId. If this component's first render happens to race ahead of
    // auth actually being ready (e.g. connectToken/credential still empty
    // right at app boot — main.ts mounts before router.isReady() resolves,
    // see App.vue's own comment on that), the very first URL 404s,
    // failedCount advances past it, and candidates[failedCount] silently
    // points past the end forever — even once auth catches up moments
    // later and the *same* candidate index would now resolve to a working
    // URL, since nothing here previously reset the count for that case.
    // Watching the whole (always-freshly-built, see candidates() above)
    // array catches every reason its contents could have changed, not just
    // these two props specifically.
    candidates(now: Candidate[], before: Candidate[]) {
      this.failedCount = 0
      this.cancelRetry()
      this.retryCount = 0
      // The same picture for a box that has outgrown its tier: what is on
      // screen stays until the larger copy is here.
      if (this.displaySrc && samePictures(now, before)) {
        this.abortLoad()
        this.queueLoad()
        return
      }
      // A different cover entirely — drop what's on screen and fetch the new
      // one if this instance had already earned its place (an always-visible
      // instance like the player bar's own art, on every track change).
      //
      // `inView` is what covers the boot race described above, and it is the
      // only one of the three that does: an instance whose *first* attempt
      // failed is showing nothing and holds no slot, so the other two are
      // both false exactly when a retry is most needed. Nothing else would
      // ever start one either — an IntersectionObserver only reports
      // *changes*, and a cover that has been sitting in the viewport since
      // it mounted (the player bar's own art, for the whole life of the app)
      // never produces another entry to react to.
      const shouldLoad = this.displaySrc !== null || this.holdsLoadSlot || this.inView
      this.abortLoad()
      this.setObjectUrl(null)
      if (shouldLoad) this.queueLoad()
    },
  },
  mounted() {
    // Either of these means there's nothing to observe against, so the
    // choice is "load now" or "never load" — and a cover that never appears
    // is by far the worse failure. No IntersectionObserver at all is jsdom
    // under test or a very old browser; no resolvable root element
    // shouldn't happen, but see rootElement() for why $el alone can't be
    // trusted here.
    const target = this.rootElement()
    if (typeof IntersectionObserver === 'undefined' || !target) {
      this.inView = true
      this.queueLoad()
      return
    }
    this.observer = new IntersectionObserver(
      (entries) => {
        const isIntersecting = entries[entries.length - 1]?.isIntersecting ?? false
        this.inView = isIntersecting
        if (isIntersecting) {
          this.startSettle()
        } else {
          this.cancelSettle()
        }
      },
      { rootMargin: LAZY_ROOT_MARGIN },
    )
    this.observer.observe(target)
  },
  beforeUnmount() {
    // The component is going away — in a virtualized list (SongTable.vue's
    // v-virtual-scroll) that happens to rows by the hundred while scrolling.
    // Everything this cover still owns has to go with it: a pending timer, a
    // queued place, an in-flight request, its slot, and its object URL.
    this.cancelSettle()
    this.cancelRetry()
    this.abortLoad()
    this.releaseSlot()
    this.setObjectUrl(null)
    this.observer?.disconnect()
    this.observer = null
  },
  methods: {
    /** The DOM element to watch: CoverFrame's root. Deliberately not
     * `this.$el`: the template comment above CoverFrame, which a dev build
     * keeps, makes this component a fragment whose `$el` is that comment,
     * and IntersectionObserver.observe() rejects a comment outright. */
    rootElement(): Element | null {
      const el = (this.$refs.root as { $el?: unknown } | undefined)?.$el
      return el instanceof Element ? el : null
    },
    startSettle() {
      if (this.displaySrc || this.holdsLoadSlot || this.settleTimer !== null) return
      if (this.showHeld()) return
      this.settleTimer = window.setTimeout(() => {
        this.settleTimer = null
        this.queueLoad()
      }, LOAD_SETTLE_MS)
    },
    /** Shows the cover right away if memory has it. Only past candidates
     * known to have no image: one that disk or the backend may still have
     * goes first, as it does in loadCandidates(). */
    showHeld(): boolean {
      for (let at = this.failedCount; at < this.candidates.length; at++) {
        const blob = this.heldImage(this.candidates[at]!)
        if (blob === undefined) return false
        if (blob === null) continue
        this.failedCount = at
        this.instant = true
        this.setObjectUrl(URL.createObjectURL(blob))
        return true
      }
      return false
    },
    /** What memory says about a candidate, by the routes fetchCandidate()
     * takes; undefined for the ones not kept there. */
    heldImage(candidate: Candidate): Blob | null | undefined {
      if (candidate.favicon) return undefined
      if (candidate.coverArtId) return heldCoverArt(candidate.coverArtId, this.fetchSize)
      if (useLibraryStore().client().isProxyUrl(candidate.url)) return undefined
      return heldArtistImage(candidate.url)
    },
    /** The cover left the viewport (or is going away entirely). Everything it
     * has in progress is now work for a cover nobody is looking at, so all
     * three stages are wound back: the pending timer, a queued place, and a
     * request already on the wire. A cover that made it far enough to be
     * *shown* is left alone - it costs nothing further, and dropping it would
     * make scrolling back flash empty boxes. */
    cancelSettle() {
      if (this.settleTimer !== null) {
        window.clearTimeout(this.settleTimer)
        this.settleTimer = null
      }
      this.cancelQueued?.()
      this.cancelQueued = null
      if (!this.displaySrc) {
        this.cancelRetry()
        this.abortLoad()
        this.releaseSlot()
      }
    },

    cancelRetry() {
      if (this.retryTimer === null) return
      window.clearTimeout(this.retryTimer)
      this.retryTimer = null
    },
    queueLoad() {
      const candidate = this.current
      if (!candidate) return
      // A previous call already has this instance queued (waiting for a
      // slot, not holding one yet) — the candidates() watcher can call this
      // again before that one ever started (a track change landing during a
      // queue backlog), and without this the old entry sits orphaned in
      // `waiting` forever: a place held for an instance that no longer
      // wants it, while a second, newer one queues right behind it.
      this.cancelQueued?.()
      this.cancelQueued = null
      // Already running (holdsLoadSlot true) — loadCandidates()'s own
      // while(this.current) loop picks up the new candidate itself once
      // abortLoad() unblocks it (see that method's AbortError branch),
      // still inside the one slot it already holds. Requesting a second
      // slot here would instead run two overlapping loadCandidates() calls
      // on the same instance, racing over the shared
      // this.controller/holdsLoadSlot fields — observed live 2026-08-24 as
      // a cover stuck on its skeleton forever despite the fetch actually
      // succeeding: whichever of the two calls finished last (the stale,
      // already-superseded one) still ran its own finally and reset
      // holdsLoadSlot out from under the other.
      if (this.holdsLoadSlot) return
      this.cancelQueued = takeLoadSlot(() => {
        this.cancelQueued = null
        this.holdsLoadSlot = true
        void this.loadCandidates()
      })
    },
    /** The <img> itself refused bytes this component had already fetched
     * and held — far less likely than it used to be now that nothing
     * reaches <img> without having been read successfully first, but a
     * response that is a valid blob and not a valid image still lands here.
     * On to the next candidate. */
    onImageError() {
      this.setObjectUrl(null)
      this.failedCount += 1
      this.queueLoad()
    },
    /** The one place a candidate's network path is chosen, and all three
     * end in bytes this component holds itself:
     *
     *   - a radio logo and a real coverArtId are resolved in a batch,
     *     grouped with whatever else settles in the same ~20ms window,
     *   - so is an image URL on a foreign host — an artist photo on a CDN
     *     that sends no CORS headers, which the backend fetches on this
     *     app's behalf because JS here may render those bytes but not read
     *     them (see SubsonicClient.isProxyUrl),
     *   - a URL on our own proxy is fetched directly.
     *
     * Low priority isn't meaningful on the batched paths — they are one
     * POST each, not an image fetch the browser could deprioritize — and
     * cover art already being the least urgent thing the app asks for is
     * what the settle delay and the slot queue above are for instead. */
    async fetchCandidate(candidate: Candidate, signal: AbortSignal): Promise<Blob> {
      if (candidate.favicon) {
        const favicon = await fetchRadioFaviconBatched(candidate.favicon, signal)
        this.$emit('transparency', favicon.transparent)
        return favicon.blob
      }
      if (candidate.coverArtId) {
        return fetchCoverArtBatched(candidate.coverArtId, this.fetchSize, signal)
      }
      if (!useLibraryStore().client().isProxyUrl(candidate.url)) {
        return fetchArtistImageBatched(candidate.url, signal)
      }
      return fetchDirect(candidate.url, signal)
    },
    /** Works down the candidate list within the one slot it was granted, so
     * a cover whose first URL 404s (a missing artist photo, see imageUrl)
     * doesn't have to queue again for its fallback. */
    async loadCandidates(): Promise<void> {
      // Whether anything that went wrong this time round could plausibly go
      // right later — the difference between "this cover does not exist"
      // and "this cover could not be reached just now", which is what
      // decides whether the run below is worth repeating.
      let retryable = false
      try {
        while (this.current) {
          const candidate = this.current
          const controller = new AbortController()
          this.controller = controller
          try {
            const blob = await this.fetchCandidate(candidate, controller.signal)
            this.instant = false
            this.setObjectUrl(URL.createObjectURL(blob))
            this.retryCount = 0
            return
          } catch (error) {
            if ((error as Error)?.name === 'AbortError') {
              // Two different reasons this loop's own fetch gets aborted,
              // told apart by holdsLoadSlot: cancelSettle()/beforeUnmount()
              // both release the slot *before* aborting when this cover
              // genuinely stopped being wanted (scrolled away, unmounting)
              // — holdsLoadSlot is already false by the time this runs, so
              // there's truly nothing left to load and this loop ends.
              // Otherwise this was the candidates() watcher: it aborts,
              // then calls queueLoad() again, which is now a deliberate
              // no-op while holdsLoadSlot is still true (see queueLoad()'s
              // own comment) — the new candidate is only ever going to be
              // picked up here, by falling through to this loop's own
              // while(this.current) re-check, still inside the one slot this
              // call already holds. Not a failure of this URL either way,
              // so failedCount is untouched.
              if (!this.holdsLoadSlot) return
            } else {
              retryable = retryable || isTransient(error)
              this.failedCount += 1
            }
          } finally {
            if (this.controller === controller) this.controller = null
          }
        }
      } finally {
        this.releaseSlot()
      }

      // Every candidate is spent. If any of them failed for a reason that
      // passes, come back to it — a cover that is on screen for hours (the
      // player bar's artwork, Home's hero, a radio station's logo) would
      // otherwise stay empty for the whole time on the strength of one bad
      // moment, since nothing else ever starts another attempt: the
      // candidates watcher only fires on a genuine cover change, and the
      // IntersectionObserver only reports movement this cover isn't doing.
      this.scheduleRetry(retryable)
    },

    /** Queues one more run of the candidate list after a backing-off delay,
     * up to RETRY_DELAYS_MS.length times. Deliberately silent about
     * anything that failed for good (a 404 artist photo, an album with no
     * art): retrying those would be a poll against an answer that will not
     * change, once per cover, in a view that holds hundreds of them. */
    scheduleRetry(retryable: boolean) {
      if (!retryable || this.displaySrc) return
      const delay = RETRY_DELAYS_MS[this.retryCount]
      if (delay === undefined) return
      this.retryCount += 1
      this.cancelRetry()
      this.retryTimer = window.setTimeout(() => {
        this.retryTimer = null
        // Re-check rather than trust the state from when this was queued:
        // between then and now the cover may have arrived by another route,
        // or stopped being wanted at all.
        if (this.displaySrc || !this.candidates.length) return
        this.failedCount = 0
        this.queueLoad()
      }, delay)
    },
    abortLoad() {
      this.controller?.abort()
      this.controller = null
    },
    /** This cover's turn is over, one way or another — pass the slot on. */
    releaseSlot() {
      if (!this.holdsLoadSlot) return
      this.holdsLoadSlot = false
      releaseLoadSlot()
    },
    setObjectUrl(next: string | null) {
      // An object URL keeps its blob in memory until it's revoked, and this
      // component exists by the thousand.
      if (this.objectUrl) URL.revokeObjectURL(this.objectUrl)
      this.objectUrl = next
      if (next) {
        // Arrived — there is nothing left for the observer to decide. Until
        // this point it has to keep watching, because leaving the viewport
        // mid-flight is exactly what should abort the request.
        this.observer?.disconnect()
        this.observer = null
      }
    },
  },
}
</script>
