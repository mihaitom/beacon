<template>
  <div class="tag-overview">
    <div class="tag-overview__top">
      <section class="beacon-panel tag-overview__sum">
        <v-progress-circular
          :model-value="percent"
          :indeterminate="!page && !failure"
          :size="72"
          :width="7"
          color="primary"
          bg-color="rgba(var(--v-theme-on-surface), 0.08)"
          aria-hidden="true"
        >
          <span v-if="page" class="tag-overview__percent">{{ percentText }}</span>
        </v-progress-circular>
        <div class="tag-overview__text">
          <h2 class="text-title-medium" role="status">{{ headline }}</h2>
          <div v-if="page?.albums" class="tag-overview__filters">
            <template v-for="(group, index) in filters" :key="index">
              <div class="tag-overview__kinds">
                <v-chip
                  v-for="{ key, label, count, on } in group"
                  :key="key"
                  :variant="on ? 'flat' : 'tonal'"
                  :color="on ? 'primary' : undefined"
                  :aria-pressed="on"
                  @click="filter(key)"
                >
                  {{ label }}
                  <strong class="tag-overview__count">{{ $n(count) }}</strong>
                </v-chip>
              </div>
              <!-- No filter: they are listed by song, with what was heard. -->
              <div v-if="index === 0 && page.other" class="tag-overview__kinds">
                <v-chip
                  :to="{ name: 'sound-check' }"
                  variant="tonal"
                  prepend-icon="mdi-waveform"
                  append-icon="mdi-chevron-right"
                >
                  {{ $t('tools.overview.soundsOther') }}
                  <strong class="tag-overview__count">{{ $n(page.other) }}</strong>
                </v-chip>
              </div>
            </template>
          </div>
        </div>
      </section>
      <v-row v-show="checkOffered || run || sorting" gap="12" class="tag-overview__status">
        <!-- In the order it is done in: the search goes by what was heard. -->
        <v-col v-show="checkOffered" cols="12" xl>
          <sound-check-panel :waits="next === 'results'" @offered="checkOffered = $event" />
        </v-col>
        <v-col v-if="run" cols="12" xl>
          <tag-bulk-progress :run="run">
            <v-btn
              :variant="next === 'results' ? 'flat' : 'tonal'"
              :color="next === 'results' ? 'primary' : undefined"
              rounded="pill"
              append-icon="mdi-arrow-right"
              :to="results"
            >
              {{ $t('tagging.bulk.show') }}
            </v-btn>
          </tag-bulk-progress>
        </v-col>
        <v-col v-if="sorting" cols="12" xxl>
          <tool-progress
            :title="$t('tools.sort.title')"
            :line="sorting.artist"
            :percent="sorting.state === 'looking' ? (sorting.looked / sorting.total) * 100 : null"
            :bar="sorting.state !== 'stopped'"
          >
            <v-btn
              variant="tonal"
              rounded="pill"
              append-icon="mdi-arrow-right"
              :to="{ name: 'sort-artist' }"
            >
              {{ $t('tagging.bulk.show') }}
            </v-btn>
          </tool-progress>
        </v-col>
      </v-row>
    </div>

    <div class="tag-overview__columns">
      <section class="tag-overview__albums">
        <div class="tag-overview__head">
          <h2 class="section-title">
            {{ $t(`tools.overview.${words ? 'found' : lacks === 'all' ? 'all' : 'title'}`) }}
          </h2>
          <div class="library-filter tag-overview__tools">
            <v-text-field
              v-model="typed"
              :placeholder="$t('tools.overview.search')"
              :aria-label="$t('tools.overview.search')"
              prepend-inner-icon="mdi-magnify"
              variant="solo-filled"
              density="compact"
              rounded="pill"
              flat
              clearable
              hide-details
              class="library-search"
            />
            <template v-if="bulk && albums.length">
              <v-btn v-if="picked.length" variant="text" rounded="pill" @click="ticked = new Set()">
                {{ $t('tagging.bulk.untick') }}
              </v-btn>
              <v-btn
                :color="next === 'search' ? 'primary' : undefined"
                :variant="next === 'search' ? 'flat' : 'tonal'"
                rounded="pill"
                prepend-icon="mdi-tag-search-outline"
                :disabled="loading || writing"
                :loading="searching"
                @click="search"
              >
                {{ $t('tagging.bulk.search', { n: $n(searchCount) }, searchCount) }}
              </v-btn>
            </template>
          </div>
        </div>

        <p v-if="searchFailure" class="text-body-medium text-error" role="alert">
          {{ searchFailure }}
        </p>
        <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
        <ul v-if="albums.length" ref="wall" class="tag-overview__wall">
          <li
            v-for="(album, index) in albums"
            :key="album.id"
            class="tag-overview__tile"
            :class="{ 'tag-overview__tile--picking': picked.length > 0 }"
            @contextmenu.prevent="openMenu($event, album.id)"
          >
            <v-checkbox-btn
              v-if="bulk"
              :model-value="ticked.has(album.id)"
              :aria-label="$t('importing.pick', { name: album.name || $t('tagging.unnamed') })"
              color="primary"
              density="compact"
              class="tag-overview__tick"
              @update:model-value="tick(album.id, !!$event)"
            />
            <router-link
              :to="{ name: 'tag-album', params: { id: album.id } }"
              class="tag-overview__album"
              @click="remember(index)"
            >
              <span class="tag-overview__cover">
                <cover-art
                  :cover-art-id="album.coverArt"
                  size="100%"
                  :fetch-as="COVER_FETCH_SIZE"
                />
              </span>
              <span class="text-body-medium tag-overview__name">{{ album.name }}</span>
              <span class="text-body-small text-medium-emphasis">{{ album.artist }}</span>
              <span v-if="album.lacks.length" class="tag-overview__lacks">
                <v-chip
                  v-for="kind in album.lacks"
                  :key="kind"
                  size="x-small"
                  variant="tonal"
                  color="primary"
                >
                  {{ $t(`tools.overview.lacks.${kind}`) }}
                </v-chip>
              </span>
            </router-link>
          </li>
        </ul>
        <empty-state
          v-else-if="page && !loading && !failure"
          :icon="words ? 'mdi-magnify' : page.other ? 'mdi-waveform' : 'mdi-check-circle-outline'"
          :title="$t(words ? 'tools.overview.noHits' : 'tools.overview.allTidy')"
          :text="nothingHint"
        />
        <v-btn
          v-if="page && albums.length < page.total"
          variant="text"
          rounded="pill"
          class="tag-overview__more"
          :loading="loading"
          @click="load(albums.length)"
        >
          {{ $t('tools.missing.more') }}
        </v-btn>
      </section>
      <div class="tag-overview__beside">
        <section
          v-if="libraries.length || librariesFailure"
          class="beacon-panel tag-overview__rename"
        >
          <p class="text-body-small text-medium-emphasis">{{ $t('tools.rename.last') }}</p>
          <p v-if="librariesFailure" class="text-body-small text-error" role="alert">
            {{ $t('tools.rename.title') }}: {{ librariesFailure }}
          </p>
          <v-menu v-if="libraries.length" location="bottom end">
            <template #activator="{ props: menu }">
              <v-btn
                v-bind="menu"
                variant="tonal"
                rounded="pill"
                prepend-icon="mdi-folder-edit-outline"
                append-icon="mdi-chevron-down"
              >
                {{ $t('tools.rename.title') }}
              </v-btn>
            </template>
            <v-list density="comfortable">
              <v-list-item
                v-for="library in libraries"
                :key="library.id"
                :title="library.name"
                :disabled="running"
                prepend-icon="mdi-folder-music-outline"
                @click="$emitter.emit('renameFiles', { library: library.id, name: library.name })"
              />
              <v-divider />
              <v-list-item
                :title="$t('tools.rename.change')"
                prepend-icon="mdi-cog-outline"
                :to="{ name: 'settings', params: { tab: 'tags' } }"
              />
            </v-list>
          </v-menu>
        </section>
        <tag-history-section />
      </div>
    </div>
    <tag-search-dialog ref="ask" />
    <library-item-menu ref="menu" />
  </div>
</template>

<script lang="ts">
import type { RouteLocationRaw } from 'vue-router'
import EmptyState from '@/components/EmptyState.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import LibraryItemMenu from '@/components/library/LibraryItemMenu.vue'
import type { SortRun } from '@/services/connect/artistSort'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import { isOpen, type BulkRun } from '@/services/connect/tagBulk'
import {
  ALBUM_LACKS,
  describeTagError,
  listAlbumGaps,
  type AlbumFilter,
  type AlbumGap,
  type AlbumGapPage,
  type AlbumLack,
} from '@/services/connect/tagging'
import { useArtistSortStore } from '@/stores/artistSort'
import { useSoundCheckStore } from '@/stores/soundCheck'
import { useTagBulkStore } from '@/stores/tagBulk'
import { useTaggingStore } from '@/stores/tagging'
import SoundCheckPanel from './SoundCheckPanel.vue'
import TagBulkProgress from './TagBulkProgress.vue'
import TagHistorySection from './TagHistorySection.vue'
import TagSearchDialog from './TagSearchDialog.vue'
import ToolProgress from './ToolProgress.vue'

const PAGE = 60
const TYPING_MS = 250
// Whether the last search was for every album. It takes hours, so the results
// are mostly opened later, and are to show then what it was started for.
const EVERY_KEY = 'beacon-tag-bulk-every'
// A tile is 150 to 300 pixels wide.
const COVER_FETCH_SIZE = 320

/** Kept with the entry in the browser's history: how many albums were shown,
 * and which one was opened. */
interface Place {
  shown: number
  opened?: number
}

interface Filter {
  key: AlbumFilter
  label: string
  count: number
  on: boolean
}

/**
 * Tags & files at a glance (docs/plans/tagging.md): how much of the library
 * is complete, the check by sound and the search at MusicBrainz in the order
 * they are done in, the albums that lack something, each a click from the page
 * it is put right on, and what was changed. The search finds the others too.
 *
 * What is filtered by is in the address, so coming back from an album shows
 * the same ones; how far down it was is kept beside it (Place).
 */
export default {
  name: 'TagOverviewSection',
  components: {
    CoverArt,
    EmptyState,
    LibraryItemMenu,
    SoundCheckPanel,
    TagBulkProgress,
    TagHistorySection,
    TagSearchDialog,
    ToolProgress,
  },
  props: {
    /** Whether it is the tool shown: the address is another's otherwise. */
    active: { type: Boolean, default: true },
  },
  emits: { count: (albums: number) => albums >= 0 },
  data() {
    const { lacks, q } = this.$route.query
    return {
      COVER_FETCH_SIZE,
      page: null as AlbumGapPage | null,
      albums: [] as AlbumGap[],
      lacks:
        ([...ALBUM_LACKS, 'all'] as const).find((kind) => kind === lacks) ?? ('' as AlbumFilter),
      typed: (typeof q === 'string' ? q : '') as string | null,
      words: typeof q === 'string' ? q.trim() : '',
      libraries: [] as OwnLibrary[],
      librariesFailure: '',
      loading: false,
      failure: '',
      ticked: new Set<string>(),
      searching: false,
      checkOffered: false,
      every: localStorage.getItem(EVERY_KEY) !== null,
      searchFailure: '',
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
      // Only the last question's answer is shown.
      asked: 0,
      navigating: false,
      unguard: [] as (() => void)[],
    }
  },
  computed: {
    percent(): number {
      if (!this.page) return 0
      const { albums, tidy } = this.page
      // Rounded down: 100 % is for none left.
      return albums ? Math.floor((tidy / albums) * 100) : 100
    },
    percentText(): string {
      return new Intl.NumberFormat(this.$i18n.locale, { style: 'percent' }).format(
        this.percent / 100,
      )
    },
    headline(): string {
      if (!this.page) return this.failure ? '' : this.$t('common.loading')
      const { albums, tidy } = this.page
      return this.$t(
        'tools.overview.tidy',
        { tidy: this.$n(tidy), albums: this.$n(albums) },
        albums,
      )
    },
    kinds(): { key: AlbumLack; count: number }[] {
      const counts = this.page?.lacks ?? {}
      return ALBUM_LACKS.map((key) => ({ key, count: counts[key] ?? 0 })).filter(
        ({ key, count }) => count > 0 || key === this.lacks,
      )
    },
    /** Which albums at all, then what one of them lacks. */
    filters(): Filter[][] {
      if (!this.page) return []
      const { albums, tidy } = this.page
      const every = {
        key: 'all' as const,
        label: this.$t('tools.overview.all'),
        count: albums,
        on: this.lacks === 'all',
      }
      const incomplete = {
        key: '' as const,
        label: this.$t('tools.overview.incomplete'),
        count: albums - tidy,
        on: !this.lacks && !this.words,
      }
      const single = this.kinds.map(({ key, count }) => ({
        key,
        label: this.$t(`tools.overview.lacks.${key}`),
        count,
        on: key === this.lacks,
      }))
      return [this.bulk ? [every, incomplete] : [incomplete], single].filter(({ length }) => length)
    },
    /** Whether the library can search for many albums at once. */
    bulk(): boolean {
      return useTagBulkStore().supported
    },
    /** An artist's albums being sorted. The result belongs to the artist's
     * page and what was written to the history, so neither is shown here. */
    sorting(): SortRun | null {
      const run = useArtistSortStore().run as SortRun | null
      return run?.state === 'ready' ? null : run
    },
    run(): BulkRun | null {
      return useTagBulkStore().run as BulkRun | null
    },
    checking(): boolean {
      return !!useSoundCheckStore().status?.running
    },
    /** The one button that stands out, none while something runs that comes
     * before it. */
    next(): 'results' | 'check' | 'search' | '' {
      const { run } = this
      if (run && run.state !== 'ready') return ''
      if (run?.albums.some(isOpen)) return 'results'
      if (this.checking) return ''
      return this.checkOffered && !useSoundCheckStore().status?.checked ? 'check' : 'search'
    },
    /** Under an empty list: complete is not yet right. */
    nothingHint(): string {
      const other = this.words ? 0 : (this.page?.other ?? 0)
      return other
        ? this.$t('tools.overview.butOther', { n: this.$n(other) }, other)
        : this.$t('tools.overview.searchHint')
    },
    writing(): boolean {
      return useTagBulkStore().writing
    },
    /** Tidy albums only have something to change where all is matched. */
    results(): RouteLocationRaw {
      return { name: 'tag-bulk', query: this.every ? { mode: 'all' } : {} }
    },
    picked(): AlbumGap[] {
      return this.albums.filter(({ id }) => this.ticked.has(id))
    },
    /** Those ticked, else all that are found, also those not listed yet. */
    searchCount(): number {
      return this.picked.length || (this.page?.total ?? 0)
    },
    running(): boolean {
      return !!useTaggingStore().running
    },
  },
  watch: {
    // Another tool's tab or a link to this page leaves the filter out.
    $route() {
      this.writeAddress()
    },
    active() {
      this.writeAddress()
    },
    /** What it found counts here too. */
    checking(now: boolean) {
      if (!now) this.reload()
    },
    typed(text: string | null) {
      clearTimeout(this.timer)
      this.timer = setTimeout(() => {
        const words = (text ?? '').trim()
        if (words === this.words) return
        this.words = words
        this.lacks = ''
        this.show()
      }, TYPING_MS)
    },
  },
  created() {
    useTagBulkStore().watch()
    useArtistSortStore().watch()
    this.unguard = [
      this.$router.beforeEach(() => void (this.navigating = true)),
      this.$router.afterEach(() => void (this.navigating = false)),
    ]
    void this.restore()
    listLibraries()
      .then((libraries) => (this.libraries = libraries))
      .catch((error) => (this.librariesFailure = describeTagError(error, this.$t)))
  },
  mounted() {
    this.$emitter.on('tagsChanged', this.reload)
  },
  beforeUnmount() {
    useTagBulkStore().unwatch()
    useArtistSortStore().unwatch()
    this.$emitter.off('tagsChanged', this.reload)
    clearTimeout(this.timer)
    for (const stop of this.unguard) stop()
    this.asked += 1
  },
  methods: {
    openMenu(event: MouseEvent, album: string): void {
      void (this.$refs.menu as InstanceType<typeof LibraryItemMenu>).openAlbum(event, album)
    },
    filter(kind: AlbumFilter): void {
      clearTimeout(this.timer)
      const single = kind !== '' && kind !== 'all'
      if (!single) this.typed = ''
      this.words = (this.typed ?? '').trim()
      this.lacks = single && this.lacks === kind ? '' : kind
      this.show()
    },
    tick(id: string, on: boolean): void {
      const ticked = new Set(this.ticked)
      if (on) ticked.add(id)
      else ticked.delete(id)
      this.ticked = ticked
    },
    /** Another search takes the place of what the last one found. */
    whatIsLost(): string[] {
      const { run } = this
      const open = run?.albums.filter(isOpen).length ?? 0
      return [
        open ? this.$t('tagging.bulk.replace.text', { n: this.$n(open) }, open) : '',
        run?.undoable ? this.$t('tagging.bulk.onlySingly') : '',
      ].filter(Boolean)
    },
    async search(): Promise<void> {
      // What was on the button, whatever is typed or ticked meanwhile.
      const albums = this.picked.map(({ id }) => id)
      const every = this.lacks === 'all'
      const target = albums.length ? { albums } : { lacks: this.lacks, q: this.words }
      if (this.searching) return
      const ask = this.$refs.ask as InstanceType<typeof TagSearchDialog>
      const listen = await ask.ask(this.searchCount, this.whatIsLost())
      if (listen === null) return
      this.searching = true
      this.searchFailure = ''
      try {
        await useTagBulkStore().search(target, listen)
        this.ticked = new Set()
        this.every = every
        if (every) localStorage.setItem(EVERY_KEY, '1')
        else localStorage.removeItem(EVERY_KEY)
        await this.$router.push(this.results)
      } catch (error) {
        this.searchFailure = describeTagError(error, this.$t)
      } finally {
        this.searching = false
      }
    },
    show(): void {
      this.ticked = new Set()
      this.writeAddress()
      void this.load()
    },
    /** Not while on the way to another page: that would call it off. */
    writeAddress(): void {
      const { name, query: now } = this.$route
      if (!this.active || this.navigating || name !== 'tools') return
      const query = {
        ...(this.lacks ? { lacks: this.lacks } : {}),
        ...(this.words ? { q: this.words } : {}),
      }
      if ((now.lacks ?? '') === this.lacks && (now.q ?? '') === this.words) return
      void this.$router.replace({ query })
    },
    remember(opened?: number): void {
      if (!this.active || this.navigating || this.$route.name !== 'tools') return
      const place: Place = { shown: this.albums.length, opened }
      window.history.replaceState({ ...window.history.state, tagOverview: place }, '')
    },
    /** As it was left: as many albums, at the one that was opened. That one
     * may be tidy by now, and the next is in its place. */
    async restore(): Promise<void> {
      const place = window.history.state?.tagOverview as Place | undefined
      await this.load(0, Math.max(PAGE, place?.shown ?? 0))
      if (place?.opened === undefined) return
      await this.$nextTick()
      const tiles = (this.$refs.wall as HTMLElement | undefined)?.children
      tiles?.[Math.min(place.opened, tiles.length - 1)]?.scrollIntoView({ block: 'nearest' })
    },
    reload(): void {
      void this.load(0, Math.max(PAGE, this.albums.length))
    },
    async load(offset = 0, limit = PAGE): Promise<void> {
      const asked = ++this.asked
      this.loading = true
      try {
        const page = await listAlbumGaps({
          lacks: this.lacks,
          q: this.words,
          offset,
          limit,
        })
        if (asked !== this.asked) return
        const known = new Set(offset ? this.albums.map(({ id }) => id) : [])
        const more = page.found.filter(({ id }) => !known.has(id))
        this.albums = offset ? [...this.albums, ...more] : more
        this.page = page
        this.failure = ''
        this.remember()
        this.$emit('count', page.open ?? page.albums - page.tidy)
      } catch (error) {
        if (asked === this.asked) this.failure = describeTagError(error, this.$t)
      } finally {
        if (asked === this.asked) this.loading = false
      }
    },
  },
}
</script>

<style scoped>
.tag-overview {
  display: flex;
  flex-direction: column;
  gap: 28px;
}

.tag-overview__top {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

/* As high as the one beside it. */
.tag-overview__status > .v-col {
  display: grid;
}

.tag-overview__status :deep(.tool-progress) {
  flex: 1 1 auto;
  justify-content: center;
  padding-block: 12px;
}

.tag-overview__sum {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 22px;
  padding: 14px 20px;
}

.tag-overview__percent {
  color: rgb(var(--v-theme-on-surface));
  font-size: 1.05rem;
  font-weight: 700;
}

.tag-overview__text {
  display: flex;
  flex: 1 1 320px;
  flex-direction: column;
  gap: 8px;
}

.tag-overview__kinds,
.tag-overview__lacks {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tag-overview__filters {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 12px;
}

.tag-overview__kinds + .tag-overview__kinds {
  padding-inline-start: 12px;
  border-inline-start: 1px solid rgba(var(--v-theme-on-surface), 0.2);
}

.tag-overview__filters > :last-child {
  flex: 1 1 0;
  min-width: 260px;
}

.tag-overview__count {
  margin-inline-start: 6px;
}

.tag-overview__columns {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(320px, 24cqi);
  gap: 32px;
  align-items: start;
}

.tag-overview__beside {
  display: flex;
  flex-direction: column;
  gap: 28px;
  min-width: 0;
}

.tag-overview__rename {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;
}

.tag-overview__albums {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-overview__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 24px;
}

.tag-overview__tools {
  flex: 1 1 420px;
  justify-content: flex-end;
}

.tag-overview__tile {
  position: relative;
}

/* Out of the way until somebody is about to tick, or has begun to. */
.tag-overview__tick {
  position: absolute;
  z-index: 1;
  top: 6px;
  left: 6px;
  border-radius: 6px;
  background: rgba(var(--v-theme-surface), 0.85);
  opacity: 0;
}

.tag-overview__tile:hover .tag-overview__tick,
.tag-overview__tile--picking .tag-overview__tick,
.tag-overview__tick:focus-within {
  opacity: 1;
}

@media (hover: none) {
  .tag-overview__tick {
    opacity: 1;
  }
}

.tag-overview__wall {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 24px 18px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.tag-overview__album {
  display: flex;
  flex-direction: column;
  gap: 2px;
  border-radius: 8px;
  color: inherit;
  text-decoration: none;
}

.tag-overview__album:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 4px;
}

.tag-overview__cover {
  aspect-ratio: 1;
  margin-bottom: 6px;
  transition: transform 0.15s ease;
}

/* CoverFrame takes its icon from a size in pixels, which this one has not. */
.tag-overview__cover :deep(.cover-art-fallback .v-icon) {
  font-size: 56px !important;
}

.tag-overview__album:hover .tag-overview__cover {
  transform: translateY(-3px);
}

.tag-overview__name {
  font-weight: 600;
  overflow-wrap: anywhere;
}

.tag-overview__lacks {
  gap: 4px;
  margin-top: 4px;
}

.tag-overview__more {
  align-self: center;
}

@media (prefers-reduced-motion: reduce) {
  .tag-overview__cover {
    transition: none;
  }
}

/* Measured on the tools page. */
@container (max-width: 999px) {
  .tag-overview__filters {
    flex-direction: column;
  }

  .tag-overview__kinds + .tag-overview__kinds {
    padding: 10px 0 0;
    border-block-start: 1px solid rgba(var(--v-theme-on-surface), 0.2);
    border-inline-start: 0;
  }

  .tag-overview__columns {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
