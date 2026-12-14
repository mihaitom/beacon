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
      <p v-if="search?.error" class="text-body-small text-error">
        {{ $t('tools.duplicates.searchError', { error: search.error }) }}
      </p>
      <div class="dupes__actions">
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-content-duplicate"
          :disabled="!search"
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
      <v-text-field
        v-model="words"
        :label="$t('tools.duplicates.filter')"
        prepend-inner-icon="mdi-magnify"
        density="compact"
        variant="outlined"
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

        <div v-for="group in list.groups" :key="group.id" class="beacon-panel dupes__group">
          <div class="dupes__group-head">
            <span class="dupes__group-title">{{ titleOf(group) }}</span>
            <span class="text-body-small text-medium-emphasis">
              {{ $t(`tools.duplicates.kinds.${group.kind}`) }}
            </span>
          </div>
          <!-- Picked by its cover: in colour and framed the one kept, the
           - others in grey. A native radio underneath keeps the arrow keys
           - and what a screen reader says. -->
          <div
            role="radiogroup"
            :aria-label="$t('tools.duplicates.keepWhich', { title: titleOf(group) })"
            class="dupes__copies"
          >
            <label
              v-for="copy in group.songs"
              :key="copy.id"
              class="dupes__copy"
              :class="{ 'dupes__copy--kept': keep[group.id] === copy.id }"
              @contextmenu.prevent="openMenu($event, copy)"
            >
              <input
                v-model="keep[group.id]"
                type="radio"
                :name="`keep-${group.id}`"
                :value="copy.id"
                class="dupes__choice"
              />
              <cover-art
                :cover-art-id="copy.id"
                :size="56"
                fallback-icon="mdi-music-note"
                class="dupes__cover"
              />
              <span class="dupes__copy-text">
                <span class="dupes__facts">
                  <span
                    v-for="fact in factsOf(copy, group)"
                    :key="fact.key"
                    class="dupes__fact"
                    :class="{ 'dupes__fact--differs': fact.differs }"
                  >
                    {{ fact.text }}
                  </span>
                  <span v-if="copy.id === group.suggested" class="dupes__suggested">
                    {{ $t('tools.duplicates.suggested') }}
                  </span>
                </span>
                <span class="text-body-small text-medium-emphasis dupes__copy-path">
                  {{ whereOf(copy) }}
                </span>
                <span v-if="marksOf(copy)" class="text-body-small text-medium-emphasis">
                  {{ marksOf(copy) }}
                </span>
              </span>
              <!-- The same excerpt of each copy, so they can be told apart
               - by ear; the queue waits meanwhile. -->
              <v-btn
                icon="mdi-headphones"
                variant="text"
                size="small"
                :loading="listening === copy.id"
                :disabled="!canListen"
                :title="$t('tools.duplicates.listen', { what: whereOf(copy) })"
                :aria-label="$t('tools.duplicates.listen', { what: whereOf(copy) })"
                class="dupes__listen"
                @click.prevent.stop="listen(copy)"
              />
            </label>
          </div>
          <div class="dupes__actions">
            <v-btn
              variant="tonal"
              rounded="pill"
              prepend-icon="mdi-check"
              :loading="resolving === group.id"
              :disabled="acting && resolving !== group.id"
              class="dupes__resolve"
              @click="resolve(group)"
            >
              {{
                $t('tools.duplicates.keep', { n: group.songs.length - 1 }, group.songs.length - 1)
              }}
            </v-btn>
            <v-btn
              variant="text"
              rounded="pill"
              prepend-icon="mdi-call-split"
              :loading="parting === group.id"
              :disabled="acting && parting !== group.id"
              class="dupes__apart"
              @click="keepApart(group)"
            >
              {{ $t('tools.duplicates.apart') }}
            </v-btn>
          </div>
        </div>

        <v-pagination
          v-if="pages > 1"
          v-model="page"
          :length="pages"
          density="comfortable"
          rounded="circle"
          class="dupes__pages"
        />
      </div>
    </Teleport>
    <song-context-menu v-if="menuSong" ref="songMenu" :song="menuSong" />
  </section>
</template>

<script lang="ts">
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import CoverArt from '@/components/library/CoverArt.vue'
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
  ownLibraryErrorKey,
  resolveDuplicates,
  startDuplicateSearch,
  stopDuplicateSearch,
  type DuplicateCopy,
  type DuplicateGroup,
  type DuplicateKind,
  type DuplicateList,
  type DuplicateSearch,
} from '@/services/connect/ownLibrary'
import {
  formatDuration,
  formatSampleRate,
  formatSize,
  formatTimestamp,
} from '@/services/library/songFormat'
import { formatNumber } from '@/services/library/statsFormat'

const SEARCH_POLL_MS = 2000
// What the library answers per page (library/internal/api, duplicatesPage).
const PAGE_SIZE = 20
const FILTER_DELAY_MS = 300

type FactKey = 'format' | 'bitrate' | 'sampleRate' | 'bitDepth' | 'duration' | 'album' | 'library'

interface CopyFact {
  key: FactKey
  text: string
  differs: boolean
}

const FACTS: { key: FactKey; always: boolean }[] = [
  { key: 'format', always: true },
  { key: 'bitrate', always: true },
  { key: 'sampleRate', always: false },
  { key: 'bitDepth', always: false },
  { key: 'duration', always: true },
  { key: 'album', always: false },
  { key: 'library', always: false },
]

function factText(copy: DuplicateCopy, key: FactKey): string | null {
  switch (key) {
    case 'format':
      return copy.suffix.toUpperCase() || null
    case 'bitrate':
      return copy.bitrate ? `${copy.bitrate} kbps` : null
    case 'sampleRate':
      return formatSampleRate(copy.sampleRate)
    case 'bitDepth':
      return copy.bitDepth ? `${copy.bitDepth} bit` : null
    case 'duration':
      return formatDuration(copy.duration)
    case 'album':
      return copy.album || null
    case 'library':
      return copy.library || null
  }
}

/** Compared as shown: two lengths a fraction of a second apart read the
 * same, and are not marked as different. */
function differingFacts(group: DuplicateGroup): Set<FactKey> {
  const keys = FACTS.map((f) => f.key).filter(
    (key) => new Set(group.songs.map((copy) => factText(copy, key))).size > 1,
  )
  return new Set(keys)
}

/**
 * Finding duplicates in Beacon's own library and keeping one copy of each
 * (library/internal/duplicates): a search started by hand, then its groups
 * a page at a time. Keeping a copy moves the others into their library's
 * duplicates folder, never deletes them, and every account's history goes
 * to the one kept.
 */
export default {
  name: 'DuplicatesSection',
  components: { CoverArt, SegmentedControl, SongContextMenu },
  props: {
    /** Where the groups go; left out, they stay here. */
    outputTo: { type: String, default: null },
  },
  data() {
    return {
      search: null as DuplicateSearch | null,
      list: null as DuplicateList | null,
      kind: '' as DuplicateKind | '',
      words: '' as string | null,
      page: 1,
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
      return this.resolving !== null || this.parting !== null || this.forgetting
    },
    kinds(): SegmentedOption[] {
      return [
        { value: '', title: this.$t('tools.duplicates.all') },
        { value: 'exact', title: this.$t('tools.duplicates.kindShort.exact') },
        { value: 'audio', title: this.$t('tools.duplicates.kindShort.audio') },
        { value: 'tags', title: this.$t('tools.duplicates.kindShort.tags') },
      ]
    },
    pages(): number {
      return this.list ? Math.ceil(this.list.total / PAGE_SIZE) : 0
    },
    searchProgress(): number {
      const s = this.search
      return s && s.total ? (s.done / s.total) * 100 : 0
    },
    phaseText(): string {
      const s = this.search
      if (!s || !s.total) return this.$t('tools.duplicates.listing')
      const counts = { done: this.number(s.done), total: this.number(s.total) }
      return this.$t(
        s.phase === 'read' ? 'tools.duplicates.phaseRead' : 'tools.duplicates.phaseCompare',
        counts,
      )
    },
    lastSearch(): string {
      const when = formatTimestamp(this.list?.searchedAt, this.$i18n.locale)
      return when
        ? this.$t('tools.duplicates.lastSearch', { when })
        : this.$t('tools.duplicates.neverSearched')
    },
  },
  watch: {
    kind() {
      this.firstPage()
    },
    words() {
      if (this.filterTimer !== null) clearTimeout(this.filterTimer)
      this.filterTimer = setTimeout(() => this.firstPage(), FILTER_DELAY_MS)
    },
    page() {
      void this.loadList()
    },
  },
  created() {
    void this.load()
  },
  beforeUnmount() {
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
    async load() {
      try {
        this.search = await getDuplicateSearch()
        await this.loadList()
      } catch (error) {
        this.failed(error)
      }
      this.followSearch()
    },
    /** Back to the first page, which the page watcher lists; or lists it
     * again if already there. */
    firstPage() {
      if (this.page !== 1) this.page = 1
      else void this.loadList()
    },
    async loadList() {
      if (this.closed) return
      const seq = ++this.listSeq
      try {
        const list = await listDuplicates({
          kind: this.kind,
          words: this.words ?? '',
          offset: (this.page - 1) * PAGE_SIZE,
        })
        // An older answer, overtaken by a newer filter or page.
        if (seq !== this.listSeq || this.closed) return
        // Resolving the last group of the last page leaves it empty.
        if (!list.groups.length && this.page > 1) {
          this.page -= 1
          return
        }
        this.list = list
        for (const group of list.groups) {
          if (!group.songs.some((s) => s.id === this.keep[group.id])) {
            this.keep[group.id] = group.suggested
          }
        }
      } catch (error) {
        if (seq === this.listSeq) this.failed(error)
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
        this.search = await startDuplicateSearch()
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
        delete this.keep[group.id]
      } catch (error) {
        // Gone: resolved or kept apart elsewhere; the list says so.
        if (ownLibraryErrorKey(error) !== 'gone') this.failed(error)
      } finally {
        this.parting = null
      }
      await this.loadList()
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
        delete this.keep[group.id]
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        // Resolved elsewhere, or the copy chosen went with another group:
        // the list as it is now says so.
        if (key !== 'gone' && key !== 'not_in_group') this.refused(key, error)
      } finally {
        this.resolving = null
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
    titleOf(group: DuplicateGroup): string {
      const first = group.songs.find((s) => s.id === group.suggested) ?? group.songs[0]
      if (!first) return ''
      return first.artist ? `${first.artist} – ${first.title}` : first.title
    },
    /** What tells the copies apart, in the order one picks by. Format,
     * bitrate and length always; the rest only where the copies differ,
     * since a value they share says nothing about which to keep. */
    factsOf(copy: DuplicateCopy, group: DuplicateGroup): CopyFact[] {
      const differing = differingFacts(group)
      return FACTS.flatMap(({ key, always }) => {
        const text = factText(copy, key)
        const differs = differing.has(key)
        return text && (always || differs) ? [{ key, text, differs }] : []
      })
    },
    whereOf(copy: DuplicateCopy): string {
      return [copy.path, formatSize(copy.size)].filter(Boolean).join(' · ')
    },
    marksOf(copy: DuplicateCopy): string {
      return [
        copy.favourites &&
          this.$t('tools.duplicates.favourites', { n: copy.favourites }, copy.favourites),
        copy.ratings && this.$t('tools.duplicates.ratings', { n: copy.ratings }, copy.ratings),
        copy.playlists &&
          this.$t('tools.duplicates.playlists', { n: copy.playlists }, copy.playlists),
      ]
        .filter(Boolean)
        .join(' · ')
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

.dupes__total {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 4px 12px;
  margin-bottom: 12px;
}

.dupes__group {
  margin-bottom: 12px;
}

.dupes__group-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 12px;
  margin-bottom: 8px;
}

.dupes__group-title {
  font-weight: 600;
}

.dupes__copies {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.dupes__copy {
  position: relative;
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 6px 8px;
  margin: 0 -8px;
  border-radius: 10px;
  cursor: pointer;
}

.dupes__copy:hover {
  background: rgba(var(--v-theme-on-surface), 0.04);
}

/* Present for the keyboard and screen readers, shown through the cover. */
.dupes__choice {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}

.dupes__cover {
  flex: none;
  border-radius: 8px;
  outline: 2px solid transparent;
  outline-offset: 2px;
  filter: grayscale(1);
  opacity: 0.55;
  transition:
    filter 0.15s,
    opacity 0.15s,
    outline-color 0.15s;
}

.dupes__copy:hover .dupes__cover {
  opacity: 0.8;
}

.dupes__copy--kept .dupes__cover,
.dupes__copy--kept:hover .dupes__cover {
  filter: none;
  opacity: 1;
  outline-color: rgb(var(--v-theme-primary));
}

.dupes__choice:focus-visible + .dupes__cover {
  outline: 2px dashed rgb(var(--v-theme-primary));
}

.dupes__copy-text {
  display: flex;
  flex: 1;
  min-width: 0;
  flex-direction: column;
  gap: 2px;
}

.dupes__listen {
  flex: none;
}

.dupes__facts {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  column-gap: 6px;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.dupes__fact + .dupes__fact::before {
  content: '·';
  margin-right: 6px;
  font-weight: 400;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* What sets this copy apart from the others in the group. */
.dupes__fact--differs {
  font-weight: 600;
  color: rgb(var(--v-theme-on-surface));
}

.dupes__copy-path {
  overflow-wrap: anywhere;
}

.dupes__suggested {
  margin-left: 6px;
  font-size: 0.75rem;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
}

.dupes__pages {
  margin-top: 8px;
}
</style>
