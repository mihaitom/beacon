<template>
  <v-dialog
    :model-value="modelValue"
    max-width="1040"
    :fullscreen="compact"
    scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card class="log-card" :class="{ 'beacon-dialog log-card--sheet': !compact }">
      <div class="log-head">
        <h2 class="log-head__title">{{ $t('settings.diagnosticsLog') }}</h2>
        <!-- Lines are still arriving: the reason to keep it open. -->
        <span v-if="following" class="log-live" role="status">
          <span class="log-live__dot" />
          {{ $t('settings.logLive') }}
        </span>
        <v-spacer />
        <template v-if="sources.length > 1">
          <SegmentedControl
            v-if="!compact"
            v-model="source"
            :options="sourceOptions"
            :label="$t('settings.logSourceLabel')"
            dense
          />
          <v-menu v-else location="bottom end">
            <template #activator="{ props: activator }">
              <v-btn
                v-bind="activator"
                class="log-chip"
                variant="tonal"
                rounded="pill"
                size="small"
                append-icon="mdi-menu-down"
              >
                {{ sourceTitle(source) }}
              </v-btn>
            </template>
            <v-list density="compact">
              <v-list-item
                v-for="option in sourceOptions"
                :key="option.value"
                :active="option.value === source"
                :title="option.title"
                @click="source = option.value as LogSource"
              />
            </v-list>
          </v-menu>
        </template>
      </div>

      <!-- The memorable part on purpose: where the problems are shows here
         - before a line of them is read, and a span is picked by dragging
         - across it. -->
      <DiagnosticsLogTimeline
        v-if="histogram.length"
        v-model="range"
        :histogram="histogram"
        :first="first"
        :last="last"
        :restarts="restarts"
      />

      <!-- Outside the scrolling lines on purpose: the view opens at their
         - end, and controls above them would scroll away. -->
      <div class="log-filters">
        <template v-if="compact">
          <SegmentedControl
            :model-value="problems ? 'problems' : 'all'"
            :options="levelOptions"
            :label="$t('settings.logLevelFilter')"
            dense
            @update:model-value="problems = $event === 'problems'"
          />
          <DiagnosticsLogRange v-model="range" :first="first" :last="last" compact />
          <v-menu :close-on-content-click="false" location="bottom start">
            <template #activator="{ props: activator }">
              <v-btn
                v-bind="activator"
                class="log-chip"
                :class="{ 'log-chip--on': categories.length > 0 }"
                variant="tonal"
                rounded="pill"
                size="small"
                append-icon="mdi-menu-down"
              >
                {{ categoriesLabel }}
              </v-btn>
            </template>
            <v-card class="log-areas-sheet">
              <DiagnosticsLogFacet
                v-for="category in categoryOptions"
                :key="category.name"
                :on="categories.includes(category.name)"
                :count="category.count"
                :share="category.share"
                class="log-area"
                @click="toggleCategory(category.name)"
              >
                {{ category.name }}
              </DiagnosticsLogFacet>
            </v-card>
          </v-menu>
        </template>
        <v-text-field
          v-model="query"
          :placeholder="$t('settings.logSearch')"
          prepend-inner-icon="mdi-magnify"
          variant="solo-filled"
          density="compact"
          flat
          hide-details
          clearable
          class="log-filters__search"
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

      <div class="log-main">
        <!-- Everything that narrows the list at once, without opening a
           - menu - and the areas as a picture of where the lines come
           - from. A phone has no room beside the lines: menus above. -->
        <aside v-if="!compact" class="log-rail">
          <!-- Titled as the help's contents are: the same rail, read the
             - same way. -->
          <h3 class="eyebrow-label panel-title log-rail__title">
            {{ $t('settings.logLevelFilter') }}
          </h3>
          <div role="radiogroup" :aria-label="$t('settings.logLevelFilter')">
            <DiagnosticsLogFacet
              role="radio"
              :aria-checked="!problems"
              :on="!problems"
              @click="problems = false"
            >
              {{ $t('settings.logFilterAll') }}
            </DiagnosticsLogFacet>
            <DiagnosticsLogFacet
              role="radio"
              :aria-checked="problems"
              :on="problems"
              :count="problemCount"
              @click="problems = true"
            >
              <template #prepend>
                <span class="log-rail__problem-dot" />
              </template>
              {{ $t('settings.logLevelProblems') }}
            </DiagnosticsLogFacet>
          </div>
          <h3 class="eyebrow-label panel-title log-rail__title">
            {{ $t('settings.logRangeTitle') }}
          </h3>
          <DiagnosticsLogRange v-model="range" :first="first" :last="last" />
          <h3 class="eyebrow-label panel-title log-rail__title">
            {{ $t('settings.logAreasTitle') }}
          </h3>
          <DiagnosticsLogFacet :on="!categories.length" @click="categories = []">
            {{ $t('settings.logCategoriesAll') }}
          </DiagnosticsLogFacet>
          <DiagnosticsLogFacet
            v-for="category in categoryOptions"
            :key="category.name"
            :on="categories.includes(category.name)"
            :count="category.count"
            :share="category.share"
            role="checkbox"
            :aria-checked="categories.includes(category.name)"
            class="log-area"
            @click="toggleCategory(category.name)"
          >
            {{ category.name }}
          </DiagnosticsLogFacet>
          <v-btn
            v-if="filtered"
            variant="text"
            size="small"
            rounded="pill"
            class="log-rail__reset"
            @click="resetFilters"
          >
            {{ $t('settings.logResetFilters') }}
          </v-btn>
        </aside>

        <div ref="body" class="log-body" @scroll.passive="onScroll">
          <p v-if="failed" class="log-state">{{ $t('settings.logLoadFailed') }}</p>
          <div v-else-if="loaded && entries.length === 0" class="log-state">
            <p>{{ $t(filtered ? 'settings.logNoMatch' : 'settings.logEmpty') }}</p>
            <v-btn
              v-if="filtered"
              variant="tonal"
              rounded="pill"
              size="small"
              @click="resetFilters"
            >
              {{ $t('settings.logResetFilters') }}
            </v-btn>
          </div>
          <!-- Virtualised: a filter can let thousands of entries through,
             - and each one is several elements. Rows measure their own
             - height, so a traceback can be as long as it is. -->
          <div v-else ref="lines" class="log-lines" role="log">
            <v-virtual-scroll ref="list" :items="rows" item-key="key" :item-height="21" renderless>
              <template #default="{ item, itemRef }">
                <div v-if="item.kind === 'day'" :ref="itemRef" class="log-day">
                  {{ item.label }}
                </div>
                <div v-else-if="item.kind === 'restart'" :ref="itemRef" class="log-restart">
                  {{ $t('settings.logRestart', { time: item.label }) }}
                </div>
                <div
                  v-else
                  :ref="itemRef"
                  class="log-entry"
                  :class="`log-entry--${levelClass(item.entry.level)}`"
                >
                  <span class="log-entry__dot" :title="item.entry.level" />
                  <span class="log-entry__time">{{ item.entry.t.slice(11) }}</span>
                  <span class="log-entry__source">{{ item.entry.source }}</span>
                  <span class="log-entry__message">{{ item.entry.message }}</span>
                  <pre v-if="item.entry.more.length" class="log-entry__more">{{
                    item.entry.more.join('\n')
                  }}</pre>
                </div>
              </template>
            </v-virtual-scroll>
          </div>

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
        </div>
      </div>

      <div class="log-foot">
        <!-- Said where the log leaves this dialog, not above it. On from
           - the start: a log fetched for a bug report is usually posted in
           - public, and the view shows exactly what the download holds. -->
        <div class="log-foot__privacy">
          <v-switch
            v-model="anonymize"
            :label="$t('settings.logAnonymize')"
            color="primary"
            density="compact"
            hide-details
            class="log-foot__anonymize"
          />
          <p>{{ $t(privacyHint) }}</p>
        </div>
        <span v-if="loaded" class="log-foot__count">{{ countLabel }}</span>
        <div class="log-foot__actions">
          <v-btn variant="text" @click="$emit('update:modelValue', false)">
            {{ $t('common.close') }}
          </v-btn>
          <v-btn
            variant="text"
            color="primary"
            :loading="downloading"
            :disabled="size === 0 || (filtered && matched === 0)"
            @click="download"
          >
            {{ downloadLabel }}
          </v-btn>
        </div>
      </div>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { saveBlob } from '@/services/download'
import {
  getLog,
  getLogFile,
  getLogSince,
  getLogNames,
  getLogSources,
  type LogEntry,
  type LogFilters,
  type LogSource,
} from '@/services/connect/diagnostics'
import { markRaw } from 'vue'
import SegmentedControl from '@/components/SegmentedControl.vue'
import { LogAnonymizer } from '@/services/logAnonymizer'
import DiagnosticsLogFacet from './DiagnosticsLogFacet.vue'
import DiagnosticsLogRange, { type LogRange } from './DiagnosticsLogRange.vue'
import DiagnosticsLogTimeline from './DiagnosticsLogTimeline.vue'

type Row =
  | { kind: 'day'; key: string; label: string }
  | { kind: 'restart'; key: string; label: string }
  | { kind: 'entry'; key: string; entry: LogEntry }

/** How often a following view asks for new lines. */
const FOLLOW_MS = 2000
/** How often the names to replace are asked for again: a speaker can turn
 * up after the view was opened - right after connect started, before its
 * first scan is through. */
const NAMES_MS = 30_000
/** Typing waits this long before the log is asked again. */
const SEARCH_DEBOUNCE_MS = 300
/** A followed view keeps at most this many entries, dropping the oldest. */
const MAX_ENTRIES = 5000
/** Close enough to the end to count as reading it. */
const AT_END_PX = 48

/** Where a level is counted in a timeline bar: [rest, warnings, errors]. */
const TIMELINE_STACK: Record<string, 1 | 2> = { warning: 1, error: 2 }

function sameEntries(a: readonly LogEntry[], b: readonly LogEntry[]): boolean {
  return (
    a.length === b.length &&
    a.every((e, i) => e.key === b[i]?.key && e.more.length === b[i]?.more.length)
  )
}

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
  components: {
    DiagnosticsLogFacet,
    DiagnosticsLogRange,
    DiagnosticsLogTimeline,
    SegmentedControl,
  },
  props: {
    modelValue: { type: Boolean, default: false },
    /** Rendered inside the phone shell: fullscreen. */
    compact: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      source: 'connect' as LogSource,
      sources: ['connect'] as LogSource[],
      entries: [] as LogEntry[],
      matched: 0,
      truncated: false,
      categoryCounts: {} as Record<string, number>,
      problemCount: 0,
      first: '',
      last: '',
      histogram: [] as [number, number, number][],
      restarts: [] as string[],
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
      anonymize: true,
      // Raw: it keeps its stand-ins in a Map, which must not be tracked
      // from inside the rows it is applied in. Addresses only, until
      // connect has said which names it knows.
      anonymizer: markRaw(new LogAnonymizer()),
      namesFailed: false,
      /** Bumped when the anonymizer learned a name: it is raw, so the rows
       * would not notice by themselves. */
      namesVersion: 0,
      namesTimer: null as ReturnType<typeof setInterval> | null,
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
    categoryOptions(): { name: string; count: number; share: number }[] {
      // A picked category stays in the list even when the other filters
      // leave nothing of it, or it could not be unpicked.
      const names = new Set([...Object.keys(this.categoryCounts), ...this.categories])
      const highest = Math.max(1, ...Object.values(this.categoryCounts))
      return [...names]
        .sort((a, b) => a.localeCompare(b))
        .map((name) => {
          const count = this.categoryCounts[name] ?? 0
          return { name, count, share: count / highest }
        })
    },
    levelOptions(): { value: string; title: string }[] {
      return [
        { value: 'all', title: this.$t('settings.logFilterAll') },
        {
          value: 'problems',
          title: this.$t('settings.logFilterProblems', { count: this.problemCount }),
        },
      ]
    },
    sourceOptions(): { value: string; title: string }[] {
      return this.sources.map((value) => ({ value, title: this.sourceTitle(value) }))
    },
    /** Says what the switch did - and when connect could not say which
     * speakers and accounts it knows, that only addresses were replaced. */
    privacyHint(): string {
      if (!this.anonymize) return 'settings.logHint'
      return this.namesFailed ? 'settings.logHintAddressesOnly' : 'settings.logHintAnonymized'
    },
    /** The download is what the filters show, so it says that. */
    downloadLabel(): string {
      if (!this.filtered) return this.$t('settings.logDownload', { size: megabytes(this.size) })
      return this.$t(
        'settings.logDownloadFiltered',
        { count: this.matched.toLocaleString(this.$i18n.locale) },
        this.matched,
      )
    },
    countLabel(): string {
      const shown = this.entries.length.toLocaleString(this.$i18n.locale)
      if (!this.truncated)
        return this.$t('settings.logCount', { count: shown }, this.entries.length)
      return this.$t('settings.logCountTruncated', {
        shown,
        matched: this.matched.toLocaleString(this.$i18n.locale),
      })
    },
    categoriesLabel(): string {
      if (!this.categories.length) return this.$t('settings.logCategories')
      if (this.categories.length === 1) return this.categories[0] ?? ''
      return this.$t('settings.logCategoriesSome', { count: this.categories.length })
    },
    rows(): Row[] {
      void this.namesVersion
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
          rows.push({ kind: 'entry', key: entry.key, entry: this.shown(entry) })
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
          void this.loadSources()
          void this.loadNames()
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
        this.histogram = view.histogram
        this.restarts = view.restarts
        this.size = view.size
        this.cursor = view.cursor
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
    shown(entry: LogEntry): LogEntry {
      if (!this.anonymize) return entry
      const replace = (text: string) => this.anonymizer.apply(text)
      return { ...entry, message: replace(entry.message), more: entry.more.map(replace) }
    },
    async loadNames() {
      try {
        if (this.anonymizer.learn(await getLogNames())) this.namesVersion++
        this.namesFailed = false
      } catch (error) {
        // Addresses are still replaced, and the note says that is all.
        this.namesFailed = true
        console.warn('[diagnostics] Failed to get the names to replace:', error)
      }
    },
    async loadSources() {
      try {
        this.sources = await getLogSources()
      } catch (error) {
        // connect's log is still there to read.
        console.warn('[diagnostics] Failed to list the app logs:', error)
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
        // The last entry comes again on every step, in case a traceback was
        // written onto it. Set anew only when something did change: a new
        // list redraws every visible row, and every two seconds that reads
        // as flicker.
        if (!sameEntries(this.entries.slice(kept.length), update.entries)) {
          this.entries = [...kept, ...update.entries].slice(-MAX_ENTRIES)
        }
        this.matched += Math.max(0, added)
        for (const [name, count] of Object.entries(update.categories)) {
          this.categoryCounts[name] = (this.categoryCounts[name] ?? 0) + count
        }
        this.problemCount += update.problems
        this.extendTimeline(update.entries.slice(-Math.max(0, added)))
        this.cursor = update.cursor
        this.size = update.size
        if (added <= 0) return
        // At the end, the lines' resize observer takes the view along
        // (holdEnd); a jump to the last row here would be a second move.
        if (!this.atEnd) this.unseen += added
      } catch (error) {
        // The next step tries again; a connect that went away shows up
        // when the view is loaded anew.
        console.warn('[diagnostics] Failed to follow the log:', error)
      } finally {
        this.polling = false
      }
    },
    /**
     * New lines are counted onto the timeline's last bar rather than
     * spreading the bars over a longer span, which would take the whole
     * log read again; the next load, from any filter, draws it afresh.
     */
    extendTimeline(fresh: LogEntry[]) {
      const bar = this.histogram.at(-1)
      if (!bar || !fresh.length) return
      for (const entry of fresh) {
        bar[TIMELINE_STACK[this.levelClass(entry.level)] ?? 0]++
        if (entry.restart) this.restarts.push(entry.t)
      }
    },
    startFollowing() {
      this.stopFollowing()
      this.timer = setInterval(() => void this.follow(), FOLLOW_MS)
      this.namesTimer = setInterval(() => void this.loadNames(), NAMES_MS)
    },
    stopFollowing() {
      if (this.timer) clearInterval(this.timer)
      if (this.namesTimer) clearInterval(this.namesTimer)
      this.timer = null
      this.namesTimer = null
    },
    bodyElement(): HTMLElement | undefined {
      return this.$refs.body as HTMLElement | undefined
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
        let file = await getLogFile(this.source, this.filters)
        if (this.anonymize) {
          // Whatever connect knows by now, not only what it knew at opening.
          await this.loadNames()
          file = new Blob([this.anonymizer.apply(await file.text())], { type: 'text/plain' })
        }
        saveBlob(file, `${prefix}-${stamp}.log`)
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
/* A log view is a tool to work in, not a form: the cap of .beacon-dialog
 * as a fixed height, so narrowing the list does not make the dialog jump.
 * The cap itself has to come from that class's max-height - a scrollable
 * v-dialog gives its card `flex: 1 1 100%`, which a height alone loses to. */
.log-card--sheet {
  height: var(--beacon-dialog-max-height);
}

.log-card {
  overflow: hidden;
}

.log-head {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 18px 24px 14px;
}

.log-head__title {
  font-size: 1.25rem;
  font-weight: 500;
  letter-spacing: -0.01em;
}

.log-live {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* Green, not the accent: it is a state of the log, not something the
 * controls did - the accent stays theirs. */
.log-live__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: rgb(var(--v-theme-success));
  animation: log-live-pulse 2s ease-in-out infinite;
}

@keyframes log-live-pulse {
  0%,
  100% {
    box-shadow: 0 0 0 0 rgba(var(--v-theme-success), 0.5);
  }
  50% {
    box-shadow: 0 0 0 5px rgba(var(--v-theme-success), 0);
  }
}

@media (prefers-reduced-motion: reduce) {
  .log-live__dot {
    animation: none;
  }
}

.log-filters {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 24px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.log-filters__search {
  flex: 1 1 200px;
}

/* The type floor: a field that takes focus stays at 16px, or a phone zooms
 * the page in (docs/styleguide.md, "The one type floor"). */
.log-filters__search :deep(input) {
  font-size: 16px;
}

/* The choices are short and few: on one line each, not stretched into
 * two-line buttons by the space beside them. */
.log-card :deep(.segmented__option) {
  flex: none;
  padding-inline: 12px;
  white-space: nowrap;
}

/* The phone's chips, here and in DiagnosticsLogRange. */
.log-card :deep(.log-chip) {
  text-transform: none;
  letter-spacing: 0;
}

.log-card :deep(.log-chip--on) {
  color: rgb(var(--v-theme-primary));
}

.log-main {
  display: flex;
  flex: 1;
  min-height: 0;
}

.log-rail {
  flex: 0 0 232px;
  padding: 10px 10px 16px 14px;
  overflow-y: auto;
  border-right: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.02);
}

.log-rail__title {
  margin: 20px 0 4px;
  padding-inline: 8px;
}

.log-rail__title:first-child {
  margin-top: 8px;
}

/* The two levels worth filtering for, in their colours as on the timeline. */
.log-rail__problem-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: linear-gradient(
    90deg,
    rgb(var(--v-theme-warning)) 50%,
    rgb(var(--v-theme-error)) 50%
  );
}

.log-rail__reset {
  margin: 12px 0 0 2px;
}

/* Logger names are names in the log: set as they appear in its lines. */
.log-area :deep(.log-facet__label) {
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.75rem;
}

.log-areas-sheet {
  max-height: 360px;
  min-width: 240px;
  padding: 6px;
  overflow-y: auto;
}

/* Positioned so it is the offsetParent of what is inside: the virtual list
 * places itself by offsetTop, which otherwise counts from further out, and
 * then draws a window shifted by everything above the list. */
.log-body {
  position: relative;
  flex: 1;
  min-width: 0;
  padding: 6px 0 12px;
  overflow-y: auto;
}

.log-state {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
  margin: 20px 24px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* A log is read by its columns, so they are columns: level, time, source,
 * then the message taking what is left. Monospaced, and not wrapped inside
 * a column, so the eye can run down any of them. */
.log-lines {
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.75rem;
  line-height: 1.65;
}

.log-entry {
  display: grid;
  grid-template-columns: 6px 8ch 12ch minmax(0, 1fr);
  column-gap: 12px;
  align-items: baseline;
  padding: 1px 20px 1px 16px;
  user-select: text;
}

.log-entry:hover {
  background: rgba(var(--v-theme-on-surface), 0.03);
}

/* The level as a mark rather than a word: INFO on every line is noise, and
 * the two levels worth seeing get colour instead. The word is its title. */
.log-entry__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  /* On the first line, with the time and the area: a message that wraps
   * grows downwards, and the row is read from its top. */
  align-self: start;
  margin-top: calc((1.65em - 6px) / 2);
  background: rgba(var(--v-theme-on-surface), 0.18);
}

.log-entry__time {
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-entry__source {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-entry__message {
  overflow-wrap: anywhere;
}

.log-entry--quiet {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-entry--warning {
  background: rgba(var(--v-theme-warning), 0.05);
}

.log-entry--warning .log-entry__dot {
  background: rgb(var(--v-theme-warning));
}

.log-entry--error {
  background: rgba(var(--v-theme-error), 0.08);
}

.log-entry--error .log-entry__dot {
  background: rgb(var(--v-theme-error));
  box-shadow: 0 0 0 3px rgba(var(--v-theme-error), 0.2);
}

/* A traceback runs under the message it belongs to, line by line and not
 * wrapped, held to it by a rule in the error's colour. */
.log-entry__more {
  grid-column: 4;
  margin: 2px 0 4px;
  padding: 2px 0 4px 10px;
  border-left: 2px solid rgba(var(--v-theme-error), 0.5);
  font: inherit;
  white-space: pre;
  overflow-x: auto;
  color: rgba(var(--v-theme-on-surface), 0.75);
}

/* The marks are set in the body's own face: they are about the log, not
 * lines of it. */
.log-day {
  padding: 14px 20px 4px 42px;
  font-family: Inter, sans-serif;
  font-size: 0.75rem;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* A restart is drawn across the log, in the same blue as its mark on the
 * timeline: everything above it belonged to the connect before, often
 * the answer to "why did it stop". */
.log-restart {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 20px 6px 16px;
  font-family: Inter, sans-serif;
  font-size: 0.75rem;
  font-weight: 500;
  color: rgb(var(--v-theme-info));
}

.log-restart::before,
.log-restart::after {
  content: '';
  flex: 1;
  height: 1px;
  background: linear-gradient(90deg, transparent, rgba(var(--v-theme-info), 0.5));
}

.log-restart::after {
  background: linear-gradient(90deg, rgba(var(--v-theme-info), 0.5), transparent);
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

.log-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
  padding: 10px 16px 12px 24px;
  border-top: 1px solid var(--beacon-hairline);
}

.log-foot__privacy {
  display: flex;
  flex: 1 1 320px;
  align-items: center;
  gap: 12px;
  font-size: 0.75rem;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-foot__privacy p {
  margin: 0;
}

.log-foot__anonymize {
  flex: none;
}

.log-foot__anonymize :deep(.v-label) {
  font-size: 0.8125rem;
  opacity: 1;
  color: rgb(var(--v-theme-on-surface));
}

.log-foot__count {
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-foot__actions {
  display: flex;
  margin-left: auto;
}

@media (max-width: 600px) {
  .log-head,
  .log-filters {
    padding-left: 16px;
    padding-right: 16px;
  }

  /* The chips on one row, the search on its own below them. */
  .log-filters {
    flex-wrap: wrap;
  }

  .log-filters__search {
    flex-basis: 100%;
    order: 1;
  }

  /* A phone keeps the mark, time and message; the source goes, since the
   * message usually names its part in brackets anyway. */
  .log-entry {
    grid-template-columns: 6px 8ch minmax(0, 1fr);
    padding-left: 12px;
  }

  .log-entry__source {
    display: none;
  }

  .log-entry__more {
    grid-column: 3;
  }
}
</style>
