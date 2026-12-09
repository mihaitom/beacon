<template>
  <v-dialog
    :model-value="modelValue"
    max-width="960"
    :fullscreen="compact"
    scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card :class="{ 'beacon-dialog': !compact }">
      <v-card-title class="log-title">
        <span>{{ $t('settings.diagnosticsLog') }}</span>
        <!-- The one moving thing in the dialog: it says new lines are
           - still arriving, which is the reason to keep it open. -->
        <span v-if="following" class="log-live text-body-small" role="status">
          <span class="log-live__dot" />
          {{ $t('settings.logLive') }}
        </span>
      </v-card-title>

      <!-- Outside the scrolling body on purpose: the view opens at the end
         - of the log, and controls above the lines would scroll away with
         - the first of them. -->
      <div class="log-toolbar">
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

      <div class="log-filters">
        <v-menu v-if="sources.length > 1" location="bottom start">
          <template #activator="{ props: activator }">
            <v-btn
              v-bind="activator"
              class="log-chip"
              variant="tonal"
              rounded="pill"
              size="small"
              prepend-icon="mdi-file-document-outline"
              append-icon="mdi-menu-down"
            >
              {{ sourceTitle(source) }}
            </v-btn>
          </template>
          <v-list density="compact">
            <v-list-item
              v-for="option in sources"
              :key="option.id"
              :active="option.id === source"
              :title="sourceTitle(option.id)"
              :subtitle="megabytes(option.size)"
              @click="source = option.id"
            />
          </v-list>
        </v-menu>

        <v-btn
          class="log-chip"
          :class="{ 'log-chip--on': problems }"
          variant="tonal"
          rounded="pill"
          size="small"
          :prepend-icon="problems ? 'mdi-check' : 'mdi-alert-outline'"
          :aria-pressed="problems"
          @click="problems = !problems"
        >
          {{ $t('settings.logFilterProblems', { count: problemCount }) }}
        </v-btn>

        <v-menu :close-on-content-click="false" location="bottom start">
          <template #activator="{ props: activator }">
            <v-btn
              v-bind="activator"
              class="log-chip"
              :class="{ 'log-chip--on': categories.length > 0 }"
              variant="tonal"
              rounded="pill"
              size="small"
              prepend-icon="mdi-shape-outline"
              append-icon="mdi-menu-down"
            >
              {{ categoriesLabel }}
            </v-btn>
          </template>
          <v-list density="compact" class="log-categories">
            <v-list-item :disabled="!categories.length" @click="categories = []">
              <v-list-item-title>{{ $t('settings.logCategoriesAll') }}</v-list-item-title>
            </v-list-item>
            <v-divider />
            <v-list-item
              v-for="category in categoryOptions"
              :key="category.name"
              @click="toggleCategory(category.name)"
            >
              <template #prepend>
                <v-checkbox-btn
                  :model-value="categories.includes(category.name)"
                  color="primary"
                  density="compact"
                  tabindex="-1"
                />
              </template>
              <v-list-item-title class="log-categories__name">{{
                category.name
              }}</v-list-item-title>
              <template #append>
                <span class="log-categories__count text-body-small">{{ category.count }}</span>
              </template>
            </v-list-item>
          </v-list>
        </v-menu>

        <DiagnosticsLogRange v-model="range" :first="first" :last="last" :compact="compact" />

        <v-btn
          v-if="filtered"
          variant="text"
          size="small"
          rounded="pill"
          class="log-chip"
          @click="resetFilters"
        >
          {{ $t('settings.logResetFilters') }}
        </v-btn>
      </div>

      <!-- Unlike the summary, the log names addresses, speakers and
         - accounts: said before it is shared, not after. -->
      <p class="log-warning text-body-small">
        <v-icon icon="mdi-eye-outline" size="16" />
        {{ $t('settings.logHint') }}
      </p>

      <v-card-text ref="body" class="log-body" @scroll.passive="onScroll">
        <p v-if="failed" class="log-state text-body-medium">{{ $t('settings.logLoadFailed') }}</p>
        <p v-else-if="loaded && entries.length === 0" class="log-state text-body-medium">
          {{ $t(filtered ? 'settings.logNoMatch' : 'settings.logEmpty') }}
        </p>
        <template v-else>
          <p v-if="truncated" class="log-state text-body-small">
            {{ $t('settings.logTruncated', { shown: entries.length, matched }) }}
          </p>
          <!-- Virtualised: a filter can let thousands of entries through,
             - and each one is several elements. Rows measure their own
             - height, so a traceback can be as long as it is. -->
          <div ref="lines" class="log-lines" role="log">
            <v-virtual-scroll ref="list" :items="rows" item-key="key" :item-height="21" renderless>
              <template #default="{ item, itemRef }">
                <div v-if="item.kind === 'day'" :ref="itemRef" class="log-mark">
                  {{ item.label }}
                </div>
                <div
                  v-else-if="item.kind === 'restart'"
                  :ref="itemRef"
                  class="log-mark log-mark--restart"
                >
                  <v-icon icon="mdi-restart" size="14" />
                  {{ $t('settings.logRestart', { time: item.label }) }}
                </div>
                <div
                  v-else
                  :ref="itemRef"
                  class="log-entry"
                  :class="`log-entry--${levelClass(item.entry.level)}`"
                >
                  <span class="log-entry__time">{{ item.entry.t.slice(11) }}</span>
                  <span class="log-entry__level">{{ item.entry.level }}</span>
                  <span class="log-entry__source">{{ item.entry.source }}</span>
                  <span class="log-entry__message">{{ item.entry.message }}</span>
                  <pre v-if="item.entry.more.length" class="log-entry__more">{{
                    item.entry.more.join('\n')
                  }}</pre>
                </div>
              </template>
            </v-virtual-scroll>
          </div>
        </template>

        <!-- Following the log only while at its end: someone reading
           - further up is not pulled away from it. -->
        <div v-if="unseen > 0" class="log-unseen">
          <v-btn
            color="primary"
            variant="flat"
            rounded="pill"
            size="small"
            prepend-icon="mdi-arrow-down"
            @click="scrollToEnd"
          >
            {{ $t('settings.logUnseen', { count: unseen }, unseen) }}
          </v-btn>
        </div>
      </v-card-text>

      <v-card-actions>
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
          {{ $t('settings.logDownload', { size: megabytes(size) }) }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { saveBlob } from '@/services/download'
import {
  getLog,
  getLogFile,
  getLogSince,
  type LogEntry,
  type LogFilters,
  type LogSource,
  type LogView,
} from '@/services/connect/diagnostics'
import DiagnosticsLogRange, { type LogRange } from './DiagnosticsLogRange.vue'

type Row =
  | { kind: 'day'; key: string; label: string }
  | { kind: 'restart'; key: string; label: string }
  | { kind: 'entry'; key: string; entry: LogEntry }

/** How often a following view asks for new lines. */
const FOLLOW_MS = 2000
/** Typing waits this long before the log is asked again. */
const SEARCH_DEBOUNCE_MS = 300
/** A followed view keeps at most this many entries, dropping the oldest. */
const MAX_ENTRIES = 5000
/** Close enough to the end to count as reading it. */
const AT_END_PX = 48

function megabytes(bytes: number): string {
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/**
 * connect's log for a bug report, and in the desktop app the window's own
 * of this start and the one before: filtered in connect, over the whole
 * file (connect/core/log_reader.py), and followed while the dialog is open.
 * connect hands it only to an administrator of the media server or to the
 * machine it runs on; the settings offer it to the same.
 */
export default {
  name: 'DiagnosticsLogDialog',
  components: { DiagnosticsLogRange },
  props: {
    modelValue: { type: Boolean, default: false },
    /** Rendered inside the phone shell: fullscreen. */
    compact: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      source: 'connect' as LogSource,
      sources: [] as LogView['sources'],
      entries: [] as LogEntry[],
      matched: 0,
      truncated: false,
      categoryCounts: {} as Record<string, number>,
      problemCount: 0,
      first: '',
      last: '',
      size: 0,
      cursor: null as string | null,

      query: '' as string | null,
      problems: false,
      categories: [] as string[],
      range: { start: '', end: '' } as LogRange,

      loaded: false,
      loading: false,
      failed: false,
      downloading: false,
      atEnd: true,
      unseen: 0,
      /** Bumped by every load, so an answer that arrives after a newer
       * question was asked is dropped. */
      generation: 0,
      timer: null as ReturnType<typeof setInterval> | null,
      searchTimer: null as ReturnType<typeof setTimeout> | null,
      polling: false,
      resizeObserver: null as ResizeObserver | null,
      heldLines: null as Element | null,
    }
  },
  computed: {
    filters(): LogFilters {
      return {
        start: this.range.start,
        end: this.range.end,
        problems: this.problems,
        categories: this.categories,
        query: this.query ?? '',
      }
    },
    filtered(): boolean {
      return !!(
        this.problems ||
        this.categories.length ||
        this.range.start ||
        this.range.end ||
        (this.query ?? '').trim()
      )
    },
    following(): boolean {
      return this.modelValue && this.cursor !== null && !this.failed
    },
    categoryOptions(): { name: string; count: number }[] {
      // A picked category stays in the list even when the other filters
      // leave nothing of it, or it could not be unpicked.
      const names = new Set([...Object.keys(this.categoryCounts), ...this.categories])
      return [...names]
        .sort((a, b) => a.localeCompare(b))
        .map((name) => ({ name, count: this.categoryCounts[name] ?? 0 }))
    },
    categoriesLabel(): string {
      if (!this.categories.length) return this.$t('settings.logCategories')
      if (this.categories.length === 1) return this.categories[0] ?? ''
      return this.$t('settings.logCategoriesSome', { count: this.categories.length })
    },
    rows(): Row[] {
      const dateFormat = new Intl.DateTimeFormat(this.$i18n.locale, {
        weekday: 'long',
        day: 'numeric',
        month: 'long',
      })
      const rows: Row[] = []
      let day = ''
      for (const entry of this.entries) {
        const date = entry.t.slice(0, 10)
        // A new day gets a line of its own: the time column only carries
        // the time, and a log spans days.
        if (date && date !== day) {
          rows.push({
            kind: 'day',
            key: `day:${entry.key}`,
            label: dateFormat.format(new Date(`${date}T00:00:00`)),
          })
          day = date
        }
        if (entry.restart) {
          rows.push({ kind: 'restart', key: entry.key, label: entry.t.slice(11) })
        } else {
          rows.push({ kind: 'entry', key: entry.key, entry })
        }
      }
      return rows
    },
  },
  watch: {
    modelValue: {
      immediate: true,
      handler(open: boolean) {
        if (open) {
          void this.load()
          this.startFollowing()
        } else {
          this.stopFollowing()
        }
      },
    },
    source() {
      void this.load()
    },
    problems() {
      void this.load()
    },
    categories() {
      void this.load()
    },
    range() {
      void this.load()
    },
    query() {
      if (this.searchTimer) clearTimeout(this.searchTimer)
      this.searchTimer = setTimeout(() => void this.load(), SEARCH_DEBOUNCE_MS)
    },
  },
  beforeUnmount() {
    this.resizeObserver?.disconnect()
    this.stopFollowing()
    if (this.searchTimer) clearTimeout(this.searchTimer)
  },
  methods: {
    megabytes,
    sourceTitle(source: LogSource): string {
      return {
        connect: this.$t('settings.logSourceConnect'),
        app: this.$t('settings.logSourceApp'),
        'app-previous': this.$t('settings.logSourceAppPrevious'),
      }[source]
    },
    levelClass(level: string): string {
      if (level === 'ERROR' || level === 'CRITICAL') return 'error'
      if (level === 'WARNING') return 'warning'
      if (level === 'DEBUG' || level === 'TRACE') return 'quiet'
      return 'plain'
    },
    toggleCategory(name: string) {
      this.categories = this.categories.includes(name)
        ? this.categories.filter((c) => c !== name)
        : [...this.categories, name]
    },
    resetFilters() {
      this.query = ''
      this.problems = false
      this.categories = []
      this.range = { start: '', end: '' }
    },
    async load() {
      const generation = ++this.generation
      this.loading = true
      this.failed = false
      try {
        const view = await getLog(this.source, this.filters)
        if (generation !== this.generation) return
        this.entries = view.entries
        this.matched = view.matched
        this.truncated = view.truncated
        this.categoryCounts = view.categories
        this.problemCount = view.problems
        this.first = view.first
        this.last = view.last
        this.size = view.size
        this.cursor = view.cursor
        this.sources = view.sources
        this.loaded = true
        await this.scrollToEnd()
      } catch (error) {
        if (generation !== this.generation) return
        this.failed = true
        console.error('[diagnostics] Failed to load the log:', error)
      } finally {
        if (generation === this.generation) this.loading = false
      }
    },
    /** One step of following: what was written since the last answer. */
    async follow() {
      if (!this.cursor || this.loading || this.polling || document.hidden) return
      const generation = this.generation
      this.polling = true
      try {
        const update = await getLogSince(this.source, this.filters, this.cursor)
        if (generation !== this.generation) return
        if (update.reset) {
          void this.load()
          return
        }
        const kept = this.entries.filter((e) => !(e.live && e.pos >= update.from_pos))
        const added = kept.length + update.entries.length - this.entries.length
        this.entries = [...kept, ...update.entries].slice(-MAX_ENTRIES)
        this.matched += Math.max(0, added)
        for (const [name, count] of Object.entries(update.categories)) {
          this.categoryCounts[name] = (this.categoryCounts[name] ?? 0) + count
        }
        this.problemCount += update.problems
        this.cursor = update.cursor
        this.size = update.size
        if (added <= 0) return
        if (this.atEnd) await this.scrollToEnd()
        else this.unseen += added
      } catch (error) {
        // The next step tries again; a connect that went away shows up
        // when the view is loaded anew.
        console.warn('[diagnostics] Failed to follow the log:', error)
      } finally {
        this.polling = false
      }
    },
    startFollowing() {
      this.stopFollowing()
      this.timer = setInterval(() => void this.follow(), FOLLOW_MS)
    },
    stopFollowing() {
      if (this.timer) clearInterval(this.timer)
      this.timer = null
    },
    bodyElement(): HTMLElement | undefined {
      return (this.$refs.body as { $el?: HTMLElement } | undefined)?.$el
    },
    onScroll() {
      const body = this.bodyElement()
      if (!body) return
      this.atEnd = body.scrollHeight - body.scrollTop - body.clientHeight < AT_END_PX
      if (this.atEnd) this.unseen = 0
    },
    /** The end is what matters: the problem just happened. */
    async scrollToEnd() {
      this.unseen = 0
      this.atEnd = true
      await this.$nextTick()
      this.holdEnd()
      const list = this.$refs.list as { scrollToIndex?: (index: number) => void } | undefined
      list?.scrollToIndex?.(this.rows.length - 1)
      this.pinEnd()
    },
    pinEnd() {
      const body = this.bodyElement()
      if (body && this.atEnd) body.scrollTop = body.scrollHeight
    },
    /**
     * Rows have only an estimated height until drawn, so drawing the last
     * ones moves the end after it was scrolled to - and so does a traceback
     * arriving onto the last entry. While the reader is at the end, every
     * change in the lines' height takes the view along. Scrolling up is a
     * scroll event and lets go (onScroll); growing is not, and keeps hold.
     */
    holdEnd() {
      const lines = this.$refs.lines as Element | undefined
      if (!lines || lines === this.heldLines || typeof ResizeObserver === 'undefined') return
      this.resizeObserver ??= new ResizeObserver(() => this.pinEnd())
      if (this.heldLines) this.resizeObserver.unobserve(this.heldLines)
      this.resizeObserver.observe(lines)
      this.heldLines = lines
    },
    async download() {
      this.downloading = true
      try {
        const stamp = new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-')
        const prefix = this.source === 'connect' ? 'beacon' : `beacon-${this.source}`
        saveBlob(await getLogFile(this.source), `${prefix}-${stamp}.log`)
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
.log-title {
  display: flex;
  align-items: center;
  gap: 12px;
}

.log-live {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* Amber as a signal, which is what the styleguide keeps it for: something
 * is happening right now. */
.log-live__dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: rgb(var(--v-theme-primary));
  animation: log-live-pulse 2s ease-in-out infinite;
}

@keyframes log-live-pulse {
  0%,
  100% {
    box-shadow: 0 0 0 0 rgba(var(--v-theme-primary), 0.5);
  }
  50% {
    box-shadow: 0 0 0 5px rgba(var(--v-theme-primary), 0);
  }
}

@media (prefers-reduced-motion: reduce) {
  .log-live__dot {
    animation: none;
  }
}

.log-toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 24px 10px;
}

.log-toolbar__search {
  flex: 1 1 auto;
}

/* The type floor: a field that takes focus stays at 16px, or a phone zooms
 * the page in (docs/styleguide.md, "The one type floor"). */
.log-toolbar__search :deep(input) {
  font-size: 16px;
}

.log-filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 0 24px 12px;
}

/* The chips sit in this component and in DiagnosticsLogRange. */
.log-filters :deep(.log-chip) {
  text-transform: none;
  letter-spacing: 0;
}

.log-filters :deep(.log-chip .v-btn__prepend) {
  margin-inline-end: 6px;
}

/* A filter that is on looks it, in the accent: at a glance, the list is
 * narrowed. */
.log-filters :deep(.log-chip--on) {
  color: rgb(var(--v-theme-primary));
}

.log-categories {
  max-height: 360px;
  overflow-y: auto;
}

.log-categories__name {
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.8125rem;
}

.log-categories__count {
  margin-left: 16px;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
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

/* Positioned so it is the offsetParent of what is inside: the virtual list
 * places itself by offsetTop, which otherwise counts from the card, and
 * then draws a window shifted by everything above the list. */
.log-body {
  position: relative;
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

/* The marks are set in the body's own face: they are about the log, not
 * lines of it. */
.log-mark {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 14px 0 4px 12px;
  font-family: Inter, sans-serif;
  font-size: 0.75rem;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* A restart is drawn across the log: everything above it belonged to the
 * connect before, which is often the answer to "why did it stop". */
.log-mark--restart {
  margin-bottom: 4px;
  padding: 10px 0 6px 10px;
  border-bottom: 1px dashed rgba(var(--v-theme-primary), 0.5);
  color: rgb(var(--v-theme-primary));
}

.log-unseen {
  position: sticky;
  bottom: 4px;
  display: flex;
  justify-content: center;
  pointer-events: none;
}

.log-unseen .v-btn {
  pointer-events: auto;
}

@media (max-width: 600px) {
  .log-toolbar,
  .log-filters {
    padding-left: 16px;
    padding-right: 16px;
  }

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
