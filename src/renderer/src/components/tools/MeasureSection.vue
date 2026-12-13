<template>
  <section class="measure">
    <h2 class="section-title">{{ $t('tools.measure.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis measure__intro">
      {{ $t('tools.measure.intro') }}
    </p>

    <!-- The run going, or the form for the next one: one at a time. -->
    <div v-if="status?.running" class="beacon-panel measure__run">
      <h3 class="eyebrow-label panel-title">
        {{ $t(status.paused ? 'tools.measure.paused' : 'tools.measure.running') }}
      </h3>
      <v-progress-linear
        :model-value="progress"
        :indeterminate="!status.albums"
        color="primary"
        height="6"
        rounded
      />
      <p class="text-body-medium measure__progress">
        {{
          status.albums
            ? $t('tools.measure.albumOf', {
                done: number(status.albumsDone),
                total: number(status.albums),
              })
            : $t('tools.measure.finding')
        }}
      </p>
      <p class="text-body-small text-medium-emphasis">{{ counts }}</p>
      <div class="measure__actions">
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
      </div>
    </div>

    <div v-else class="beacon-panel measure__form">
      <h3 class="eyebrow-label panel-title">{{ $t('tools.measure.newRun') }}</h3>
      <p v-if="lastRun" class="text-body-small text-medium-emphasis measure__last">
        {{ lastRun }}
      </p>
      <p v-if="status?.error" class="text-body-small text-error">
        {{ $t('tools.measure.error', { error: status.error }) }}
      </p>
      <div class="measure__kinds">
        <v-checkbox
          v-model="request.loudness"
          :label="$t('tools.measure.loudness')"
          density="compact"
          hide-details
        />
        <v-checkbox
          v-model="request.tempo"
          :label="$t('tools.measure.tempo')"
          density="compact"
          hide-details
        />
      </div>
      <choice-tiles
        v-model="scope"
        :options="scopes"
        :label="$t('tools.measure.scope')"
        class="measure__scope"
      />
      <v-switch
        v-model="request.hardlinks"
        :label="$t('tools.measure.hardlinks')"
        :hint="$t('tools.measure.hardlinksHint')"
        persistent-hint
        color="primary"
        density="compact"
        inset
      />
      <div class="measure__actions">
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
        <span v-if="nothingToWrite" class="text-body-small text-medium-emphasis">
          {{ nothingToWrite }}
        </span>
      </div>
    </div>

    <!-- What the libraries hold and what the last run left alone: beside the
     - controls when the page has room for both (ToolsView.vue). -->
    <Teleport :to="outputTo || 'body'" :disabled="!outputTo" defer>
      <div class="measure__output">
        <h3 v-if="outputTo" class="eyebrow-label panel-title">{{ $t('tools.measure.title') }}</h3>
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
      </div>
    </Teleport>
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
  components: { ChoiceTiles },
  props: {
    /** Where the libraries and the problems go; left out, they stay here. */
    outputTo: { type: String, default: null },
  },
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
.measure__intro {
  max-width: 70ch;
  margin-bottom: 16px;
}

.measure__libraries,
.measure__run,
.measure__form {
  margin-bottom: 16px;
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

.measure__progress {
  margin-top: 12px;
  font-variant-numeric: tabular-nums;
}

.measure__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin-top: 16px;
}

.measure__last {
  margin-bottom: 8px;
}

.measure__kinds {
  display: flex;
  flex-wrap: wrap;
  gap: 0 24px;
  margin-bottom: 12px;
}

.measure__scope {
  margin-bottom: 16px;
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
