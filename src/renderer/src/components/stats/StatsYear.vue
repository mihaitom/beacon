<template>
  <section class="stats-year__section">
    <div class="stats-year__head">
      <h2 class="section-title">{{ $t('stats.yearTitle') }}</h2>
      <!-- Same flat pill as the charts' period, see base.css. -->
      <div v-if="hasOlderYears" class="library-filter">
        <v-select
          v-model="shownYear"
          :items="yearChoices"
          :aria-label="$t('stats.yearPicker')"
          prepend-inner-icon="mdi-calendar-blank-outline"
          density="compact"
          variant="solo-filled"
          rounded="pill"
          flat
          hide-details
          class="stats-year__picker"
        />
      </div>
    </div>
    <p v-if="importing" class="text-body-medium text-medium-emphasis stats-year__notice">
      <v-progress-circular indeterminate size="16" width="2" color="primary" />
      {{
        $t('stats.importRunning', {
          source: sourceName(importStatus?.source),
          n: formatNumber(importStatus?.fetched ?? 0),
        })
      }}
    </p>
    <div v-else-if="importOffer && !imported" class="stats-year__notice">
      <span class="text-body-medium text-medium-emphasis">{{ importOfferText }}</span>
      <v-btn
        v-for="option in options"
        :key="option.source"
        variant="tonal"
        color="primary"
        size="small"
        @click="$emit('start-import', option)"
      >
        {{ sourceName(option.source) }}
      </v-btn>
    </div>

    <p v-if="timestamps.length === 0" class="text-body-medium text-medium-emphasis">
      {{ $t('stats.yearEmpty') }}
    </p>
    <stats-tips v-else class="beacon-panel stats-year">
      <div class="stats-year__streak">
        <div class="stats-year__count">
          <v-icon icon="mdi-fire" size="40" color="primary" />
          {{ formatNumber(streak.current) }}
        </div>
        <p class="text-body-medium text-medium-emphasis">
          {{ $t('stats.streakRecord', { record: formatNumber(streak.longest) }, streak.current) }}
        </p>
      </div>

      <div class="stats-year__calendar">
        <div class="stats-year__weeks">
          <div
            v-for="(week, index) in year"
            :key="index"
            class="stats-year__week"
            :class="{ 'stats-year__week--older': index < year.length - NARROW_WEEKS }"
          >
            <span class="stats-year__month">{{ monthName(week.month) }}</span>
            <template v-for="(day, dayIndex) in week.days" :key="dayIndex">
              <div
                v-if="day"
                class="stats-year__day"
                :class="[
                  `stats-year__day--${day.level}`,
                  { 'stats-year__day--selected': isSelected(day) },
                ]"
                :data-tip="dayTip(day)"
                @click="$emit('select-day', day.date)"
              />
              <div v-else class="stats-year__day stats-year__day--future" />
            </template>
          </div>
        </div>
        <div class="stats-year__legend">
          {{ $t('stats.less') }}
          <span v-for="level in 5" :key="level" :class="`stats-year__day--${level - 1}`" />
          {{ $t('stats.more') }}
        </div>
      </div>

      <div class="stats-year__daytime">
        <p class="stats-year__peak">{{ $t('stats.peakHour', { hour: hourName(peakHour) }) }}</p>
        <div class="stats-year__hours">
          <div
            v-for="(count, hour) in hours"
            :key="hour"
            class="stats-year__hour"
            :class="{ 'stats-year__hour--peak': hour === peakHour }"
            :data-tip="`${hourName(hour)}: ${formatNumber(count)}`"
          >
            <span :style="{ height: `${(count / maxHour) * 100}%` }" />
          </div>
        </div>
        <div class="stats-year__axis text-medium-emphasis">
          <span v-for="hour in axisHours" :key="hour" :style="{ gridColumnStart: hour + 1 }">
            {{ hour }}
          </span>
        </div>
      </div>
    </stats-tips>

    <div v-if="importOffer && imported" class="stats-year__notice stats-year__notice--again">
      <span class="text-body-small text-medium-emphasis">{{ importAgainText }}</span>
      <v-btn
        v-for="option in options"
        :key="option.source"
        variant="text"
        color="primary"
        size="small"
        @click="$emit('start-import', option)"
      >
        {{ sourceName(option.source) }}
      </v-btn>
    </div>

    <div v-if="canUpload && !importing" class="stats-year__notice stats-year__notice--export">
      <span class="text-body-small text-medium-emphasis">{{ exportText }}</span>
      <v-btn
        variant="text"
        color="primary"
        size="small"
        href="https://listenbrainz.org/settings/export/"
        target="_blank"
        rel="noopener noreferrer"
        append-icon="mdi-open-in-new"
      >
        {{ $t('stats.exportOpen') }}
      </v-btn>
      <v-btn
        variant="text"
        color="primary"
        size="small"
        prepend-icon="mdi-upload"
        @click="pickExport"
      >
        {{ $t('stats.exportUpload') }}
      </v-btn>
      <input
        ref="exportFile"
        type="file"
        accept=".zip,application/zip"
        class="stats-year__file"
        @change="onExportPicked"
      />
    </div>
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  buildCalendarYear,
  buildYear,
  listenedYears,
  playsByHour,
  playsShown,
  type YearDay,
  type YearWeek,
} from '@/services/library/listeningYear'
import type { ImportOption, ImportSource } from '@/services/library/playHistoryImport'
import type { PlayHistoryImportStatus } from '@/services/connect/playHistory'
import StatsTips from './StatsTips.vue'

// Weeks that still fit on a phone; the rest are hidden by a container query.
const NARROW_WEEKS = 22
const WEEKS = 53

const RECENT = 'recent'
type YearChoice = typeof RECENT | number

const SOURCE_NAMES: Record<ImportSource, string> = {
  lastfm: 'Last.fm',
  listenbrainz: 'ListenBrainz',
}

export default {
  name: 'StatsYear',
  components: { StatsTips },
  props: {
    timestamps: { type: Array as PropType<number[]>, required: true },
    streak: { type: Object as PropType<{ current: number; longest: number }>, required: true },
    today: { type: Date, required: true },
    importStatus: {
      type: Object as PropType<PlayHistoryImportStatus | null>,
      default: null,
    },
    /** Profiles to offer: two to choose from, or the ones to try again. */
    options: { type: Array as PropType<ImportOption[]>, default: () => [] },
    /** The day whose plays the page lists, marked in the calendar. */
    selectedDay: { type: Date as PropType<Date | null>, default: null },
    /** Whether a ListenBrainz export may be uploaded here. */
    canUpload: { type: Boolean, default: false },
  },
  emits: ['start-import', 'select-day', 'upload-export'],
  data() {
    return {
      axisHours: [0, 6, 12, 18],
      NARROW_WEEKS,
      shownYear: RECENT as YearChoice,
    }
  },
  computed: {
    /** The past 53 weeks, then every calendar year with a play. A clock
     * that ran ahead can leave plays dated later than today, never shown. */
    yearChoices(): { title: string; value: YearChoice }[] {
      const years = listenedYears(this.timestamps).filter(
        (year) => year <= this.today.getFullYear(),
      )
      return [
        { title: this.$t('stats.yearRecent'), value: RECENT },
        ...years.map((year) => ({ title: String(year), value: year })),
      ]
    },
    /** This year alone is what the recent weeks already show. */
    hasOlderYears(): boolean {
      const thisYear = this.today.getFullYear()
      return this.yearChoices.some((choice) => choice.value !== RECENT && choice.value < thisYear)
    },
    year(): YearWeek[] {
      return this.shownYear === RECENT
        ? buildYear(this.timestamps, this.today, WEEKS)
        : buildCalendarYear(this.timestamps, this.shownYear, this.today)
    },
    /** The hours follow the calendar shown, not the whole history. */
    hours(): number[] {
      return playsByHour(playsShown(this.timestamps, this.year))
    },
    maxHour(): number {
      return Math.max(1, ...this.hours)
    },
    peakHour(): number {
      return this.hours.indexOf(Math.max(...this.hours))
    },
    importing(): boolean {
      return this.importStatus?.status === 'running'
    },
    importOffer(): boolean {
      return this.options.length > 0
    },
    imported(): boolean {
      return this.importStatus?.status === 'done'
    },
    importAgainText(): string {
      return this.$t('stats.importAgain', { source: this.sourceName(this.importStatus?.source) })
    },
    exportText(): string {
      return this.importStatus?.error === 'not_an_export'
        ? this.$t('stats.exportWrong')
        : this.$t('stats.exportHint')
    },
    importOfferText(): string {
      if (this.importStatus?.status !== 'failed' || this.importStatus.error === 'not_an_export') {
        return this.$t('stats.importChoose')
      }
      const source = this.sourceName(this.importStatus.source)
      return this.importStatus.error === 'not_found'
        ? this.$t('stats.importNotFound', { source })
        : this.$t('stats.importFailed', { source })
    },
  },
  watch: {
    // Another account, or an import that replaced the history.
    yearChoices(choices: { value: YearChoice }[]): void {
      if (!choices.some((choice) => choice.value === this.shownYear)) this.shownYear = RECENT
    },
  },
  methods: {
    pickExport(): void {
      ;(this.$refs.exportFile as HTMLInputElement).click()
    },
    onExportPicked(event: Event): void {
      const input = event.target as HTMLInputElement
      const [file] = input.files ?? []
      // Cleared, so the same file can be picked again after a failure.
      input.value = ''
      if (file) this.$emit('upload-export', file)
    },
    sourceName(source: ImportSource | undefined): string {
      return source ? SOURCE_NAMES[source] : ''
    },
    formatNumber(value: number): string {
      return value.toLocaleString(this.$i18n.locale)
    },
    monthName(month: number | null): string {
      if (month === null) return ''
      return new Intl.DateTimeFormat(this.$i18n.locale, { month: 'short' }).format(
        new Date(2000, month, 1),
      )
    },
    hourName(hour: number): string {
      return new Intl.DateTimeFormat(this.$i18n.locale, { hour: 'numeric' }).format(
        new Date(2000, 0, 1, hour),
      )
    },
    isSelected(day: YearDay): boolean {
      return this.selectedDay?.getTime() === day.date.getTime()
    },
    dayTip(day: YearDay): string {
      const date = new Intl.DateTimeFormat(this.$i18n.locale, {
        day: 'numeric',
        month: 'short',
        // Only an older year needs naming; the recent weeks speak for themselves.
        year: this.shownYear === RECENT ? undefined : 'numeric',
      }).format(day.date)
      return day.count
        ? this.$t('stats.dayTip', { date, n: this.formatNumber(day.count) }, day.count)
        : this.$t('stats.dayNothing', { date })
    },
  },
}
</script>

<style scoped>
.stats-year__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px 24px;
  margin-bottom: 16px;
}

.stats-year__picker {
  flex: 0 1 auto;
  min-width: 180px;
}

.stats-year__file {
  display: none;
}

.stats-year__notice {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
}

/* On the section: a container query cannot restyle its own container. */
.stats-year__section {
  container-type: inline-size;
  display: flex;
  flex-direction: column;
}

.stats-year {
  flex: 1;
  align-content: center;
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 28px;
}

/* The two small figures side by side, the streak and the hours, and the
 * calendar under them across the whole panel, where its weeks have room. */
@container (min-width: 1100px) {
  .stats-year {
    grid-template-columns: 180px minmax(0, 1fr);
    align-items: end;
  }

  .stats-year__daytime {
    grid-row: 1;
    grid-column: 2;
  }

  .stats-year__calendar {
    grid-row: 2;
    grid-column: 1 / -1;
  }
}

.stats-year__count {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 4rem;
  font-weight: 800;
  line-height: 1;
  letter-spacing: -0.03em;
  font-variant-numeric: tabular-nums;
}

.stats-year__weeks {
  display: flex;
  gap: 3px;
}

.stats-year__week {
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

@container (max-width: 620px) {
  .stats-year__week--older {
    display: none;
  }
}

/* Wider than its week: the label runs over the columns beside it. */
.stats-year__month {
  height: 16px;
  overflow: visible;
  font-size: 0.74rem;
  white-space: nowrap;
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.stats-year__day {
  aspect-ratio: 1;
  border-radius: 2.5px;
}

.stats-year__day:not(.stats-year__day--future) {
  cursor: pointer;
}

.stats-year__day--selected {
  outline: 2px solid rgb(var(--v-theme-on-surface));
  outline-offset: 1px;
}

.stats-year__day--future {
  background: none;
}

.stats-year__day--0 {
  background: rgba(var(--v-theme-on-surface), 0.05);
}

.stats-year__day--1 {
  background: rgba(var(--v-theme-primary), 0.25);
}

.stats-year__day--2 {
  background: rgba(var(--v-theme-primary), 0.45);
}

.stats-year__day--3 {
  background: rgba(var(--v-theme-primary), 0.72);
}

.stats-year__day--4 {
  background: rgb(var(--v-theme-primary));
}

.stats-year__legend {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
  margin-top: 8px;
  font-size: 0.74rem;
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.stats-year__legend span {
  width: 11px;
  height: 11px;
  border-radius: 2.5px;
}

.stats-year__peak {
  font-weight: 600;
}

.stats-year__hours {
  display: flex;
  align-items: flex-end;
  gap: 3px;
  height: 92px;
  margin-top: 12px;
}

.stats-year__hour {
  display: flex;
  flex: 1 1 0;
  align-items: flex-end;
  min-width: 0;
  height: 100%;
}

.stats-year__hour span {
  display: block;
  width: 100%;
  border-radius: 3px 3px 0 0;
  background: rgba(var(--v-theme-primary), 0.38);
}

.stats-year__hour:hover span,
.stats-year__hour--peak span {
  background: rgb(var(--v-theme-primary));
}

/* The same 24 columns as the bars, so a label stands under its own hour. */
.stats-year__axis {
  display: grid;
  grid-template-columns: repeat(24, minmax(0, 1fr));
  column-gap: 3px;
  margin-top: 5px;
  white-space: nowrap;
  font-size: 0.74rem;
}
.stats-year__notice--again,
.stats-year__notice--export {
  margin-top: 10px;
  margin-bottom: 0;
}
</style>
