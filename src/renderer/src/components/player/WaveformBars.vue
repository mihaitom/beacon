<template>
  <canvas
    ref="canvasEl"
    class="song-waveform"
    :class="{ 'song-waveform--disabled': disabled, 'song-waveform--dimmed': dimmed }"
    @pointerdown="onPointerDown"
    @pointermove="onPointerMove"
    @pointerup="onPointerUp"
  />
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { appAccent } from '@/services/appAccent'

// The played bars and the load fill follow the app's accent (see
// appAccent) - the same colour the visualizer bars use - while the unplayed
// parts and the playhead marker are in the theme's text colour so position
// always reads against it. Only the alphas differ between the two accent
// shapes.
const PLAYED_ALPHA = 0.85
const LOAD_BAR_ALPHA = 0.75
const UNPLAYED_ALPHA = 0.22
const MARKER_ALPHA = 0.9
// How far the stream is loaded gets its own thin bar below the waveform
// instead of a third bar colour: the bars already carry position, and a
// third shade of the same two colours on 1px-wide bars was a nuance
// nobody could pick out on a dark screen. As a solid strip with a hard
// edge at the buffer front it needs no fine gradation at all.
const LOAD_TRACK_ALPHA = 0.1
// A canvas can't read a CSS variable, so the text colour is looked up on
// the element itself - which also gets it right inside Now Playing, dark on
// every theme. White where there is none to read (a test, before mount).
const FALLBACK_INK = '255, 255, 255'
// CSS px, scaled by the device ratio in paint() — a fraction of the
// height (the way the bars are sized) would turn this into a slab on a
// taller instance of the component. The gap is what keeps the strip its
// own row rather than a plinth the bars stand on.
const LOAD_BAR_HEIGHT = 2
const LOAD_BAR_GAP = 1
// The bars have a fixed size in CSS px, and their number follows the width:
// stretching the backend's 300 peaks across whatever width there is gave
// hairlines with no gap on a narrow bar and slabs on a wide one.
const BAR_WIDTH = 2
const BAR_GAP = 1
// While playing, the playhead runs on from the last reported position at
// real-time speed between reports (every 200-250ms, which on a 30s preview
// is a jump of several pixels). Capped so a stall stops it within half a
// second instead of letting it run on. The same span is how far a report
// may land behind what is shown without the playhead stepping back: a
// report that far behind is the extrapolation having been a little early,
// not a seek.
const MAX_LEAD_SECONDS = 0.5
// Below this many device pixels of movement a frame isn't repainted.
const MIN_REPAINT_PX = 0.25
// A new song's bars grow out of the last one's, and a playhead that jumps
// (the next track starting, a seek from elsewhere) glides there: the
// styleguide's 0.6s, the same as the Stats chart bars filling.
const TRANSITION_MS = 600
// A jump of the playhead by more than this share of the width glides;
// anything smaller is playback itself (a 200ms report on a 30s preview is
// under 1%).
const GLIDE_MIN_RATIO = 0.02

function easeInOut(t: number): number {
  return t < 0.5 ? 4 * t * t * t : 1 - (-2 * t + 2) ** 3 / 2
}

function reducedMotion(): boolean {
  return window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false
}

/** Fits the peaks to `count` bars, each the loudest peak it covers, so a
 * single loud hit isn't averaged away when there are fewer bars than peaks.
 * With more bars than peaks a peak simply repeats. */
export function resamplePeaks(peaks: number[], count: number): number[] {
  const result: number[] = []
  for (let i = 0; i < count; i++) {
    const start = Math.floor((i * peaks.length) / count)
    const end = Math.max(start + 1, Math.floor(((i + 1) * peaks.length) / count))
    let loudest = 0
    for (let j = start; j < end; j++) loudest = Math.max(loudest, peaks[j]!)
    result.push(loudest)
  }
  return result
}

/** The waveform seek bar itself: the bars, the playhead and the load strip,
 * and dragging along it. Store-free, so the party guest page draws the same
 * bar (party/components/GuestPlayerBar.vue); SongWaveform.vue feeds it the
 * playing song's peaks in the app. */
export default {
  name: 'WaveformBars',
  props: {
    /** Peak per bar, 0..1; empty while none are loaded. */
    peaks: { type: Array as PropType<number[]>, default: () => [] },
    // Mirrors v-slider's own prop/event contract (model-value + @end) so
    // this is a drop-in replacement — see PlayerBar.vue, whose
    // seekPreviewPosition/onSeekEnd logic doesn't need to change at all.
    modelValue: { type: Number, required: true },
    duration: { type: Number, required: true },
    // Blocks dragging — set for radio too, since there is nothing a drag
    // could seek to (a station has no position), without implying the bar has
    // nothing worth showing (see `dimmed`, which is what used to be tied
    // to this).
    disabled: { type: Boolean, default: false },
    // How far ahead of modelValue the stream is buffered, in the same
    // seconds — 0 (the default) paints no band at all, which is right for
    // casting and radio, neither of which has a local buffer to show.
    buffered: { type: Number, default: 0 },
    // The faded look for "nothing is playing at all" — kept separate from
    // `disabled` because radio is also non-draggable but very much has
    // something to show (see paint()'s no-peaks branch): how long it's
    // been playing, against the last library track's length.
    dimmed: { type: Boolean, default: false },
    // Lets the playhead move smoothly between modelValue updates (see
    // MAX_LEAD_SECONDS). Off, it sits exactly on modelValue.
    playing: { type: Boolean, default: false },
  },
  emits: ['update:modelValue', 'end'],
  data() {
    return {
      resizeObserver: null as ResizeObserver | null,
      dragging: false,
      // The playhead's frame-by-frame state; nothing reads it reactively.
      anchorValue: this.modelValue,
      anchorTime: performance.now(),
      shownPosition: this.modelValue,
      paintedX: -1,
      frameId: 0,
      // What the last frame drew, for a transition to start from: each
      // bar's height (0..1) and the playhead as a share of the width.
      drawnBars: [] as number[],
      drawnRatio: -1,
      morphFrom: null as number[] | null,
      morphStart: 0,
      glide: null as { from: number; start: number } | null,
    }
  },

  computed: {
    /** The app's current accent, as "r, g, b" - Now Playing borrows the
     * theme's primary for the track's artwork colour (see appAccent), so the
     * waveform tints along with the rest of the app rather than staying
     * amber. */
    accentRgb(): string {
      return appAccent.value
    },
    /** A computed, so the frame loop follows every one of its inputs: a
     * length that arrives after playback has started has to start it too,
     * or the playhead stays wherever it was first drawn. */
    animating(): boolean {
      return this.playing && !this.dragging && this.duration > 0
    },
  },
  watch: {
    peaks() {
      if (this.drawnBars.length && !reducedMotion()) {
        this.morphFrom = this.drawnBars
        this.morphStart = performance.now()
        this.ensureFrame()
      }
      this.paint()
    },
    // A new borrowed accent (a different track's artwork) redraws in it
    // rather than waiting for the next position tick.
    accentRgb() {
      this.paint()
    },
    modelValue() {
      this.setAnchor()
      if (!this.animating) this.paint()
    },
    playing() {
      this.setAnchor()
      this.paint()
    },
    animating() {
      this.updateAnimation()
    },
    duration() {
      this.paint()
    },
    buffered() {
      this.paint()
    },
  },
  mounted() {
    this.resizeObserver = new ResizeObserver(() => this.resizeCanvas())
    this.resizeObserver.observe(this.$el)
    this.resizeCanvas()
    this.updateAnimation()
  },
  beforeUnmount() {
    this.resizeObserver?.disconnect()
    cancelAnimationFrame(this.frameId)
  },
  methods: {
    setAnchor() {
      this.anchorValue = this.modelValue
      this.anchorTime = performance.now()
    },
    /** Where the playhead is drawn: modelValue, or while playing, run on
     * from it in real time - never back by less than MAX_LEAD_SECONDS, so
     * a report landing just behind the extrapolation doesn't jerk it
     * backwards. */
    playheadPosition(now: number): number {
      if (!this.animating) return this.modelValue
      const lead = Math.min(MAX_LEAD_SECONDS, Math.max(0, (now - this.anchorTime) / 1000))
      let position = Math.min(this.duration, this.anchorValue + lead)
      const behind = this.shownPosition - position
      if (behind > 0 && behind < MAX_LEAD_SECONDS) position = this.shownPosition
      return position
    },
    transitioning(): boolean {
      return this.morphFrom !== null || this.glide !== null
    },
    updateAnimation() {
      cancelAnimationFrame(this.frameId)
      this.frameId = 0
      this.ensureFrame()
    },
    ensureFrame() {
      if (this.frameId || !(this.animating || this.transitioning())) return
      this.frameId = requestAnimationFrame(this.onFrame)
    },
    /** Runs while playing and while a transition is under way; paint()
     * ends a transition once it has drawn its last step. */
    onFrame(now: number) {
      const transitioning = this.transitioning()
      this.frameId = this.animating || transitioning ? requestAnimationFrame(this.onFrame) : 0
      const canvas = this.$refs.canvasEl as HTMLCanvasElement | undefined
      if (!canvas) return
      if (transitioning) {
        this.paint(now)
        return
      }
      if (!this.animating) return
      const x = (this.playheadPosition(now) / this.duration) * canvas.width
      if (Math.abs(x - this.paintedX) >= MIN_REPAINT_PX) this.paint(now)
    },
    /** The playhead as a share of the width: where it is, or on its way
     * there after a jump. */
    playheadRatio(now: number): number {
      this.shownPosition = this.playheadPosition(now)
      const target = this.duration > 0 ? this.shownPosition / this.duration : 0
      const last = this.drawnRatio
      if (
        !this.glide &&
        !this.dragging &&
        last >= 0 &&
        Math.abs(target - last) > GLIDE_MIN_RATIO &&
        !reducedMotion()
      ) {
        this.glide = { from: last, start: now }
        this.ensureFrame()
      }
      let ratio = target
      if (this.glide) {
        const t = (now - this.glide.start) / TRANSITION_MS
        if (t >= 1 || this.dragging) this.glide = null
        else ratio = this.glide.from + (target - this.glide.from) * easeInOut(Math.max(0, t))
      }
      this.drawnRatio = ratio
      return ratio
    },
    /** Each bar's height, 0..1: the song's peaks, none while they load, or
     * on their way from what was drawn before. */
    barHeights(count: number, now: number): number[] {
      const target = this.peaks.length
        ? resamplePeaks(this.peaks, count)
        : Array<number>(count).fill(0)
      const from = this.morphFrom
      if (!from) return target
      const t = (now - this.morphStart) / TRANSITION_MS
      // A resize mid-way has nothing to blend with; it just lands.
      if (t >= 1 || from.length !== count) {
        this.morphFrom = null
        return target
      }
      const step = easeInOut(Math.max(0, t))
      return target.map((height, i) => from[i]! + (height - from[i]!) * step)
    },
    resizeCanvas() {
      const canvas = this.$refs.canvasEl as HTMLCanvasElement | undefined
      if (!canvas) return
      const rect = canvas.getBoundingClientRect()
      const ratio = window.devicePixelRatio || 1
      canvas.width = Math.max(1, Math.round(rect.width * ratio))
      canvas.height = Math.max(1, Math.round(rect.height * ratio))
      this.paint()
    },
    // Song-relative seconds for a pointer event's x position, clamped to
    // [0, duration].
    positionFromEvent(e: PointerEvent): number {
      const canvas = this.$refs.canvasEl as HTMLCanvasElement
      const rect = canvas.getBoundingClientRect()
      const ratio = rect.width > 0 ? (e.clientX - rect.left) / rect.width : 0
      return Math.min(this.duration, Math.max(0, ratio * this.duration))
    },
    onPointerDown(e: PointerEvent) {
      if (this.disabled) return
      this.dragging = true
      ;(this.$refs.canvasEl as HTMLCanvasElement).setPointerCapture(e.pointerId)
      this.$emit('update:modelValue', this.positionFromEvent(e))
    },
    onPointerMove(e: PointerEvent) {
      if (!this.dragging) return
      this.$emit('update:modelValue', this.positionFromEvent(e))
    },
    onPointerUp(e: PointerEvent) {
      if (!this.dragging) return
      this.dragging = false
      // Never calls seek() itself — committing once here (not on every
      // drag tick above) is what avoids overlapping seek round-trips while
      // casting, same reasoning as PlayerBar.vue's seekPreviewPosition.
      this.$emit('end', this.positionFromEvent(e))
    },
    /** The loading strip along the bottom edge: filled up to where the
     * stream has got to, empty track beyond it, so the only hard edge in
     * it is the buffer front.
     *
     * It runs from 0 rather than from the playhead, even though
     * `buffered` only ever describes the range covering the current
     * position (audioEngine.ts's reportBuffered()): whatever has played
     * was there to play, and a strip starting mid-bar reads as broken
     * rather than as "measured from here". After a seek forward into
     * nothing the fill ends short of the playhead, which is honest — the
     * playhead marker crosses the strip, so the gap is visible.
     *
     * Nothing is drawn at all when there is no buffer to report (casting,
     * radio), rather than an empty track that would read as "nothing is
     * loaded". */
    paintLoadBar(
      ctx: CanvasRenderingContext2D,
      width: number,
      y: number,
      height: number,
      bufferedX: number,
      fillColor: string,
      trackColor: string,
    ) {
      if (this.buffered <= 0) return
      ctx.fillStyle = trackColor
      ctx.fillRect(bufferedX, y, width - bufferedX, height)
      ctx.fillStyle = fillColor
      ctx.fillRect(0, y, bufferedX, height)
    },
    paint(now = performance.now()) {
      const canvas = this.$refs.canvasEl as HTMLCanvasElement | undefined
      const ctx = canvas?.getContext('2d')
      if (!canvas || !ctx) return
      const { width, height } = canvas
      ctx.clearRect(0, 0, width, height)
      if (width <= 0 || height <= 0) return

      const ink =
        getComputedStyle(canvas).getPropertyValue('--v-theme-on-surface').trim() || FALLBACK_INK
      const playedColor = `rgba(${this.accentRgb}, ${PLAYED_ALPHA})`
      const unplayedColor = `rgba(${ink}, ${UNPLAYED_ALPHA})`
      const markerColor = `rgba(${ink}, ${MARKER_ALPHA})`

      // Clamped to the canvas width so a position that ever lands past
      // duration (rounding, mostly) reads as fully played instead of
      // drawing a marker off the visible edge.
      const playedX = Math.min(width, this.playheadRatio(now) * width)
      this.paintedX = playedX
      const bufferedRatio = this.duration > 0 ? this.buffered / this.duration : 0
      const bufferedX = Math.min(width, bufferedRatio * width)

      const ratio = window.devicePixelRatio || 1
      const loadBarHeight = Math.max(1, Math.round(LOAD_BAR_HEIGHT * ratio))
      const loadBarY = height - loadBarHeight
      // The bars end above the load bar, clear of it by at least a pixel.
      // That room is reserved whether or not there is anything to load
      // (casting and radio report 0), so the waveform keeps one height
      // instead of growing a pixel the moment a local stream takes over
      // from a cast.
      const baseline = loadBarY - Math.max(1, Math.round(LOAD_BAR_GAP * ratio))
      this.paintLoadBar(
        ctx,
        width,
        loadBarY,
        loadBarHeight,
        bufferedX,
        `rgba(${this.accentRgb}, ${LOAD_BAR_ALPHA})`,
        `rgba(${ink}, ${LOAD_TRACK_ALPHA})`,
      )

      const barWidth = BAR_WIDTH * ratio
      const barCount = Math.max(
        1,
        Math.floor((width + BAR_GAP * ratio) / (barWidth + BAR_GAP * ratio)),
      )
      const bars = this.barHeights(barCount, now)
      this.drawnBars = bars
      // Once the last song's bars have sunk, a song still without peaks
      // gets the plain band.
      if (this.peaks.length === 0 && !this.morphFrom) {
        // A real track whose own waveform just hasn't loaded yet — radio
        // never reaches here at all now (see SeekBar.vue/
        // MobileTransportControls.vue, which swap this component out
        // entirely for a live-elapsed label instead of mounting it with
        // nothing honest to draw).
        ctx.fillStyle = unplayedColor
        ctx.fillRect(0, baseline - 2, width, 2)
        if (playedX > 0) {
          ctx.fillStyle = playedColor
          ctx.fillRect(0, baseline - 2, playedX, 2)
        }
        ctx.fillStyle = markerColor
        ctx.fillRect(Math.min(width - 1.5, playedX), 0, 1.5, height)
        return
      }

      // The leftover from flooring goes into the gaps, so the bars still
      // span the full width and line up with the playhead's time scale.
      const step = barCount > 1 ? (width - barWidth) / (barCount - 1) : 0
      const radius = barWidth / 2
      const paintBars = (color: string, isPlayed: boolean) => {
        ctx.fillStyle = color
        ctx.beginPath()
        bars.forEach((peak, i) => {
          const x = i * step
          if (x + barWidth / 2 < playedX !== isPlayed) return
          // Only the upper half — bars grow up from a bottom baseline
          // instead of mirroring above/below a center line.
          const barHeight = Math.max(barWidth, peak * baseline * 0.9)
          ctx.roundRect(x, baseline - barHeight, barWidth, barHeight, radius)
        })
        ctx.fill()
      }
      paintBars(unplayedColor, false)
      paintBars(playedColor, true)

      ctx.fillStyle = markerColor
      ctx.fillRect(Math.min(width - 1.5, playedX), 0, 1.5, height)
    },
  },
}
</script>

<style scoped>
.song-waveform {
  display: block;
  width: 100%;
  /* A <canvas> with no HTML width/height attribute has a default
   * intrinsic size of 300x150 — as a flex item, min-width: auto (the
   * default) resolves toward that, not toward width: 100% above, so it
   * refused to shrink past ~300px regardless of how narrow .seek-bar
   * actually was. Overflowed the row's own bounds into neighboring
   * elements whenever the available width dropped below that floor,
   * rather than actually filling "however wide .seek-bar is" the way
   * width: 100% already says it should. */
  min-width: 0;
  height: 24px;
  cursor: pointer;
  touch-action: none;
}

.song-waveform--disabled {
  cursor: default;
}

.song-waveform--dimmed {
  opacity: 0.4;
}
</style>
