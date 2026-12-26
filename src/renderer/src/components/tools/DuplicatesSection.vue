<template>
  <section class="dupes">
    <tool-progress
      v-if="search?.running"
      :title="$t('tools.duplicates.searching')"
      :line="phaseText"
      :percent="search.total ? searchProgress : null"
    >
      <v-btn
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-stop"
        :disabled="busy"
        @click="stopSearch"
      >
        {{ $t('tools.duplicates.stop') }}
      </v-btn>
    </tool-progress>

    <tool-head v-else :text="$t('tools.duplicates.intro')">
      <template #status>
        <p class="text-body-small text-medium-emphasis">
          {{ [lastSearch, scopeText].filter(Boolean).join(' · ') }}
        </p>
        <p v-if="waiting" class="text-body-small text-medium-emphasis">{{ waiting }}</p>
        <p v-if="search?.error" class="text-body-small text-error">
          {{ $t('tools.duplicates.searchError', { error: search.error }) }}
        </p>
      </template>
      <!-- Filled only while there is nothing yet to decide on. -->
      <v-btn
        color="primary"
        :variant="list?.total ? 'tonal' : 'flat'"
        rounded="pill"
        prepend-icon="mdi-magnify"
        :disabled="!search || (libraries.length > 1 && !picked.length)"
        :loading="busy"
        @click="startSearch"
      >
        {{ $t(list?.searchedAt ? 'tools.duplicates.searchAgain' : 'tools.duplicates.search') }}
      </v-btn>
      <!-- A copy in a second library is often there on purpose: libraries
         - are how songs are given to some accounts and not others. -->
      <template v-if="libraries.length > 1" #options>
        <div class="dupes__scope">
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
      </template>
    </tool-head>

    <template v-if="list && showList">
      <div v-if="list.total || filtered" class="library-filter">
        <v-text-field
          v-model="words"
          :placeholder="$t('tools.duplicates.filter')"
          :aria-label="$t('tools.duplicates.filter')"
          prepend-inner-icon="mdi-magnify"
          density="compact"
          variant="solo-filled"
          rounded="pill"
          flat
          hide-details
          clearable
          class="library-search dupes__words"
        />
        <segmented-control
          v-model="kind"
          :options="kinds"
          :label="$t('tools.duplicates.kind')"
          dense
          class="dupes__kinds"
        />
        <v-select
          v-if="libraries.length > 1"
          v-model="library"
          :items="libraryFilter"
          :aria-label="$t('tools.missing.library')"
          prepend-inner-icon="mdi-folder-music-outline"
          density="compact"
          variant="solo-filled"
          rounded="pill"
          flat
          hide-details
          class="library-search"
        />
        <div class="library-controls">
          <span class="text-body-small text-medium-emphasis">
            {{ $t('tools.duplicates.groups', { n: number(list.total) }, list.total) }}
          </span>
          <v-btn
            v-if="list.total && !accepting"
            color="primary"
            variant="flat"
            rounded="pill"
            prepend-icon="mdi-check-all"
            :disabled="acting"
            :loading="counting"
            @click="acceptAll"
          >
            {{ $t('tools.duplicates.acceptAll') }}
          </v-btn>
        </div>
      </div>

      <tool-progress
        v-if="accepting"
        :title="$t('tools.duplicates.acceptAll')"
        :line="
          $t('tools.duplicates.acceptAllProgress', {
            done: number(accepting.done),
            total: number(accepting.total),
          })
        "
        :percent="accepting.total ? (accepting.done / accepting.total) * 100 : null"
      >
        <v-btn
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-stop"
          :disabled="accepting.stopping"
          @click="stopAccepting"
        >
          {{ $t('tools.duplicates.acceptAllStop') }}
        </v-btn>
      </tool-progress>

      <div v-show="list.total">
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
      <empty-state
        v-if="!list.total"
        :icon="filtered ? 'mdi-magnify' : 'mdi-check-circle-outline'"
        :title="$t(filtered ? 'tools.duplicates.noHits' : 'tools.duplicates.none')"
      />
      <v-btn
        v-if="list.apart"
        variant="text"
        rounded="pill"
        prepend-icon="mdi-restore"
        :loading="forgetting"
        :disabled="acting"
        class="dupes__forget-apart"
        @click="forgetApart"
      >
        {{ $t('tools.duplicates.forgetApart') }}
      </v-btn>
    </template>
    <ask-dialog ref="ask" />
    <song-context-menu v-if="menuSong" ref="songMenu" :song="menuSong" />
  </section>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import EmptyState from '@/components/EmptyState.vue'
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import InfiniteScrollTrigger from '@/components/InfiniteScrollTrigger.vue'
import DuplicateGroupCard from './DuplicateGroupCard.vue'
import ToolHead from './ToolHead.vue'
import ToolProgress from './ToolProgress.vue'
import SongContextMenu from '@/components/library/SongContextMenu.vue'
import type { Song } from '@/types/library'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import { isCalledOff, useTurnsStore } from '@/stores/turns'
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
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { formatTimestamp } from '@/services/library/songFormat'
import { formatNumber } from '@/services/library/statsFormat'

const SEARCH_POLL_MS = 2000
const FILTER_DELAY_MS = 300

// A card's least width; as many as fit sit side by side.
const CARD_MIN_WIDTH = 620
const CARD_GAP = 12
// The surest first.
const KINDS: readonly DuplicateKind[] = ['exact', 'audio', 'tags', 'sound']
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
  components: {
    AskDialog,
    DuplicateGroupCard,
    EmptyState,
    InfiniteScrollTrigger,
    SegmentedControl,
    SongContextMenu,
    ToolHead,
    ToolProgress,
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
      /** Before asking which kinds to accept. */
      counting: false,
      busy: false,
      resolving: null as string | null,
      parting: null as string | null,
      forgetting: false,
      timer: null as ReturnType<typeof setInterval> | null,
      filterTimer: null as ReturnType<typeof setTimeout> | null,
      /** Counts the lists asked for: only the last one asked is shown. */
      listSeq: 0,
      closed: false,
      /** Calls off the decision that waits while all are accepted. */
      stopWaiting: () => {},
      /** The copy whose excerpt is being fetched. */
      listening: null as string | null,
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
    filtered(): boolean {
      return !!(this.kind || this.words || this.library)
    },
    /** One decision at a time: both change the list. */
    acting(): boolean {
      return this.resolving !== null || this.parting !== null || this.forgetting || !!this.accepting
    },
    kinds(): SegmentedOption[] {
      return [
        { value: '', title: this.$t('tools.duplicates.all') },
        ...KINDS.map((value) => ({
          value,
          title: this.$t(`tools.duplicates.kindShort.${value}`),
        })),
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
      if (!this.filtered) this.$emit('count', total ?? 0)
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
      // The list comes back as a new element after a search.
      this.resizeObserver?.disconnect()
      this.resizeObserver = null
      void this.$nextTick(() => this.observeWidth())
    },
  },
  created() {
    void this.load()
    void this.loadLibraries()
  },
  mounted() {
    this.$emitter.on('duplicatesChanged', this.load)
    this.observeWidth()
  },
  beforeUnmount() {
    this.$emitter.off('duplicatesChanged', this.load)
    this.resizeObserver?.disconnect()
    this.closed = true
    this.stopWaiting()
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
        if (!group.songs.some((s) => s.id === this.keep[group.id]))
          this.keep[group.id] = group.suggested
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
        'update:kept': (id: string) => {
          this.keep[group.id] = id
        },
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
        const keep = this.keep[group.id] ?? group.suggested
        await useTurnsStore().take(this.nameOf(group), (turn) =>
          resolveDuplicates(group.id, keep, turn),
        )
        this.drop(group)
      } catch (error) {
        if (isCalledOff(error)) return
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
    nameOf(group: DuplicateGroup): string {
      const song = group.songs.find(({ id }) => id === group.suggested) ?? group.songs[0]
      return song?.title || this.$t('tools.duplicates.title')
    },
    /** Which kinds to accept, of those the filter shows, null when called off
     * or when they could not be counted. */
    async askKinds(): Promise<DuplicateKind[] | null> {
      const filter = { library: this.library, words: this.words ?? '' }
      this.counting = true
      let found: { kind: DuplicateKind; count: number }[]
      try {
        found = (
          await Promise.all(
            (this.kind ? [this.kind] : KINDS).map(async (kind) => ({
              kind,
              count: (await listDuplicates({ ...filter, kind })).total,
            })),
          )
        ).filter(({ count }) => count > 0)
      } catch (error) {
        this.failed(error)
        return null
      } finally {
        this.counting = false
      }
      if (this.closed) return null
      if (!found.length) {
        await this.loadList()
        return null
      }
      const picked = await (this.$refs.ask as InstanceType<typeof AskDialog>).pick({
        options: found.map(({ kind, count }) => ({
          value: kind,
          label: this.$t(`tools.duplicates.kindShort.${kind}`),
          count: this.$t('tools.duplicates.groups', { n: this.number(count) }, count),
        })),
        ask: (kinds) => {
          const n = found.reduce((sum, f) => sum + (kinds.includes(f.kind) ? f.count : 0), 0)
          return {
            title: this.$t('tools.duplicates.acceptAllTitle'),
            lines: [
              n ? this.$t('tools.duplicates.acceptAllText', { n: this.number(n) }, n) : '',
              this.libraries.length > 1 ? this.$t('tools.duplicates.acceptAllReach') : '',
              kinds.includes('sound') ? this.$t('tools.duplicates.acceptAllSound') : '',
            ].filter(Boolean),
            confirm: this.$t('tools.duplicates.acceptAll'),
            cancel: this.$t('common.cancel'),
          }
        },
      })
      return picked && KINDS.filter((kind) => picked.includes(kind))
    },
    /** Every group the filter shows, of the kinds agreed to, each with its suggested copy or
     * the one picked instead: first the whole list, so the pages do not
     * shift under the decisions; then one decision after another. A group
     * changed since the scan, or whose copies cannot be moved, is skipped,
     * and so is one whose kept copy some account cannot see: that is
     * the admin's to decide. While a scan or another change is at the files
     * it waits; called off there, it stops as with the button. */
    async acceptAll() {
      const kinds = await this.askKinds()
      if (!kinds?.length || this.closed) return
      // Through the component, so the progress shows as it moves.
      this.accepting = { done: 0, total: 0, stopping: false }
      const stop = new AbortController()
      this.stopWaiting = () => stop.abort()
      const run = this.accepting
      let skipped = 0
      let outOfReach = 0
      // As it was when asked, whatever is typed meanwhile.
      const filter = { library: this.library, words: this.words ?? '' }
      try {
        const picks: [string, string][] = []
        for (const kind of kinds) {
          let seen = 0
          for (;;) {
            const page = await listDuplicates({ ...filter, kind, offset: seen })
            seen += page.groups.length
            for (const group of page.groups) {
              const keep = this.keep[group.id] ?? group.suggested
              const kept = group.songs.find((copy) => copy.id === keep)
              if (kept?.losingIfKept?.length) outOfReach++
              else picks.push([group.id, keep])
            }
            if (!page.groups.length || seen >= page.total || this.closed) break
          }
        }
        run.total = picks.length
        for (const [id, keep] of picks) {
          if (run.stopping || this.closed) break
          try {
            await useTurnsStore().take(
              this.$t('tools.duplicates.acceptAll'),
              (turn) => resolveDuplicates(id, keep, turn),
              { signal: stop.signal },
            )
            delete this.keep[id]
          } catch (error) {
            if (isCalledOff(error)) break
            if (isOutcomeUnknown(error)) throw error
            const key = ownLibraryErrorKey(error)
            if (key !== 'gone' && key !== 'not_in_group') skipped++
          }
          run.done++
        }
      } catch (error) {
        this.failed(error)
      } finally {
        this.accepting = null
        this.stopWaiting = () => {}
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
    stopAccepting() {
      if (this.accepting) this.accepting.stopping = true
      this.stopWaiting()
    },
    refused(key: string | null, error: unknown) {
      if (this.closed) return
      const known = ['changed', 'move_failed']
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
.dupes {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.dupes__scope {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 24px;
}

.dupes__libraries {
  flex: 0 1 420px;
}

.dupes__kinds {
  flex-wrap: wrap;
}

.dupes__kinds :deep(.segmented__option) {
  padding-inline: 12px;
  white-space: nowrap;
}

.dupes__forget-apart {
  align-self: center;
}

.dupes__row {
  display: grid;
  gap: 12px;
  align-items: start;
}
</style>
