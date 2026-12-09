<template>
  <v-dialog
    :model-value="modelValue"
    max-width="920"
    :fullscreen="compact"
    scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card :class="{ 'beacon-dialog': !compact }">
      <v-card-title>{{ $t('settings.diagnosticsLog') }}</v-card-title>

      <!-- Outside the scrolling body on purpose: the view opens at the end
         - of the log, and controls above the lines would scroll away with
         - the first of them. -->
      <div class="log-toolbar">
        <SegmentedControl
          v-model="filter"
          :options="filterOptions"
          :label="$t('settings.diagnosticsLog')"
          dense
        />
        <v-text-field
          v-model="query"
          :placeholder="$t('settings.logSearch')"
          prepend-inner-icon="mdi-magnify"
          variant="solo-filled"
          density="compact"
          flat
          hide-details
          clearable
          class="log-toolbar__search"
        />
        <v-btn
          icon="mdi-refresh"
          variant="text"
          density="comfortable"
          :loading="loading"
          :aria-label="$t('settings.logRefresh')"
          :title="$t('settings.logRefresh')"
          @click="load"
        />
      </div>
      <!-- Unlike the summary, the log names addresses, speakers and
         - accounts: said before it is shared, not after. -->
      <p class="log-warning text-body-small">
        <v-icon icon="mdi-eye-outline" size="16" />
        {{ $t('settings.logHint') }}
      </p>

      <v-card-text ref="body" class="log-body">
        <p v-if="failed" class="log-state text-body-medium">{{ $t('settings.logLoadFailed') }}</p>
        <p v-else-if="loaded && entries.length === 0" class="log-state text-body-medium">
          {{ $t('settings.logEmpty') }}
        </p>
        <p v-else-if="loaded && shown.length === 0" class="log-state text-body-medium">
          {{ $t('settings.logNoMatch') }}
        </p>
        <template v-else>
          <p v-if="truncated && filter === 'all' && !query" class="log-state text-body-small">
            {{ $t('settings.logTruncated') }}
          </p>
          <div class="log-lines" role="log">
            <template v-for="row in shown" :key="row.index">
              <!-- A new day gets a line of its own: the time column only
                 - carries the time, and a log spans days. -->
              <div v-if="row.newDay" class="log-day">{{ row.entry.date }}</div>
              <div class="log-entry" :class="`log-entry--${levelClass(row.entry.level)}`">
                <span class="log-entry__time">{{ row.entry.time }}</span>
                <span class="log-entry__level">{{ row.entry.level }}</span>
                <span class="log-entry__source">{{ row.entry.source }}</span>
                <span class="log-entry__message">{{ row.entry.message }}</span>
                <pre v-if="row.entry.more.length" class="log-entry__more">{{
                  row.entry.more.join('\n')
                }}</pre>
              </div>
            </template>
          </div>
        </template>
      </v-card-text>

      <v-card-actions class="log-actions">
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.close') }}
        </v-btn>
        <v-btn
          variant="text"
          color="primary"
          :loading="downloading"
          :disabled="size === 0"
          @click="download"
        >
          {{ $t('settings.logDownload', { size: sizeLabel }) }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import SegmentedControl from '@/components/SegmentedControl.vue'
import { saveBlob } from '@/services/download'
import { getLog, getLogFile } from '@/services/connect/diagnostics'
import { isProblem, matches, parseLog, type LogEntry } from '@/services/logLines'

type Filter = 'all' | 'problems'

interface Row {
  index: number
  entry: LogEntry
  newDay: boolean
}

function megabytes(bytes: number): string {
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/**
 * connect's log, for a bug report: the end of it to read, with the warnings
 * and errors a click away, and the whole file to download. connect hands it
 * only to an administrator of the media server or to the machine it runs
 * on (connect/routes/diagnostics.py); the settings offer it to the same.
 */
export default {
  name: 'DiagnosticsLogDialog',
  components: { SegmentedControl },
  props: {
    modelValue: { type: Boolean, default: false },
    /** Rendered inside the phone shell: fullscreen. */
    compact: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      entries: [] as LogEntry[],
      truncated: false,
      size: 0,
      loaded: false,
      loading: false,
      failed: false,
      downloading: false,
      filter: 'all' as Filter,
      query: '' as string | null,
    }
  },
  computed: {
    problemCount(): number {
      return this.entries.filter(isProblem).length
    },
    filterOptions(): { value: Filter; title: string }[] {
      return [
        { value: 'all', title: this.$t('settings.logFilterAll') },
        {
          value: 'problems',
          title: this.$t('settings.logFilterProblems', { count: this.problemCount }),
        },
      ]
    },
    shown(): Row[] {
      const query = this.query ?? ''
      const rows: Row[] = []
      let day = ''
      this.entries.forEach((entry, index) => {
        if (this.filter === 'problems' && !isProblem(entry)) return
        if (!matches(entry, query)) return
        rows.push({ index, entry, newDay: !!entry.date && entry.date !== day })
        if (entry.date) day = entry.date
      })
      return rows
    },
    sizeLabel(): string {
      return megabytes(this.size)
    },
  },
  watch: {
    modelValue: {
      immediate: true,
      handler(open: boolean) {
        if (open) void this.load()
      },
    },
    filter() {
      void this.scrollToEnd()
    },
  },
  methods: {
    levelClass(level: string): string {
      if (level === 'ERROR' || level === 'CRITICAL') return 'error'
      if (level === 'WARNING') return 'warning'
      if (level === 'DEBUG' || level === 'TRACE') return 'quiet'
      return 'plain'
    },
    async load() {
      this.loading = true
      this.failed = false
      try {
        const log = await getLog()
        this.entries = parseLog(log.lines)
        this.truncated = log.truncated
        this.size = log.size
        this.loaded = true
        await this.scrollToEnd()
      } catch (error) {
        this.failed = true
        console.error('[diagnostics] Failed to load the log:', error)
      } finally {
        this.loading = false
      }
    },
    /** The end is what matters: the problem just happened. */
    async scrollToEnd() {
      await this.$nextTick()
      const body = (this.$refs.body as { $el?: HTMLElement } | undefined)?.$el
      if (body) body.scrollTop = body.scrollHeight
    },
    async download() {
      this.downloading = true
      try {
        const stamp = new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-')
        saveBlob(await getLogFile(), `beacon-${stamp}.log`)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.diagnosticsLog'),
          message: this.$t('settings.logDownloadFailed'),
        })
        console.error('[diagnostics] Failed to download the log:', error)
      } finally {
        this.downloading = false
      }
    },
  },
}
</script>

<style scoped>
.log-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  padding: 0 24px 12px;
}

/* One line per option: "Warnings and errors (12)" wrapped into two reads
 * as two options. */
.log-toolbar :deep(.segmented__option) {
  white-space: nowrap;
}

.log-toolbar__search {
  flex: 1 1 220px;
}

/* The type floor: a field that takes focus stays at 16px, or a phone zooms
 * the page in (docs/styleguide.md, "The one type floor"). */
.log-toolbar__search :deep(input) {
  font-size: 16px;
}

/* Close and download side by side if they fit, stacked if not: a footer
 * that refuses to wrap widens a fullscreen dialog past the phone's edge. */
.log-actions {
  flex-wrap: wrap;
}

.log-warning {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin: 0;
  padding: 10px 24px;
  border-top: 1px solid var(--beacon-hairline);
  border-bottom: 1px solid var(--beacon-hairline);
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-warning .v-icon {
  margin-top: 1px;
  color: rgb(var(--v-theme-warning));
}

.log-body {
  padding-top: 8px;
}

.log-state {
  margin: 12px 0;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* A log is read by its columns, so they are columns: time, level, source,
 * then the message taking what is left. Monospaced, and not wrapped inside
 * a column, so the eye can run down any of them. */
.log-lines {
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.75rem;
  line-height: 1.6;
  /* v-card-text tracks its text out, which makes a column of 8ch too
   * narrow for eight characters. */
  letter-spacing: 0;
}

.log-entry {
  display: grid;
  grid-template-columns: 8ch 8ch 11ch minmax(0, 1fr);
  column-gap: 1.5ch;
  padding: 1px 8px 1px 10px;
  border-left: 2px solid transparent;
  user-select: text;
}

.log-entry__time,
.log-entry__level {
  white-space: nowrap;
}

.log-entry__time,
.log-entry__source {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-entry__source {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.log-entry__message {
  overflow-wrap: anywhere;
}

/* Only what went wrong is coloured, and at the edge the eye scans: a page of
 * amber and red would say nothing. */
.log-entry--warning {
  border-left-color: rgb(var(--v-theme-warning));
  background: rgba(var(--v-theme-warning), 0.06);
}

.log-entry--warning .log-entry__level {
  color: rgb(var(--v-theme-warning));
}

.log-entry--error {
  border-left-color: rgb(var(--v-theme-error));
  background: rgba(var(--v-theme-error), 0.08);
}

.log-entry--error .log-entry__level {
  color: rgb(var(--v-theme-error));
}

.log-entry--quiet {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* A traceback runs under the message, across the full width: it is read
 * line by line and must not wrap. */
.log-entry__more {
  grid-column: 1 / -1;
  margin: 2px 0 4px;
  font: inherit;
  white-space: pre;
  overflow-x: auto;
}

.log-day {
  margin: 12px 0 4px;
  padding-left: 12px;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

@media (max-width: 600px) {
  /* A phone keeps time, level and message; the source goes, since the
   * message usually names its part in brackets anyway. */
  .log-entry {
    grid-template-columns: 8ch 7ch minmax(0, 1fr);
  }

  .log-entry__source {
    display: none;
  }
}
</style>
