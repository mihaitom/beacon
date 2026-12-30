<template>
  <div v-if="store.steps && !waiting" class="tidy-steps">
    <div v-if="store.away" class="tidy-steps__away">
      <p class="text-body-small text-medium-emphasis">{{ $t('tools.steps.away') }}</p>
      <v-btn variant="tonal" rounded="pill" size="small" @click="store.setAway(false)">
        {{ $t('tools.steps.show') }}
      </v-btn>
    </div>

    <section v-else-if="oneLine" class="beacon-panel tidy-steps__tidy">
      <v-icon v-if="!fresh" icon="mdi-check-circle-outline" color="success" aria-hidden="true" />
      <p class="tidy-steps__tidy-text" role="status">
        <strong>{{ tidyLine }}</strong>
        <span v-if="fresh" class="text-body-small text-medium-emphasis">
          {{ $t('tools.steps.otherwise') }}
        </span>
      </p>
      <v-btn
        v-if="fresh"
        color="primary"
        variant="flat"
        rounded="pill"
        :loading="starting"
        @click="checkFresh"
      >
        {{ count('checkFresh', fresh) }}
      </v-btn>
      <v-btn variant="text" rounded="pill" @click="unfolded = true">
        {{ $t('tools.steps.show') }}
      </v-btn>
      <v-btn variant="text" rounded="pill" @click="store.setAway(true)">
        {{ $t('tools.steps.putAway') }}
      </v-btn>
    </section>

    <section v-else class="beacon-panel beacon-panel--flush">
      <div class="tidy-steps__head">
        <h2 class="text-title-medium">{{ $t('tools.steps.title') }}</h2>
        <p class="text-body-small text-medium-emphasis tidy-steps__order">
          {{
            done
              ? $t('tools.steps.progress', { done: $n(done), n: $n(views.length) })
              : $t('tools.steps.order')
          }}
        </p>
        <v-btn v-if="settled" variant="text" rounded="pill" size="small" @click="unfolded = false">
          {{ $t('tools.steps.fold') }}
        </v-btn>
        <v-btn variant="text" rounded="pill" size="small" @click="store.setAway(true)">
          {{ $t('tools.steps.putAway') }}
        </v-btn>
      </div>
      <ol class="tidy-steps__list">
        <li v-for="(view, index) in views" :key="view.key" class="tidy-steps__step">
          <h3 class="tidy-steps__heading">
            <button
              type="button"
              class="tidy-steps__line"
              :aria-expanded="view.key === open"
              :aria-controls="`tidy-step-${view.key}`"
              @click="open = view.key === open ? null : view.key"
            >
              <span
                class="tidy-steps__mark"
                :class="{
                  'tidy-steps__mark--next': view.key === next,
                  'tidy-steps__mark--done': view.state === 'done',
                }"
              >
                <v-icon v-if="view.state === 'done'" icon="mdi-check" size="18" />
                <template v-else>{{ $n(index + 1) }}</template>
              </span>
              <span class="tidy-steps__name">{{ $t(`tools.steps.${view.key}.name`) }}</span>
              <span class="text-body-small text-medium-emphasis tidy-steps__status">
                {{ statusOf(view) }}
              </span>
              <v-icon
                :icon="view.key === open ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                size="20"
                class="tidy-steps__chevron"
              />
            </button>
          </h3>
          <tidy-step-body
            v-if="view.key === open"
            :id="`tidy-step-${view.key}`"
            :view="view"
            :steps="store.steps"
            :main="view.key === next"
            :search="search"
            :results="results"
            @search="$emit('search')"
            @wall="$emit('wall')"
            @duplicates="findDuplicates"
          />
        </li>
      </ol>
    </section>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import type { SortRun } from '@/services/connect/artistSort'
import {
  getDuplicateSearch,
  listDuplicates,
  ownLibraryErrorKey,
  startDuplicateSearch,
  type DuplicateSearch,
} from '@/services/connect/ownLibrary'
import type { BulkRun } from '@/services/connect/tagBulk'
import { describeTagError, getAcoustId, type AcoustIdLink } from '@/services/connect/tagging'
import { setTidyThrough, type TidyStepKey } from '@/services/connect/tidySteps'
import {
  nextTidyStep,
  tidyStepViews,
  waitingMatches,
  type TidyStepView,
} from '@/services/library/tidySteps'
import { useArtistSortStore } from '@/stores/artistSort'
import { useSoundCheckStore } from '@/stores/soundCheck'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTidyStepsStore } from '@/stores/tidySteps'
import TidyStepBody from './TidyStepBody.vue'

const POLL_MS = 3_000

/** The steps for tidying up a collection, in the order in which each makes the
 * next one easier (docs/plans/tagging-steps.md): what there is to do, how far
 * it is, and one button each. Once all are through it is one line, and with
 * new music what came since. */
export default {
  name: 'TidySteps',
  components: { TidyStepBody },
  props: {
    /** Whether the page is the one shown: nothing is asked for otherwise. */
    active: { type: Boolean, default: true },
    /** Where the matches of the last search are. */
    results: { type: Object as PropType<RouteLocationRaw>, required: true },
  },
  emits: ['search', 'wall'],
  data() {
    return {
      open: null as TidyStepKey | null,
      /** All steps shown though they are through. */
      unfolded: false,
      acoustid: null as AcoustIdLink | null,
      acoustidFailed: false,
      search: null as DuplicateSearch | null,
      starting: false,
      /** Being told that all is through. */
      telling: false,
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
      closed: false,
    }
  },
  computed: {
    store() {
      return useTidyStepsStore()
    },
    sound() {
      return useSoundCheckStore().status
    },
    bulk(): BulkRun | null {
      return useTagBulkStore().run as BulkRun | null
    },
    sorting(): SortRun | null {
      return useArtistSortStore().run as SortRun | null
    },
    /** Whether it is known if there is anything to listen with, and to: until
     * then the first step is missing, and not through. */
    listeningKnown(): boolean {
      const { known, status } = useSoundCheckStore()
      return known && (!status?.songs || status.checked > 0 || !!this.acoustid)
    },
    waiting(): boolean {
      return !this.listeningKnown && !this.acoustidFailed && !useSoundCheckStore().failed
    },
    listens(): boolean {
      return (
        !!this.sound?.songs &&
        (this.sound.checked > 0 || (!!this.acoustid && this.acoustid.state !== 'unavailable'))
      )
    },
    /** New albums that still need something. */
    fresh(): number {
      const { steps } = this.store
      return (this.listens ? steps?.fresh : steps?.freshTagged) ?? 0
    },
    views(): TidyStepView[] {
      const { steps } = this.store
      if (!steps) return []
      return tidyStepViews(steps, {
        sound: this.sound,
        listens: this.listens,
        bulk: this.bulk,
        sorting: this.sorting,
        searching: !!this.search?.running,
      })
    },
    next(): TidyStepKey | null {
      return nextTidyStep(this.views, this.bulk)
    },
    /** Files are compared by themselves: nothing anybody started. */
    running(): TidyStepKey | null {
      const runs = ({ key, state }: TidyStepView) => state === 'running' && key !== 'names'
      return this.views.find(runs)?.key ?? null
    },
    done(): number {
      return this.views.filter(({ state }) => state === 'done').length
    },
    settled(): boolean {
      return (
        this.listeningKnown && this.views.length > 0 && this.views.every(({ settled }) => settled)
      )
    },
    oneLine(): boolean {
      return this.settled && !this.unfolded
    },
    tidyLine(): string {
      return this.fresh ? this.count('fresh', this.fresh) : this.$t('tools.steps.allTidy')
    },
    /** What is under way: when that changes, so do the numbers. */
    underway(): string {
      const busy = (run: { state: string } | null) => !!run && run.state !== 'ready'
      return [
        !!this.sound?.running,
        busy(this.bulk),
        busy(this.sorting),
        !!this.search?.running,
      ].join()
    },
  },
  watch: {
    active(active: boolean) {
      if (active) void this.load()
      else clearTimeout(this.timer)
    },
    underway() {
      void this.load()
    },
    /** One that is over makes room for the next. */
    next: {
      // The steps may be known from an earlier visit.
      immediate: true,
      handler: 'openNext',
    },
    /** So does one that was opened out of turn, but not files that were only
     * compared once more. */
    views(now: TidyStepView[], before: TidyStepView[]) {
      const stateIn = (views: TidyStepView[]) => views.find(({ key }) => key === this.open)?.state
      const was = stateIn(before)
      if (this.open === 'names' && was === 'running') return
      if (was && was !== 'done' && stateIn(now) === 'done') this.open = this.running ?? this.next
    },
    /** Found to be running, unless another step was opened by hand. */
    running(running: TidyStepKey | null) {
      if (running && (this.open === null || this.open === this.next)) this.open = running
    },
    settled: {
      immediate: true,
      handler: 'tellThrough',
    },
  },
  created() {
    useSoundCheckStore().watch()
    void this.load()
    getAcoustId()
      .then((link) => (this.acoustid = link))
      .catch((error) => {
        console.warn('[tagging] AcoustID not asked:', error)
        this.acoustidFailed = true
      })
  },
  mounted() {
    this.$emitter.on('tagsChanged', this.load)
    this.$emitter.on('duplicatesChanged', this.load)
  },
  beforeUnmount() {
    this.closed = true
    clearTimeout(this.timer)
    useSoundCheckStore().unwatch()
    this.$emitter.off('tagsChanged', this.load)
    this.$emitter.off('duplicatesChanged', this.load)
  },
  methods: {
    count(key: string, n: number): string {
      return this.$t(`tools.steps.${key}`, { n: this.$n(n) }, n)
    },
    async load(): Promise<void> {
      clearTimeout(this.timer)
      if (!this.active) return
      await Promise.all([
        this.store.load(),
        getDuplicateSearch()
          .then((search) => (this.search = search))
          .catch((error) => console.warn('[tagging] duplicate search not read:', error)),
      ])
      this.arm()
    },
    arm(): void {
      clearTimeout(this.timer)
      const waits = this.store.failed || this.store.steps?.names.counting || this.search?.running
      if (waits && this.active && !this.closed)
        this.timer = setTimeout(() => void this.load(), POLL_MS)
    },
    openNext(next: TidyStepKey | null, before?: TidyStepKey | null): void {
      if (this.open === null || this.open === before) this.open = this.running ?? next
    },
    async tellThrough(settled: boolean): Promise<void> {
      if (!settled || this.telling || this.store.steps?.through) return
      this.telling = true
      try {
        await this.store.change(setTidyThrough)
      } catch (error) {
        console.warn('[tagging] not kept that all steps are through:', error)
      } finally {
        this.telling = false
      }
    },
    statusOf({ key, state, skipped }: TidyStepView): string {
      const { steps } = this.store
      const { open, left } = steps![key]
      const { stays } = steps!.names
      const parts = [key === 'artists' && state !== 'done' ? this.$t('tools.steps.optional') : '']
      if (state === 'done' && key === 'names' && stays)
        parts.push(this.count('names.doneStays', stays))
      else if (state === 'done')
        parts.push(
          left
            ? this.$t('tools.steps.doneLeft', { n: this.$n(left) })
            : this.$t('tools.steps.done'),
        )
      else if (state === 'running') parts.push(this.$t(`tools.steps.${key}.running`))
      else if (state === 'stopped') parts.push(this.$t('tools.steps.stopped'))
      else if (state === 'unavailable') {
        const { failure, lacking, missed } = steps!.names
        if (failure) parts.push(this.$t('tools.steps.names.unavailable'))
        if (!failure && missed.length) parts.push(this.$t('tools.steps.names.missed'))
        if (!failure && lacking) parts.push(this.count('names.lacking', lacking))
      } else if (key === 'tags' && waitingMatches(this.bulk))
        parts.push(this.count('tags.waiting', waitingMatches(this.bulk)))
      else if (open) parts.push(this.count(`${key}.open`, open))
      else parts.push(this.$t(`tools.steps.${key}.idle`))
      if (skipped) parts.push(this.$t('tools.steps.skipped'))
      return parts.filter(Boolean).join(' · ')
    },
    /** With what the last search took in. Whether one is running then. Of
     * libraries that are gone by now nobody picked others yet. */
    async findDuplicates(): Promise<boolean> {
      let started = true
      try {
        const { scope } = await listDuplicates({})
        if (scope.all === false && !scope.libraries.length) {
          void this.$router.push({ name: 'tools', params: { tool: 'duplicates' } })
          return false
        }
        this.search = await startDuplicateSearch(scope.all ? [] : scope.libraries)
        this.$emitter.emit('duplicatesChanged')
      } catch (error) {
        started = ownLibraryErrorKey(error) === 'running'
        if (!started) this.report(error)
      }
      this.arm()
      return started
    },
    /** All that looks without anybody having to choose: what comes of it is in
     * the steps, which open where there is something to do. The albums stay new
     * until that has begun. */
    async checkFresh(): Promise<void> {
      const { skipped } = this.store.steps!
      this.starting = true
      try {
        if (!skipped.includes('sound') && this.acoustid?.state === 'linked')
          await useSoundCheckStore().start()
        if (skipped.includes('duplicates') || (await this.findDuplicates()))
          await this.store.change(setTidyThrough)
      } catch (error) {
        this.report(error)
      } finally {
        this.starting = false
      }
    },
    report(error: unknown): void {
      this.$emitter.emit('toast', {
        level: 'error',
        title: this.$t('tools.steps.title'),
        message: describeTagError(error, this.$t),
      })
    },
  },
}
</script>

<style scoped>
.tidy-steps__away,
.tidy-steps__tidy {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
}

.tidy-steps__away {
  justify-content: flex-end;
}

.tidy-steps__tidy-text {
  display: flex;
  flex: 1 1 260px;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0 10px;
}

.tidy-steps__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 14px;
  padding: 12px 20px;
}

.tidy-steps__order {
  flex: 1 1 220px;
}

.tidy-steps__list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.tidy-steps__step {
  border-top: 1px solid var(--beacon-hairline);
}

/* Not above the panel's own title. */
.tidy-steps__heading {
  font-size: 1rem;
}

.tidy-steps__line {
  display: flex;
  align-items: center;
  gap: 14px;
  width: 100%;
  padding: 12px 20px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
}

.tidy-steps__line:hover {
  background: var(--beacon-hover);
}

.tidy-steps__line:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.tidy-steps__mark {
  display: grid;
  flex: none;
  place-items: center;
  width: 28px;
  height: 28px;
  border: 1.5px solid rgba(var(--v-theme-on-surface), 0.3);
  border-radius: 50%;
  font-size: 0.8rem;
  font-weight: 700;
}

.tidy-steps__mark--next {
  border-color: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-primary));
}

.tidy-steps__mark--done {
  border-color: transparent;
  background: rgba(var(--v-theme-success), 0.16);
  color: rgb(var(--v-theme-success));
}

.tidy-steps__name {
  font-weight: 600;
}

.tidy-steps__status {
  flex: 1;
  min-width: 0;
}

.tidy-steps__chevron {
  flex: none;
  opacity: 0.6;
}

@container (max-width: 640px) {
  .tidy-steps__line {
    flex-wrap: wrap;
    gap: 4px 14px;
  }

  .tidy-steps__name {
    flex: 1;
  }

  .tidy-steps__status {
    flex: 1 1 100%;
    order: 1;
    padding-inline-start: 42px;
  }
}
</style>
