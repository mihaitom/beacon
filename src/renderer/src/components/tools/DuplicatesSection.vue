<template>
  <section class="dupes">
    <h2 class="section-title">{{ $t('tools.duplicates.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis dupes__intro">
      {{ $t('tools.duplicates.intro') }}
    </p>

    <div v-if="search?.running" class="beacon-panel dupes__search">
      <h3 class="eyebrow-label panel-title">{{ $t('tools.duplicates.searching') }}</h3>
      <v-progress-linear
        :model-value="searchProgress"
        :indeterminate="!search.total"
        color="primary"
        height="6"
        rounded
      />
      <p class="text-body-medium dupes__progress">{{ phaseText }}</p>
      <div class="dupes__actions">
        <v-btn
          variant="text"
          rounded="pill"
          prepend-icon="mdi-stop"
          :disabled="busy"
          @click="stopSearch"
        >
          {{ $t('tools.duplicates.stop') }}
        </v-btn>
      </div>
    </div>

    <div v-else class="beacon-panel dupes__search">
      <p class="text-body-small text-medium-emphasis">{{ lastSearch }}</p>
      <p v-if="scopeText" class="text-body-small text-medium-emphasis">{{ scopeText }}</p>
      <p v-if="waiting" class="text-body-small text-medium-emphasis">{{ waiting }}</p>
      <p v-if="search?.error" class="text-body-small text-error">
        {{ $t('tools.duplicates.searchError', { error: search.error }) }}
      </p>
      <!-- A copy in a second library is often there on purpose: libraries
         - are how songs are given to some accounts and not others. -->
      <div v-if="libraries.length > 1" class="dupes__scope">
        <v-select
          v-model="picked"
          :items="libraryChoices"
          :label="$t('tools.duplicates.libraries')"
          multiple
          chips
          closable-chips
          density="compact"
          variant="solo-filled"
          hide-details
          class="dupes__libraries"
        />
        <v-switch
          v-if="picked.length > 1"
          v-model="within"
          :label="$t('tools.duplicates.within')"
          color="primary"
          density="compact"
          hide-details
        />
      </div>
      <div class="dupes__actions">
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-content-duplicate"
          :disabled="!search || (libraries.length > 1 && !picked.length)"
          :loading="busy"
          @click="startSearch"
        >
          {{ $t(list?.searchedAt ? 'tools.duplicates.searchAgain' : 'tools.duplicates.search') }}
        </v-btn>
      </div>
    </div>

    <div v-if="showList" class="dupes__filters">
      <segmented-control
        v-model="kind"
        :options="kinds"
        :label="$t('tools.duplicates.kind')"
        dense
      />
      <v-select
        v-if="libraries.length > 1"
        v-model="library"
        :items="libraryFilter"
        :label="$t('tools.missing.library')"
        density="compact"
        variant="solo-filled"
        hide-details
        class="dupes__words"
      />
      <v-text-field
        v-model="words"
        :label="$t('tools.duplicates.filter')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        variant="solo-filled"
        hide-details
        clearable
        class="dupes__words"
      />
    </div>

    <!-- The groups: beside the controls when the page has room for both
     - (ToolsView.vue), so the filter stays in view while they scroll. -->
    <Teleport :to="outputTo || 'body'" :disabled="!outputTo" defer>
      <div v-if="list && showList" class="dupes__output">
        <h3 v-if="outputTo" class="eyebrow-label panel-title">
          {{ $t('tools.duplicates.title') }}
        </h3>
        <div class="dupes__total">
          <span class="text-body-small text-medium-emphasis">
            {{ $t('tools.duplicates.groups', { n: number(list.total) }, list.total) }}
          </span>
          <v-btn
            v-if="list.apart"
            variant="text"
            size="small"
            :loading="forgetting"
            :disabled="acting || !!search?.running"
            class="dupes__forget-apart"
            @click="forgetApart"
          >
            {{ $t('tools.duplicates.forgetApart') }}
          </v-btn>
        </div>
        <div v-if="accepting" class="beacon-panel dupes__accepting">
          <v-progress-linear
            :model-value="accepting.total ? (accepting.done / accepting.total) * 100 : 0"
            :indeterminate="!accepting.total"
            color="primary"
            height="6"
            rounded
          />
          <div class="dupes__accepting-row">
            <span class="text-body-medium dupes__progress">
              {{
                $t('tools.duplicates.acceptAllProgress', {
                  done: number(accepting.done),
                  total: number(accepting.total),
                })
              }}
            </span>
            <v-btn
              variant="text"
              rounded="pill"
              prepend-icon="mdi-stop"
              :disabled="accepting.stopping"
              @click="accepting.stopping = true"
            >
              {{ $t('tools.duplicates.acceptAllStop') }}
            </v-btn>
          </div>
        </div>
        <v-btn
          v-else-if="list.total > 0"
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-check-all"
          :disabled="acting || !!search?.running"
          class="dupes__accept-all"
          @click="confirmingAll = true"
        >
          {{ $t('tools.duplicates.acceptAll') }}
        </v-btn>
        <v-dialog v-model="confirmingAll" max-width="440">
          <v-card class="beacon-dialog">
            <v-card-title>{{ $t('tools.duplicates.acceptAllTitle') }}</v-card-title>
            <v-card-text>
              <p>
                {{ $t('tools.duplicates.acceptAllText', { n: number(list.total) }, list.total) }}
              </p>
              <p v-if="libraries.length > 1" class="dupes__accept-reach">
                {{ $t('tools.duplicates.acceptAllReach') }}
              </p>
            </v-card-text>
            <v-card-actions>
              <v-spacer />
              <v-btn variant="text" @click="confirmingAll = false">
                {{ $t('common.cancel') }}
              </v-btn>
              <v-btn color="primary" variant="flat" @click="acceptAll">
                {{ $t('tools.duplicates.acceptAll') }}
              </v-btn>
            </v-card-actions>
          </v-card>
        </v-dialog>

        <!-- Cards side by side as far as the width allows, a row at a
         - time. Past GROUP_VIRTUALIZE_THRESHOLD only the rows in view are
         - mounted, as in AlbumsView.vue: covers and all, a few thousand
         - groups otherwise freeze the page. paddingTop, not a margin, is
         - the gap between rows: it lies inside the box the scroller
         - measures. -->
        <div ref="groups" class="dupes__groups">
          <template v-if="!virtualize">
            <div
              v-for="(row, index) in rows"
              :key="row.key"
              class="dupes__row"
              :style="rowStyle(index)"
            >
              <duplicate-group-card
                v-for="group in row.groups"
                :key="group.id"
                v-bind="cardProps(group)"
                v-on="cardEvents(group)"
              />
            </div>
          </template>
          <v-virtual-scroll v-else renderless :items="rows" :item-height="ROW_ESTIMATE">
            <template #default="{ item: row, index, itemRef }">
              <div :ref="itemRef" class="dupes__row" :style="rowStyle(index)">
                <duplicate-group-card
                  v-for="group in row.groups"
                  :key="group.id"
                  v-bind="cardProps(group)"
                  v-on="cardEvents(group)"
                />
              </div>
            </template>
          </v-virtual-scroll>
        </div>
        <infinite-scroll-trigger :disabled="!hasMore || loadingMore" @trigger="loadMore" />
      </div>
    </Teleport>
    <song-context-menu v-if="menuSong" ref="songMenu" :song="menuSong" />
  </section>
</template>

<script lang="ts">
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import InfiniteScrollTrigger from '@/components/InfiniteScrollTrigger.vue'
import DuplicateGroupCard from './DuplicateGroupCard.vue'
import SongContextMenu from '@/components/library/SongContextMenu.vue'
import type { Song } from '@/types/library'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import {
  forgetDuplicatesApart,
  getDuplicateSearch,
  keepDuplicatesApart,
  listDuplicates,
  listLibraries,
  ownLibraryErrorKey,
  resolveDuplicates,
  startDuplicateSearch,
  stopDuplicateSearch,
  type DuplicateCopy,
  type DuplicateGroup,
  type DuplicateKind,
  type DuplicateList,
  type DuplicateSearch,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'
import { formatTimestamp } from '@/services/library/songFormat'
import { formatNumber } from '@/services/library/statsFormat'

const SEARCH_POLL_MS = 2000
const FILTER_DELAY_MS = 300

// A card's least width; as many as fit sit side by side.
const CARD_MIN_WIDTH = 620
const CARD_GAP = 12
// Rows the scroller mounts before it has measured them: a card of two copies.
const ROW_ESTIMATE = 230
// Groups loaded before only the rows in view are mounted (see the template).
const GROUP_VIRTUALIZE_THRESHOLD = 100

interface GroupRow {
  key: string
  groups: DuplicateGroup[]
}

/**
 * Finding duplicates in Beacon's own library and keeping one copy of each
 * (library/internal/duplicates): a search started by hand, then its groups
 * a page at a time. Keeping a copy moves the others into their library's
 * duplicates folder, deleted 30 days later, and every account's history goes
 * to the one kept.
 */
export default {
  name: 'DuplicatesSection',
  components: { DuplicateGroupCard, InfiniteScrollTrigger, SegmentedControl, SongContextMenu },
  props: {
    /** Where the groups go; left out, they stay here. */
    outputTo: { type: String, default: null },
  },
  emits: ['count'],
  data() {
    return {
      search: null as DuplicateSearch | null,
      list: null as DuplicateList | null,
      kind: '' as DuplicateKind | '',
      /** The library the groups are filtered by; 0 for all. */
      library: 0,
      words: '' as string | null,
      libraries: [] as OwnLibrary[],
      /** What the next search takes in: the last one's until changed. */
      picked: [] as number[],
      within: false,
      /** Whether picked was set from the last search yet. */
      scopeSet: false,
      /** The groups loaded so far, a page at a time as the list scrolls. */
      groups: [] as DuplicateGroup[],
      loadingMore: false,
      /** The list's width, for how many cards fit side by side. */
      width: 0,
      resizeObserver: null as ResizeObserver | null,
      ROW_ESTIMATE,
      /** The copy chosen per group, the suggested one until changed. */
      keep: {} as Record<string, string>,
      busy: false,
      resolving: null as string | null,
      parting: null as string | null,
      forgetting: false,
      timer: null as ReturnType<typeof setInterval> | null,
      filterTimer: null as ReturnType<typeof setTimeout> | null,
      /** Counts the lists asked for: only the last one asked is shown. */
      listSeq: 0,
      closed: false,
      /** The copy whose excerpt is being fetched. */
      listening: null as string | null,
      confirmingAll: false,
      /** Accepting every group's pick, one after the other. */
      accepting: null as { done: number; total: number; stopping: boolean } | null,
      /** The copy the song menu is open for. */
      menuSong: null as Song | null,
    }
  },
  computed: {
    /** Not while guests listening along to a party would hear it. */
    canListen(): boolean {
      return !previewHeardByGuests()
    },
    showList(): boolean {
      return !!this.list?.searchedAt && !this.search?.running
    },
    /** One decision at a time: both change the list. */
    acting(): boolean {
      return this.resolving !== null || this.parting !== null || this.forgetting || !!this.accepting
    },
    kinds(): SegmentedOption[] {
      return [
        { value: '', title: this.$t('tools.duplicates.all') },
        { value: 'exact', title: this.$t('tools.duplicates.kindShort.exact') },
        { value: 'audio', title: this.$t('tools.duplicates.kindShort.audio') },
        { value: 'tags', title: this.$t('tools.duplicates.kindShort.tags') },
      ]
    },
    hasMore(): boolean {
      return !!this.list && this.groups.length < this.list.total
    },
    columns(): number {
      return Math.max(1, Math.floor((this.width + CARD_GAP) / (CARD_MIN_WIDTH + CARD_GAP)))
    },
    rows(): GroupRow[] {
      const rows: GroupRow[] = []
      for (let i = 0; i < this.groups.length; i += this.columns) {
        const groups = this.groups.slice(i, i + this.columns)
        rows.push({ key: groups.map((g) => g.id).join(','), groups })
      }
      return rows
    },
    virtualize(): boolean {
      return this.groups.length > GROUP_VIRTUALIZE_THRESHOLD
    },
    searchProgress(): number {
      const s = this.search
      return s && s.total ? (s.done / s.total) * 100 : 0
    },
    phaseText(): string {
      const s = this.search
      const part =
        s && s.parts > 1
          ? `${this.$t('tools.duplicates.part', { part: s.part, parts: s.parts })} · `
          : ''
      if (!s || !s.total) return part + this.$t('tools.duplicates.listing')
      const counts = { done: this.number(s.done), total: this.number(s.total) }
      return (
        part +
        this.$t(
          s.phase === 'read' ? 'tools.duplicates.phaseRead' : 'tools.duplicates.phaseCompare',
          counts,
        )
      )
    },
    libraryChoices(): { title: string; value: number }[] {
      return this.libraries.map((l) => ({ title: l.name, value: l.id }))
    },
    /** The libraries the last search took in: groups are in none other. */
    libraryFilter(): { title: string; value: number }[] {
      const scope = this.list?.scope
      const searched = scope && !scope.all ? scope.libraries : null
      return [
        { title: this.$t('tools.missing.allLibraries'), value: 0 },
        ...this.libraryChoices.filter((l) => !searched || searched.includes(l.value)),
      ]
    },
    /** What the last search took in, when not every library together. */
    scopeText(): string {
      const scope = this.list?.searchedAt ? this.list.scope : null
      if (!scope || this.libraries.length < 2) return ''
      if (!scope.all && !scope.libraries.length) return this.$t('tools.duplicates.searchedGone')
      const names = scope.libraries
        .map((id) => this.libraries.find((l) => l.id === id)?.name)
        .filter(Boolean)
      const which = names.length
        ? this.$t('tools.duplicates.searchedIn', { names: names.join(', ') })
        : ''
      const how = scope.within ? this.$t('tools.duplicates.searchedWithin') : ''
      return [which, how].filter(Boolean).join(' · ')
    },
    /** The copies moved aside and still in the duplicates folders. */
    waiting(): string {
      const trash = this.list?.trash
      if (!trash?.files) return ''
      const when = new Date(trash.nextAt * 1000).toLocaleDateString(this.$i18n.locale)
      return this.$t('tools.duplicates.waiting', { n: trash.files, when }, trash.files)
    },
    lastSearch(): string {
      const when = formatTimestamp(this.list?.searchedAt, this.$i18n.locale)
      return when
        ? this.$t('tools.duplicates.lastSearch', { when })
        : this.$t('tools.duplicates.neverSearched')
    },
  },
  watch: {
    // Within one library is no choice: not kept, to come back unasked
    // when a second is picked again.
    picked(picked: number[]) {
      if (picked.length < 2) this.within = false
    },
    // The groups waiting, for the tool's tab: unfiltered only, a filtered
    // count says nothing about what waits.
    'list.total'(total: number | undefined) {
      if (!this.kind && !this.words && !this.library) this.$emit('count', total ?? 0)
    },
    kind() {
      this.firstPage()
    },
    library() {
      this.firstPage()
    },
    words() {
      if (this.filterTimer !== null) clearTimeout(this.filterTimer)
      this.filterTimer = setTimeout(() => this.firstPage(), FILTER_DELAY_MS)
    },
    showList() {
      void this.$nextTick(() => this.observeWidth())
    },
  },
  created() {
    void this.load()
    void this.loadLibraries()
  },
  mounted() {
    this.observeWidth()
  },
  beforeUnmount() {
    this.resizeObserver?.disconnect()
    this.closed = true
    this.stopPolling()
    if (this.filterTimer !== null) clearTimeout(this.filterTimer)
  },
  methods: {
    /** The song menu every list has, for one copy: loaded on the click,
     * since a copy carries only what tells it apart. */
    async openMenu(event: MouseEvent, copy: DuplicateCopy) {
      try {
        this.menuSong = await useLibraryStore().client().getSong(copy.id)
      } catch (error) {
        console.error('[duplicates] Failed to load the copy for its menu:', error)
        return
      }
      await this.$nextTick()
      const menu = this.$refs.songMenu as { open: (event: MouseEvent) => void } | undefined
      menu?.open(event)
    },
    async listen(copy: DuplicateCopy) {
      if (this.listening) return
      this.listening = copy.id
      try {
        const song = await useLibraryStore().client().getSong(copy.id)
        void usePlaybackStore().startPreview([song])
      } catch (error) {
        console.error('[duplicates] Failed to load the copy to listen to:', error)
      } finally {
        this.listening = null
      }
    },
    number(value: number): string {
      return formatNumber(value, this.$i18n.locale)
    },
    /** Only for choosing what to search and filtering: without it the
     * search still runs over every library. */
    async loadLibraries() {
      try {
        this.libraries = await listLibraries()
      } catch {
        this.libraries = []
      }
      const known = this.libraries.map((l) => l.id)
      // Every library until the last search says otherwise: a list that
      // does not load must not leave nothing to search.
      if (!this.scopeSet && !this.picked.length) this.picked = known
      // One deleted meanwhile is no longer to be asked for.
      this.picked = this.picked.filter((id) => known.includes(id))
      this.takeScope()
    },
    /** The last search's choice, once both it and the libraries are in.
     * Libraries it took in that were deleted since leave nothing picked
     * rather than every library, which it never searched. */
    takeScope() {
      if (this.scopeSet || !this.list || !this.libraries.length) return
      const scope = this.list.scope
      const known = this.libraries.map((l) => l.id)
      this.picked = scope.all ? known : scope.libraries.filter((id) => known.includes(id))
      this.within = scope.within && this.picked.length > 1
      this.scopeSet = true
    },
    async load() {
      try {
        this.search = await getDuplicateSearch()
        await this.loadList()
      } catch (error) {
        this.failed(error)
      }
      this.followSearch()
    },
    /** The list from its start: a new filter, a search ended. */
    firstPage() {
      void this.loadList()
    },
    async loadList() {
      if (this.closed) return
      const seq = ++this.listSeq
      this.loadingMore = false
      try {
        const list = await listDuplicates({
          kind: this.kind,
          library: this.library,
          words: this.words ?? '',
          offset: 0,
        })
        // An older answer, overtaken by a newer filter.
        if (seq !== this.listSeq || this.closed) return
        this.list = list
        this.takeScope()
        this.groups = []
        this.add(list.groups)
      } catch (error) {
        if (seq === this.listSeq) this.failed(error)
      }
    },
    async loadMore() {
      if (this.closed || this.loadingMore || !this.hasMore) return
      const seq = this.listSeq
      this.loadingMore = true
      try {
        const list = await listDuplicates({
          kind: this.kind,
          library: this.library,
          words: this.words ?? '',
          offset: this.groups.length,
        })
        if (seq !== this.listSeq || this.closed) return
        this.list = { ...list, groups: [] }
        this.add(list.groups)
      } catch (error) {
        if (seq === this.listSeq) this.failed(error)
      } finally {
        if (seq === this.listSeq) this.loadingMore = false
      }
    },
    /** Groups appended, each once: decisions made meanwhile shift the
     * pages under the list. */
    add(groups: DuplicateGroup[]) {
      const known = new Set(this.groups.map((g) => g.id))
      for (const group of groups) {
        if (known.has(group.id)) continue
        this.groups.push(group)
        if (!group.songs.some((s) => s.id === this.keep[group.id])) {
          this.keep[group.id] = group.suggested
        }
      }
    },
    /** A group decided on leaves the list where it is, without reloading
     * what was scrolled past. */
    drop(group: DuplicateGroup) {
      this.groups = this.groups.filter((g) => g.id !== group.id)
      if (this.list) this.list = { ...this.list, total: Math.max(0, this.list.total - 1) }
      delete this.keep[group.id]
    },
    observeWidth() {
      const el = this.$refs.groups as HTMLElement | undefined
      if (!el || this.resizeObserver) return
      this.width = el.clientWidth
      this.resizeObserver = new ResizeObserver(([entry]) => {
        if (entry) this.width = entry.contentRect.width
      })
      this.resizeObserver.observe(el)
    },
    rowStyle(index: number) {
      return {
        paddingTop: index === 0 ? '0px' : `${CARD_GAP}px`,
        gridTemplateColumns: `repeat(${this.columns}, minmax(0, 1fr))`,
      }
    },
    cardProps(group: DuplicateGroup) {
      return {
        group,
        kept: this.keep[group.id] ?? group.suggested,
        listening: this.listening,
        canListen: this.canListen,
        resolving: this.resolving === group.id,
        parting: this.parting === group.id,
        acting: this.acting,
      }
    },
    cardEvents(group: DuplicateGroup) {
      return {
        'update:kept': (id: string) => (this.keep[group.id] = id),
        resolve: () => void this.resolve(group),
        apart: () => void this.keepApart(group),
        listen: (copy: DuplicateCopy) => void this.listen(copy),
        menu: (event: MouseEvent, copy: DuplicateCopy) => void this.openMenu(event, copy),
      }
    },
    followSearch() {
      if (!this.search?.running) {
        this.stopPolling()
        return
      }
      this.timer ??= setInterval(() => void this.poll(), SEARCH_POLL_MS)
    },
    async poll() {
      try {
        const wasRunning = this.search?.running
        this.search = await getDuplicateSearch()
        if (wasRunning && !this.search.running) this.firstPage()
      } catch (error) {
        console.error('[tools] Asking for the duplicate search failed:', error)
      }
      this.followSearch()
    },
    stopPolling() {
      if (this.timer !== null) clearInterval(this.timer)
      this.timer = null
    },
    async startSearch() {
      this.busy = true
      try {
        // As they are now: one deleted since the page opened is refused.
        await this.loadLibraries()
        if (this.libraries.length > 1 && !this.picked.length) return
        // Every library picked is all of them, those added later too.
        const all = this.libraries.length < 2 || this.picked.length === this.libraries.length
        const libraries = all ? [] : this.picked
        this.search = await startDuplicateSearch({
          libraries,
          within: this.within && this.picked.length > 1,
        })
      } catch (error) {
        if (ownLibraryErrorKey(error) === 'running') {
          this.search = await getDuplicateSearch().catch(() => this.search)
        } else {
          this.failed(error)
        }
      } finally {
        this.busy = false
      }
      this.followSearch()
    },
    async stopSearch() {
      this.busy = true
      try {
        this.search = await stopDuplicateSearch()
      } catch (error) {
        this.failed(error)
      } finally {
        this.busy = false
      }
      this.followSearch()
    },
    async keepApart(group: DuplicateGroup) {
      this.parting = group.id
      try {
        await keepDuplicatesApart(group.id)
        this.drop(group)
        if (this.list) this.list = { ...this.list, apart: true }
      } catch (error) {
        // Gone: resolved or kept apart elsewhere.
        if (ownLibraryErrorKey(error) === 'gone') this.drop(group)
        else this.failed(error)
      } finally {
        this.parting = null
      }
    },
    async forgetApart() {
      this.forgetting = true
      try {
        await forgetDuplicatesApart()
      } catch (error) {
        this.failed(error)
        return
      } finally {
        this.forgetting = false
      }
      // They were never in the list: only a search finds them again.
      if (!this.closed) await this.startSearch()
    },
    async resolve(group: DuplicateGroup) {
      this.resolving = group.id
      try {
        await resolveDuplicates(group.id, this.keep[group.id] ?? group.suggested)
        this.drop(group)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        // Resolved elsewhere: gone from the list. The copy chosen went with
        // another group: the list as it is now says how.
        if (key === 'gone') this.drop(group)
        else if (key === 'not_in_group') await this.loadList()
        else this.refused(key, error)
      } finally {
        this.resolving = null
      }
    },
    /** Every group the filter shows, each with its suggested copy or
     * the one picked instead: first the whole list, so the pages do not
     * shift under the decisions; then one decision after another. A group
     * changed since the scan, or whose copies cannot be moved, is skipped,
     * and so is one whose kept copy some account cannot see: that one is
     * the admin's to decide. A scan or measuring starting stops it all. */
    async acceptAll() {
      this.confirmingAll = false
      // Through the component, so the progress shows as it moves.
      this.accepting = { done: 0, total: 0, stopping: false }
      const run = this.accepting
      let skipped = 0
      let outOfReach = 0
      try {
        const picks: [string, string][] = []
        const filter = { kind: this.kind, library: this.library, words: this.words ?? '' }
        let seen = 0
        for (;;) {
          const page = await listDuplicates({ ...filter, offset: seen })
          seen += page.groups.length
          for (const group of page.groups) {
            const keep = this.keep[group.id] ?? group.suggested
            const kept = group.songs.find((copy) => copy.id === keep)
            if (kept?.losingIfKept?.length) outOfReach++
            else picks.push([group.id, keep])
          }
          if (!page.groups.length || seen >= page.total || this.closed) break
        }
        run.total = picks.length
        for (const [id, keep] of picks) {
          if (run.stopping || this.closed) break
          try {
            await resolveDuplicates(id, keep)
            delete this.keep[id]
          } catch (error) {
            const key = ownLibraryErrorKey(error)
            if (key === 'busy' || key === 'running') {
              this.refused(key, error)
              break
            }
            if (key !== 'gone' && key !== 'not_in_group') skipped++
          }
          run.done++
        }
      } catch (error) {
        this.failed(error)
      } finally {
        this.accepting = null
      }
      if (this.closed) return
      // Nothing to accept: only what is left to decide is worth saying.
      if (run.total || !outOfReach)
        this.$emitter.emit('toast', {
          level: 'information',
          title: this.$t('tools.duplicates.title'),
          message: this.$t(
            'tools.duplicates.acceptAllDone',
            { done: this.number(run.done - skipped), skipped: this.number(skipped) },
            skipped ? 2 : 1,
          ),
        })
      if (outOfReach) {
        this.$emitter.emit('toast', {
          level: 'information',
          title: this.$t('tools.duplicates.title'),
          message: this.$t(
            'tools.duplicates.acceptAllLeft',
            { n: this.number(outOfReach) },
            outOfReach,
          ),
        })
      }
      await this.loadList()
    },
    refused(key: string | null, error: unknown) {
      if (this.closed) return
      const known = ['changed', 'busy', 'running', 'move_failed']
      if (!key || !known.includes(key)) {
        this.failed(error)
        return
      }
      this.$emitter.emit('toast', {
        level: 'information',
        title: this.$t('tools.duplicates.title'),
        message: this.$t(`tools.duplicates.refused.${key}`),
      })
    },
    failed(error: unknown) {
      console.error('[tools] Duplicates:', error)
      if (this.closed) return
      this.$emitter.emit('toast', {
        level: 'error',
        title: this.$t('tools.duplicates.title'),
        message: this.$t('tools.duplicates.failed'),
      })
    },
  },
}
</script>

<style scoped>
.dupes__intro {
  max-width: 70ch;
  margin-bottom: 16px;
}

.dupes__search {
  margin-bottom: 16px;
}

.dupes__progress {
  margin-top: 12px;
  font-variant-numeric: tabular-nums;
}

.dupes__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin-top: 12px;
}

.dupes__filters {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
}

.dupes__words {
  width: 100%;
  max-width: 420px;
}

.dupes__scope {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-top: 12px;
}

.dupes__libraries {
  max-width: 420px;
}

.dupes__accept-reach {
  margin-top: 8px;
}

.dupes__total {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 4px 12px;
  margin-bottom: 12px;
}

.dupes__accept-all {
  margin-bottom: 16px;
}

.dupes__accepting {
  margin-bottom: 16px;
}

.dupes__accepting-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 12px;
  margin-top: 8px;
}

.dupes__row {
  display: grid;
  gap: 12px;
  align-items: start;
}
</style>
