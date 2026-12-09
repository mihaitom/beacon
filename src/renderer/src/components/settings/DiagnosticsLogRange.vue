<template>
  <!-- In the rail, the choices are rows of their own; on a phone, with no
     - rail, they sit in a menu behind one chip. -->
  <v-menu v-if="compact" v-model="menuOpen" :close-on-content-click="false">
    <template #activator="{ props: activator }">
      <v-btn
        v-bind="activator"
        class="log-chip"
        :class="{ 'log-chip--on': active }"
        variant="tonal"
        rounded="pill"
        size="small"
        append-icon="mdi-menu-down"
      >
        {{ chosenTitle }}
      </v-btn>
    </template>
    <v-card class="range-sheet">
      <div class="range-options">
        <DiagnosticsLogFacet
          v-for="option in options"
          :key="option.id"
          :on="option.id === chosen"
          @click="choose(option.id)"
        >
          {{ option.title }}
        </DiagnosticsLogFacet>
      </div>
      <v-locale-provider :locale="$i18n.locale">
        <v-date-picker
          v-model="dates"
          multiple="range"
          :min="minDate"
          :max="maxDate"
          hide-header
          color="primary"
          class="range-picker"
        />
      </v-locale-provider>
      <div class="range-times">
        <v-text-field
          v-model="from"
          type="time"
          variant="solo-filled"
          density="compact"
          flat
          hide-details
          :label="$t('settings.logRangeFromTime')"
        />
        <v-text-field
          v-model="to"
          type="time"
          variant="solo-filled"
          density="compact"
          flat
          hide-details
          :label="$t('settings.logRangeToTime')"
        />
      </div>
    </v-card>
  </v-menu>

  <div v-else class="range-options" role="radiogroup" :aria-label="$t('settings.logRangeTitle')">
    <DiagnosticsLogFacet
      v-for="option in options"
      :key="option.id"
      role="radio"
      :aria-checked="option.id === chosen"
      :on="option.id === chosen"
      @click="choose(option.id)"
    >
      {{ option.title }}
    </DiagnosticsLogFacet>
    <v-menu v-model="menuOpen" :close-on-content-click="false" location="end top" offset="12">
      <template #activator="{ props: activator }">
        <DiagnosticsLogFacet v-bind="activator" class="range-more">
          {{ $t('settings.logRangeCustom') }}
        </DiagnosticsLogFacet>
      </template>
      <v-card class="range-sheet">
        <!-- Vuetify's own strings and the month names follow the app's
           - language, not Vuetify's default English. -->
        <v-locale-provider :locale="$i18n.locale">
          <VDateRangePicker
            v-model="dates"
            :min="minDate"
            :max="maxDate"
            color="primary"
            class="range-picker"
          />
        </v-locale-provider>
        <!-- A day is often too coarse: the minutes around a problem are
           - what a bug report needs. -->
        <div class="range-times">
          <v-text-field
            v-model="from"
            type="time"
            variant="solo-filled"
            density="compact"
            flat
            hide-details
            :label="$t('settings.logRangeFromTime')"
          />
          <v-text-field
            v-model="to"
            type="time"
            variant="solo-filled"
            density="compact"
            flat
            hide-details
            :label="$t('settings.logRangeToTime')"
          />
        </div>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" color="primary" @click="menuOpen = false">
            {{ $t('common.close') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-menu>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { VDateRangePicker } from 'vuetify/labs/VDateRangePicker'
import { formatStamp, spansDays, toStamp } from '@/services/logTime'
import DiagnosticsLogFacet from './DiagnosticsLogFacet.vue'

export interface LogRange {
  /** `YYYY-MM-DDTHH:MM:SS`, inclusive; empty for open. */
  start: string
  end: string
}

type Preset = 'all' | 'quarter' | 'hour' | 'today'
/** A span picked some other way: the calendar, or the timeline. */
type Choice = Preset | 'span'

const day = (stamp: string) => stamp.slice(0, 10)
const clock = (stamp: string) => stamp.slice(11, 16)

/** Every day from the first to the last: what the range picker's model
 * holds once a range is picked. */
function daysBetween(first: string, last: string): Date[] {
  const days: Date[] = []
  const at = new Date(`${day(first)}T00:00:00`)
  const until = new Date(`${day(last)}T00:00:00`)
  while (at <= until) {
    days.push(new Date(at))
    at.setDate(at.getDate() + 1)
  }
  return days
}

/** The span a preset stands for, from now. */
function presetRange(preset: Preset, now = Date.now()): LogRange {
  if (preset === 'all') return { start: '', end: '' }
  if (preset === 'today') {
    const today = toStamp(now).slice(0, 10)
    return { start: `${today}T00:00:00`, end: `${today}T23:59:59` }
  }
  const minutes = preset === 'hour' ? 60 : 15
  // Open at the end: the log goes on while the view follows it.
  return { start: toStamp(now - minutes * 60_000), end: '' }
}

/**
 * The log's time span: the spans a bug report usually wants, and any other
 * from a calendar made finer with a start and end time. A span dragged on
 * the timeline shows here too, as its own row.
 */
export default {
  name: 'DiagnosticsLogRange',
  components: { DiagnosticsLogFacet, VDateRangePicker },
  props: {
    modelValue: { type: Object as PropType<LogRange>, required: true },
    /** The source's first and last time, to keep the calendar to its days. */
    first: { type: String, default: '' },
    last: { type: String, default: '' },
    /** On a phone: one chip and a menu instead of rows in the rail. */
    compact: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      menuOpen: false,
      dates: [] as Date[],
      from: '',
      to: '',
      /** The preset last picked and what it gave: a preset is relative to
       * the moment it was picked, so it is matched by what it gave. */
      preset: null as { id: Preset; range: LogRange } | null,
    }
  },
  computed: {
    active(): boolean {
      return !!(this.modelValue.start || this.modelValue.end)
    },
    chosen(): Choice {
      if (!this.active) return 'all'
      const { start, end } = this.modelValue
      if (this.preset && this.preset.range.start === start && this.preset.range.end === end) {
        return this.preset.id
      }
      return 'span'
    },
    spanTitle(): string {
      const { start, end } = this.modelValue
      const locale = this.$i18n.locale
      const withDay =
        !end || !start || spansDays(start, end) || day(start) !== toStamp(Date.now()).slice(0, 10)
      if (!end)
        return this.$t('settings.logRangeSince', { from: formatStamp(start, locale, withDay) })
      if (!start)
        return this.$t('settings.logRangeUntil', { to: formatStamp(end, locale, withDay) })
      return this.$t('settings.logRangeSpan', {
        from: formatStamp(start, locale, withDay),
        to: formatStamp(end, locale, spansDays(start, end)),
      })
    },
    options(): { id: Choice; title: string }[] {
      const options: { id: Choice; title: string }[] = [
        { id: 'all', title: this.$t('settings.logRange') },
        { id: 'quarter', title: this.$t('settings.logRangeQuarter') },
        { id: 'hour', title: this.$t('settings.logRangeHour') },
        { id: 'today', title: this.$t('settings.logRangeToday') },
      ]
      if (this.chosen === 'span') options.push({ id: 'span', title: this.spanTitle })
      return options
    },
    chosenTitle(): string {
      return this.options.find((o) => o.id === this.chosen)?.title ?? ''
    },
    minDate(): string | undefined {
      return day(this.first) || undefined
    },
    maxDate(): string | undefined {
      // Today at the latest: a live log goes on past its last line.
      return this.last ? toStamp(Date.now()).slice(0, 10) : undefined
    },
    /** What the calendar and the time fields say together. */
    picked(): LogRange {
      const days = [...this.dates].sort((a, b) => a.getTime() - b.getTime())
      const first = days[0]
      const last = days.at(-1)
      if (!first || !last) return { start: '', end: '' }
      return {
        start: `${toStamp(first.getTime()).slice(0, 10)}T${this.from || '00:00'}:00`,
        end: `${toStamp(last.getTime()).slice(0, 10)}T${this.to || '23:59'}:59`,
      }
    },
  },
  watch: {
    picked(value: LogRange) {
      // Only once the calendar has something: emptying it while a preset
      // or the timeline holds the span must not clear that.
      if (!this.dates.length) return
      if (value.start !== this.modelValue.start || value.end !== this.modelValue.end) {
        this.$emit('update:modelValue', value)
      }
    },
    modelValue: {
      immediate: true,
      handler(value: LogRange) {
        if (value.start === this.picked.start && value.end === this.picked.end) return
        // Picked elsewhere - a preset, the timeline, "clear filters": the
        // calendar shows it, so it is changed from there rather than anew.
        if (!value.start || !value.end) {
          this.dates = []
          this.from = ''
          this.to = ''
          return
        }
        this.dates = daysBetween(value.start, value.end)
        this.from = clock(value.start) === '00:00' ? '' : clock(value.start)
        this.to = clock(value.end) === '23:59' ? '' : clock(value.end)
      },
    },
  },
  methods: {
    choose(choice: Choice) {
      if (choice === 'span') return
      const range = presetRange(choice)
      this.preset = { id: choice, range }
      this.$emit('update:modelValue', range)
      this.menuOpen = false
    },
  },
}
</script>

<style scoped>
.range-options {
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.range-sheet {
  padding-top: 8px;
}

.range-sheet .range-options {
  padding: 4px 8px 8px;
}

.range-picker {
  background: transparent;
}

.range-times {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
  padding: 4px 16px 12px;
}

/* The type floor: a focused field under 16px zooms a phone's page in. */
.range-times :deep(input) {
  font-size: 16px;
}

/* The row that opens the calendar reads as a way further, not a choice. */
.range-more {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}
</style>
