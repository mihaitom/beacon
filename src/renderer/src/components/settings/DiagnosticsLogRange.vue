<template>
  <v-menu v-model="open" :close-on-content-click="false" location="bottom start">
    <template #activator="{ props: activator }">
      <v-btn
        v-bind="activator"
        class="log-chip"
        :class="{ 'log-chip--on': active }"
        variant="tonal"
        rounded="pill"
        size="small"
        prepend-icon="mdi-calendar-range"
        append-icon="mdi-menu-down"
      >
        {{ label }}
      </v-btn>
    </template>

    <v-card class="range-card">
      <div class="range-presets">
        <v-btn
          v-for="preset in presets"
          :key="preset.id"
          variant="tonal"
          rounded="pill"
          size="small"
          @click="applyPreset(preset.id)"
        >
          {{ preset.title }}
        </v-btn>
      </div>

      <!-- Vuetify's own strings and the month names follow the app's
         - language, not Vuetify's default English. -->
      <v-locale-provider :locale="$i18n.locale">
        <v-date-picker
          v-if="compact"
          v-model="dates"
          multiple="range"
          :min="minDate"
          :max="maxDate"
          hide-header
          color="primary"
          class="range-picker"
        />
        <VDateRangePicker
          v-else
          v-model="dates"
          :min="minDate"
          :max="maxDate"
          color="primary"
          class="range-picker"
        />
      </v-locale-provider>

      <!-- A day is often too coarse: the minutes around a problem are what
         - a bug report needs. -->
      <div class="range-times">
        <v-text-field
          v-model="from"
          type="time"
          :label="$t('settings.logRangeFromTime')"
          :disabled="!dates.length"
          variant="solo-filled"
          density="compact"
          flat
          hide-details
        />
        <v-text-field
          v-model="to"
          type="time"
          :label="$t('settings.logRangeToTime')"
          :disabled="!dates.length"
          variant="solo-filled"
          density="compact"
          flat
          hide-details
        />
      </div>

      <v-card-actions>
        <v-btn variant="text" :disabled="!active" @click="clear">
          {{ $t('settings.logRangeAll') }}
        </v-btn>
        <v-spacer />
        <v-btn variant="text" color="primary" @click="open = false">
          {{ $t('common.close') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-menu>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { VDateRangePicker } from 'vuetify/labs/VDateRangePicker'

export interface LogRange {
  /** `YYYY-MM-DDTHH:MM:SS`, inclusive; empty for open. */
  start: string
  end: string
}

type Preset = 'quarter' | 'hour' | 'today'

const pad = (n: number) => String(n).padStart(2, '0')
const day = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
const clock = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`

/** Every day from the first to the last: what the range picker's model
 * holds once a range is picked. */
function daysBetween(first: Date, last: Date): Date[] {
  const days: Date[] = []
  const at = new Date(first.getFullYear(), first.getMonth(), first.getDate())
  while (at <= last) {
    days.push(new Date(at))
    at.setDate(at.getDate() + 1)
  }
  return days
}

/** A time span to narrow the log to: days from the calendar, made finer
 * with a start and end time, or one of the spans a bug report usually wants. */
export default {
  name: 'DiagnosticsLogRange',
  components: { VDateRangePicker },
  props: {
    modelValue: { type: Object as PropType<LogRange>, required: true },
    /** The source's first and last time, to keep the calendar to its days. */
    first: { type: String, default: '' },
    last: { type: String, default: '' },
    compact: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      open: false,
      dates: [] as Date[],
      from: '',
      to: '',
      /** The preset last picked and what it gave, to name it on the chip
       * for as long as nothing has been changed by hand. */
      preset: null as { title: string; range: LogRange } | null,
    }
  },
  computed: {
    active(): boolean {
      return !!(this.modelValue.start || this.modelValue.end)
    },
    minDate(): string | undefined {
      return this.first.slice(0, 10) || undefined
    },
    maxDate(): string | undefined {
      // Today at the latest: a live log goes on past its last line.
      return this.last ? day(new Date()) : undefined
    },
    presets(): { id: Preset; title: string }[] {
      return [
        { id: 'quarter', title: this.$t('settings.logRangeQuarter') },
        { id: 'hour', title: this.$t('settings.logRangeHour') },
        { id: 'today', title: this.$t('settings.logRangeToday') },
      ]
    },
    range(): LogRange {
      const sorted = [...this.dates].sort((a, b) => a.getTime() - b.getTime())
      const first = sorted[0]
      const last = sorted.at(-1)
      if (!first || !last) return { start: '', end: '' }
      return {
        start: `${day(first)}T${this.from || '00:00'}:00`,
        end: `${day(last)}T${this.to || '23:59'}:59`,
      }
    },
    label(): string {
      const { start, end } = this.modelValue
      if (!start && !end) return this.$t('settings.logRange')
      if (this.preset?.range.start === start && this.preset.range.end === end) {
        return this.preset.title
      }
      const format = (stamp: string) =>
        new Intl.DateTimeFormat(this.$i18n.locale, {
          day: 'numeric',
          month: 'short',
          hour: '2-digit',
          minute: '2-digit',
        }).format(new Date(stamp))
      return this.$t('settings.logRangeSpan', { from: format(start), to: format(end) })
    },
  },
  watch: {
    range(value: LogRange) {
      if (value.start !== this.modelValue.start || value.end !== this.modelValue.end) {
        this.$emit('update:modelValue', value)
      }
    },
    modelValue: {
      immediate: true,
      handler(value: LogRange) {
        // Cleared from outside ("reset filters"): the calendar follows.
        if (!value.start && !value.end && this.dates.length) this.clear()
      },
    },
  },
  methods: {
    applyPreset(preset: Preset) {
      const now = new Date()
      const since =
        preset === 'today'
          ? new Date(now.getFullYear(), now.getMonth(), now.getDate())
          : new Date(now.getTime() - (preset === 'hour' ? 60 : 15) * 60_000)
      this.dates = daysBetween(since, now)
      this.from = preset === 'today' ? '' : clock(since)
      // Open at the end: the log goes on while the view follows it.
      this.to = ''
      this.preset = {
        title: this.presets.find((p) => p.id === preset)?.title ?? '',
        range: this.range,
      }
      this.open = false
    },
    clear() {
      this.dates = []
      this.from = ''
      this.to = ''
    },
  },
}
</script>

<style scoped>
.range-card {
  padding-top: 12px;
}

.range-presets {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 0 16px 4px;
}

.range-picker {
  background: transparent;
}

.range-times {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
  padding: 4px 16px 0;
}

/* The type floor: a focused field under 16px zooms a phone's page in. */
.range-times :deep(input) {
  font-size: 16px;
}
</style>
