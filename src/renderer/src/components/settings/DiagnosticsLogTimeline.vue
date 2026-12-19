<template>
  <div v-if="bars.length" class="timeline">
    <!-- Dragged across to pick a span, or tapped for one bar's. The
       - calendar in the rail picks the same thing without a pointer. -->
    <div
      ref="track"
      class="timeline__track"
      @pointerdown="onDown"
      @pointermove="onMove"
      @pointerup="onUp"
      @pointercancel="drag = null"
    >
      <div v-for="(bar, index) in bars" :key="index" class="timeline__bar" :title="bar.title">
        <span class="timeline__part timeline__part--error" :style="{ height: bar.error }" />
        <span class="timeline__part timeline__part--warning" :style="{ height: bar.warning }" />
        <span class="timeline__part" :style="{ height: bar.normal }" />
      </div>
      <span
        v-for="at in restartMarks"
        :key="at"
        class="timeline__restart"
        :style="{ left: `${at * 100}%` }"
      />
      <div
        v-if="brush"
        class="timeline__brush"
        :style="{ left: `${brush[0] * 100}%`, width: `${(brush[1] - brush[0]) * 100}%` }"
      />
    </div>
    <div class="timeline__axis">
      <span v-for="tick in ticks" :key="tick">{{ tick }}</span>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { formatStamp, spansDays, stampMs, toStamp } from '@/services/logTime'
import type { LogRange } from './DiagnosticsLogRange.vue'

/** Below this a pointer that went down and up is a tap, not a drag. */
const TAP_PX = 4
const AXIS_TICKS = 5

/**
 * The log over time: one bar per slice of its whole span, warnings and
 * errors stacked in their colours under the rest - where a problem shows
 * before a line of it is read. Restarts are marked across it.
 */
export default {
  name: 'DiagnosticsLogTimeline',
  props: {
    histogram: { type: Array as PropType<[number, number, number][]>, required: true },
    first: { type: String, required: true },
    last: { type: String, required: true },
    restarts: { type: Array as PropType<string[]>, default: () => [] },
    modelValue: { type: Object as PropType<LogRange>, required: true },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      drag: null as { from: number; to: number; x: number } | null,
    }
  },
  computed: {
    startMs(): number {
      return stampMs(this.first)
    },
    spanMs(): number {
      return Math.max(1000, stampMs(this.last) - this.startMs)
    },
    withDay(): boolean {
      return spansDays(this.first, this.last)
    },
    bars(): { normal: string; warning: string; error: string; title: string }[] {
      const highest = Math.max(1, ...this.histogram.map(([n, w, e]) => n + w + e))
      const slice = this.spanMs / Math.max(1, this.histogram.length)
      const height = (count: number) => `${(100 * count) / highest}%`
      return this.histogram.map(([normal, warnings, errors], index) => ({
        normal: height(normal),
        warning: height(warnings),
        error: height(errors),
        title: this.$t('settings.logTimelineBar', {
          time: formatStamp(toStamp(this.startMs + index * slice), this.$i18n.locale, this.withDay),
          count: normal + warnings + errors,
          warnings,
          errors,
        }),
      }))
    },
    ticks(): string[] {
      return Array.from({ length: AXIS_TICKS }, (_, i) =>
        formatStamp(
          toStamp(this.startMs + (i / (AXIS_TICKS - 1)) * this.spanMs),
          this.$i18n.locale,
          this.withDay,
        ),
      )
    },
    restartMarks(): number[] {
      return this.restarts.map(this.fraction).filter((at) => at >= 0 && at <= 1)
    },
    /** The span being dragged, whichever way. */
    dragged(): [number, number] | null {
      if (!this.drag) return null
      const { from, to } = this.drag
      return [Math.min(from, to), Math.max(from, to)]
    },
    /** The span shown on the bars: the one being dragged, else the one
     * picked - wherever it was picked - clipped to the log's own span. */
    brush(): [number, number] | null {
      if (this.dragged) return this.dragged
      const { start, end } = this.modelValue
      if (!start && !end) return null
      const from = Math.max(0, start ? this.fraction(start) : 0)
      const to = Math.min(1, end ? this.fraction(end) : 1)
      return to > from ? [from, to] : null
    },
  },
  methods: {
    fraction(stamp: string): number {
      return (stampMs(stamp) - this.startMs) / this.spanMs
    },
    at(event: PointerEvent): number {
      const box = (this.$refs.track as HTMLElement).getBoundingClientRect()
      return Math.min(1, Math.max(0, (event.clientX - box.left) / box.width))
    },
    onDown(event: PointerEvent) {
      ;(event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId)
      const at = this.at(event)
      this.drag = { from: at, to: at, x: event.clientX }
    },
    onMove(event: PointerEvent) {
      if (this.drag) this.drag.to = this.at(event)
    },
    onUp(event: PointerEvent) {
      if (!this.drag || !this.dragged) return
      let [from, to] = this.dragged
      if (Math.abs(event.clientX - this.drag.x) < TAP_PX) {
        // A tap: the bar under it.
        const count = this.histogram.length
        const index = Math.min(count - 1, Math.floor(this.drag.from * count))
        ;[from, to] = [index / count, (index + 1) / count]
      }
      this.drag = null
      this.$emit('update:modelValue', {
        start: toStamp(this.startMs + from * this.spanMs),
        // Whole seconds, inclusive: the end's own second is still in.
        end: toStamp(this.startMs + to * this.spanMs),
      })
    },
  },
}
</script>

<style scoped>
.timeline {
  padding: 0 24px 4px;
}

.timeline__track {
  position: relative;
  display: flex;
  align-items: flex-end;
  gap: 2px;
  height: 56px;
  cursor: crosshair;
  /* The drag is the timeline's: a phone must not scroll the page under it. */
  touch-action: none;
  user-select: none;
}

.timeline__bar {
  display: flex;
  flex: 1;
  flex-direction: column-reverse;
  height: 100%;
  min-width: 0;
}

.timeline__part {
  display: block;
  flex: none;
  background: rgba(var(--v-theme-on-surface), 0.16);
}

.timeline__part:last-child {
  border-radius: 2px 2px 0 0;
}

.timeline__bar:hover .timeline__part:last-child {
  background: rgba(var(--v-theme-on-surface), 0.3);
}

/* Errors at the foot of the bar, where the eye reads a row of bars from. */
.timeline__part--error {
  background: rgb(var(--v-theme-error));
}

.timeline__part--warning {
  background: rgb(var(--v-theme-warning));
}

.timeline__restart {
  position: absolute;
  top: -4px;
  bottom: 0;
  width: 2px;
  margin-left: -1px;
  border-radius: 1px;
  background: rgb(var(--v-theme-info));
  pointer-events: none;
}

/* The picked span in the accent: it is what the controls have done. */
.timeline__brush {
  position: absolute;
  top: -4px;
  bottom: -4px;
  border-right: 1.5px solid rgb(var(--v-theme-primary));
  border-left: 1.5px solid rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.1);
  pointer-events: none;
}

.timeline__axis {
  display: flex;
  justify-content: space-between;
  padding-top: 4px;
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.6875rem;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-disabled-opacity));
}
</style>
