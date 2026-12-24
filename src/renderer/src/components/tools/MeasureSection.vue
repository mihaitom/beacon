<template>
  <section class="measure">
    <!-- The run going, or the form for the next one: one at a time. -->
    <tool-progress
      v-if="status?.running"
      :title="$t(status.paused ? 'tools.measure.paused' : 'tools.measure.running')"
      :line="runLine"
      :percent="status.albums ? progress : null"
    >
      <v-btn
        variant="tonal"
        rounded="pill"
        :prepend-icon="status.paused ? 'mdi-play' : 'mdi-pause'"
        :loading="busy"
        @click="control(status.paused ? 'resume' : 'pause')"
      >
        {{ $t(status.paused ? 'tools.measure.resume' : 'tools.measure.pause') }}
      </v-btn>
      <v-btn
        variant="text"
        rounded="pill"
        prepend-icon="mdi-stop"
        :disabled="busy"
        @click="control('stop')"
      >
        {{ $t('tools.measure.stop') }}
      </v-btn>
    </tool-progress>

    <tool-head v-else :text="$t('tools.measure.intro')">
      <template #status>
        <p v-if="lastRun" class="text-body-small text-medium-emphasis">{{ lastRun }}</p>
        <p v-if="status?.error" class="text-body-small text-error">
          {{ $t('tools.measure.error', { error: status.error }) }}
        </p>
        <p v-if="nothingToWrite" class="text-body-small text-warning">{{ nothingToWrite }}</p>
      </template>
      <v-btn
        color="primary"
        variant="flat"
        rounded="pill"
        prepend-icon="mdi-waveform"
        :disabled="!canStart"
        :loading="busy"
        @click="start"
      >
        {{ $t('tools.measure.start') }}
      </v-btn>
      <template #options>
        <div class="measure__options">
          <choice-tiles v-model="scope" :options="scopes" :label="$t('tools.measure.scope')" />
          <div class="measure__switches">
            <div class="measure__kinds">
              <v-checkbox
                v-model="request.loudness"
                :label="$t('tools.measure.loudness')"
                color="primary"
                density="compact"
                hide-details
              />
              <v-checkbox
                v-model="request.tempo"
                :label="$t('tools.measure.tempo')"
                color="primary"
                density="compact"
                hide-details
              />
            </div>
            <v-checkbox
              v-model="request.hardlinks"
              :label="$t('tools.measure.hardlinks')"
              color="primary"
              density="compact"
              hide-details
            />
            <p class="text-body-small text-medium-emphasis measure__hint">
              {{ $t('tools.measure.hardlinksHint') }}
            </p>
          </div>
        </div>
      </template>
    </tool-head>

    <div v-if="libraries.length" class="beacon-panel beacon-panel--flush measure__libraries">
      <div v-for="library in libraries" :key="library.id" class="measure__library">
        <div class="measure__library-head">
          <span class="measure__library-name">{{ library.name }}</span>
          <span class="text-body-small text-medium-emphasis">
            {{ $t('tools.measure.songs', { n: number(library.songs) }, library.songs) }}
          </span>
        </div>
        <p v-if="!library.writable" class="text-body-small measure__read-only">
          <v-icon icon="mdi-lock-outline" size="16" />
          {{ $t('tools.measure.readOnly') }}
        </p>
        <p v-if="!library.songs" class="text-body-small text-medium-emphasis">
          {{ $t('tools.measure.noSongs') }}
        </p>
        <div v-else class="measure__meters">
          <div v-for="meter in metersOf(library)" :key="meter.kind" class="measure__meter">
            <div class="measure__meter-label">
              <span class="measure__meter-name">{{ meter.name }}</span>
              <span class="measure__meter-share">{{ meter.share }}</span>
            </div>
            <v-progress-linear
              :model-value="meter.percent"
              color="primary"
              bg-color="on-surface"
              height="6"
              rounded
              :aria-label="`${library.name}: ${meter.name} ${meter.share}`"
            />
            <span class="text-body-small text-medium-emphasis">{{ meter.detail }}</span>
          </div>
        </div>
      </div>
    </div>

    <div v-if="status?.problemCount" class="measure__problems">
      <h3 class="eyebrow-label panel-title">
        {{ $t('tools.measure.problemsTitle', { n: number(status.problemCount) }) }}
      </h3>
      <ul class="beacon-panel beacon-panel--flush measure__problem-list">
        <li
          v-for="(problem, i) in status.problems"
          :key="`${problem.library}/${problem.path}/${i}`"
          class="measure__problem"
        >
          <span class="measure__problem-path">{{ problem.path }}</span>
          <span class="text-body-small text-medium-emphasis">
            {{ problemText(problem) }}
          </span>
        </li>
      </ul>
      <p v-if="moreProblems" class="text-body-small text-medium-emphasis measure__more">
        {{ $t('tools.measure.moreProblems', { n: number(moreProblems) }) }}
      </p>
    </div>
  </section>
</template>

<script lang="ts">
import ChoiceTiles, { type ChoiceTile } from '@/components/ChoiceTiles.vue'
import {
  controlMeasuring,
  getMeasureStatus,
  listMeasureLibraries,
  ownLibraryErrorKey,
  startMeasuring,
  type MeasureCount,
  type MeasureLibrary,
  type MeasureProblem,
  type MeasureStatus,
} from '@/services/connect/ownLibrary'
import { formatTimestamp } from '@/services/library/songFormat'
import { formatNumber, formatShare } from '@/services/library/statsFormat'
import ToolHead from './ToolHead.vue'
import ToolProgress from './ToolProgress.vue'

// While a run goes: how often its progress is asked for, and every how
// many of those the libraries' counts too. Those go over every song, about
// 0.2 s at 100,000 (measured 2026-12-13), so every 30 s rather than each time.
const RUN_POLL_MS = 2000
const COVERAGE_EVERY = 15

interface Meter {
  kind: 'loudness' | 'tempo'
  name: string
  percent: number
  share: string
  detail: string
}

/**
 * Measuring ReplayGain and BPM in Beacon's own library and writing them into
 * the files (library/internal/measure): how far each library is, a run's
 * progress, and what it left alone. Only one run at a time, started by hand.
 */
export default {
  name: 'MeasureSection',
  components: { ChoiceTiles, ToolHead, ToolProgress },
  data() {
    return {
      libraries: [] as MeasureLibrary[],
      status: null as MeasureStatus | null,
      request: { loudness: true, tempo: true, hardlinks: false },
      scope: 'missing',
      busy: false,
      timer: null as ReturnType<typeof setInterval> | null,
      polls: 0,
    }
  },
  computed: {
    scopes(): ChoiceTile[] {
      return [
        {
          value: 'missing',
          icon: 'mdi-playlist-plus',
          name: this.$t('tools.measure.scopeMissing'),
          hint: this.$t('tools.measure.scopeMissingHint'),
        },
        {
          value: 'all',
          icon: 'mdi-refresh',
          name: this.$t('tools.measure.scopeAll'),
          hint: this.$t('tools.measure.scopeAllHint'),
        },
      ]
    },
    /** Why no run can be started, or '' when one can. A read-write
     * library of only formats Beacon does not write would find no album. */
    nothingToWrite(): string {
      if (!this.libraries.length) return ''
      const writable = this.libraries.filter((l) => l.writable)
      if (!writable.length) return this.$t('tools.measure.allReadOnly')
      if (!writable.some((l) => l.writableSongs > 0))
        return this.$t('tools.measure.noWritableSongs')
      return ''
    },
    canStart(): boolean {
      return (
        !!this.status &&
        !this.status.running &&
        (this.request.loudness || this.request.tempo) &&
        this.libraries.length > 0 &&
        !this.nothingToWrite
      )
    },
    progress(): number {
      const st = this.status
      return st && st.albums ? (st.albumsDone / st.albums) * 100 : 0
    },
    runLine(): string {
      const st = this.status
      if (!st?.albums) return this.$t('tools.measure.finding')
      const albums = { done: this.number(st.albumsDone), total: this.number(st.albums) }
      return `${this.$t('tools.measure.albumOf', albums)} · ${this.counts}`
    },
    counts(): string {
      const st = this.status
      if (!st) return ''
      return this.$t('tools.measure.counts', {
        written: this.number(st.written),
        unchanged: this.number(st.unchanged),
        problems: this.number(st.problemCount),
      })
    },
    lastRun(): string {
      const st = this.status
      const when = formatTimestamp(st?.finished, this.$i18n.locale)
      if (!st || !when) return ''
      if (!st.albums && !st.error) return this.$t('tools.measure.lastRunNothing', { when })
      return `${this.$t('tools.measure.lastRun', { when })} · ${this.counts}`
    },
    moreProblems(): number {
      const st = this.status
      return st ? st.problemCount - st.problems.length : 0
    },
  },
  created() {
    void this.load()
  },
  beforeUnmount() {
    this.stopPolling()
  },
  methods: {
    number(value: number): string {
      return formatNumber(value, this.$i18n.locale)
    },
    async load() {
      try {
        ;[this.libraries, this.status] = await Promise.all([
          listMeasureLibraries(),
          getMeasureStatus(),
        ])
      } catch (error) {
        this.failed(error)
      }
      this.followRun()
    },
    /** Polls while a run goes; the counts once more when it ends. */
    followRun() {
      if (!this.status?.running) {
        this.stopPolling()
        return
      }
      this.timer ??= setInterval(() => void this.poll(), RUN_POLL_MS)
    },
    async poll() {
      try {
        this.status = await getMeasureStatus()
        this.polls += 1
        if (!this.status.running || this.polls % COVERAGE_EVERY === 0) {
          this.libraries = await listMeasureLibraries()
        }
      } catch (error) {
        console.error('[tools] Asking for the measuring failed:', error)
      }
      this.followRun()
    },
    stopPolling() {
      if (this.timer !== null) clearInterval(this.timer)
      this.timer = null
    },
    async start() {
      this.busy = true
      try {
        this.status = await startMeasuring({ ...this.request, overwrite: this.scope === 'all' })
      } catch (error) {
        // Someone else started one meanwhile: show theirs.
        if (ownLibraryErrorKey(error) === 'running') {
          this.status = await getMeasureStatus().catch(() => this.status)
        } else {
          this.failed(error)
        }
      } finally {
        this.busy = false
      }
      this.followRun()
    },
    async control(action: 'pause' | 'resume' | 'stop') {
      this.busy = true
      try {
        this.status = await controlMeasuring(action)
      } catch (error) {
        this.failed(error)
      } finally {
        this.busy = false
      }
      this.followRun()
    },
    failed(error: unknown) {
      console.error('[tools] Measuring:', error)
      this.$emitter.emit('toast', {
        level: 'error',
        title: this.$t('tools.measure.title'),
        message: this.$t('tools.measure.failed'),
      })
    },
    metersOf(library: MeasureLibrary): Meter[] {
      return [
        this.meter(library, 'loudness', library.loudness),
        this.meter(library, 'tempo', library.tempo),
      ]
    },
    meter(library: MeasureLibrary, kind: Meter['kind'], count: MeasureCount): Meter {
      const notWritten = library.songs - count.done - count.open - count.partial - count.unsure
      const parts = [
        count.open && this.$t('tools.measure.open', { n: this.number(count.open) }),
        count.partial && this.$t('tools.measure.partial', { n: this.number(count.partial) }),
        count.unsure &&
          this.$t(kind === 'tempo' ? 'tools.measure.tempoUnsure' : 'tools.measure.loudnessUnsure', {
            n: this.number(count.unsure),
          }),
        notWritten > 0 && this.$t('tools.measure.notWritten', { n: this.number(notWritten) }),
      ].filter((part): part is string => !!part)
      return {
        kind,
        name: this.$t(kind === 'tempo' ? 'tools.measure.tempo' : 'tools.measure.loudness'),
        // Over every song, those in formats not written too: the bar says
        // how much of the library has the value, and the line why not all.
        percent: (count.done / library.songs) * 100,
        share: formatShare(count.done, library.songs, this.$i18n.locale),
        detail: parts.length ? parts.join(' · ') : this.$t('tools.measure.complete'),
      }
    },
    problemText(problem: MeasureProblem): string {
      const reason = this.$t(`tools.measure.problem.${problem.kind}`)
      const where = this.libraries.length > 1 ? `${problem.library} · ` : ''
      return problem.kind === 'failed' && problem.detail
        ? `${where}${reason}: ${problem.detail}`
        : `${where}${reason}`
    },
  },
}
</script>

<style scoped>
.measure {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

/* The choices side by side where there is room, else below each other. */
.measure__options {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 360px), 1fr));
  align-items: start;
  gap: 16px 40px;
}

/* In line with the labels, past the tick boxes. */
.measure__hint {
  max-width: 70ch;
  padding-inline-start: 28px;
}

.measure__library {
  padding: 18px 20px;
}

.measure__library + .measure__library {
  border-top: 1px solid var(--beacon-hairline);
}

.measure__library-head {
  display: flex;
  align-items: baseline;
  gap: 12px;
  margin-bottom: 12px;
}

.measure__library-name {
  font-size: 1.05rem;
  font-weight: 600;
}

.measure__read-only {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 12px;
  color: rgb(var(--v-theme-warning));
}

/* Side by side where there is room, stacked on a narrow window. */
.measure__meters {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 16px 32px;
}

.measure__meter {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.measure__meter-label {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}

.measure__meter-name {
  font-weight: 600;
}

.measure__meter-share {
  font-variant-numeric: tabular-nums;
}

.measure__kinds {
  display: flex;
  flex-wrap: wrap;
  gap: 0 24px;
}

.measure__problem-list {
  list-style: none;
  margin-top: 8px;
  /* Up to 500 rows: the list scrolls rather than the page. */
  max-height: 480px;
  overflow-y: auto;
}

.measure__problem {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 10px 20px;
}

.measure__problem + .measure__problem {
  border-top: 1px solid var(--beacon-hairline);
}

.measure__problem-path {
  overflow-wrap: anywhere;
}

.measure__more {
  margin-top: 8px;
}
</style>
