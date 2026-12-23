<template>
  <div class="tag-overview">
    <section class="beacon-panel tag-overview__sum">
      <v-progress-circular
        :model-value="percent"
        :indeterminate="!page && !failure"
        :size="96"
        :width="8"
        color="primary"
        bg-color="rgba(var(--v-theme-on-surface), 0.08)"
        aria-hidden="true"
      >
        <span v-if="page" class="tag-overview__percent">{{ percentText }}</span>
      </v-progress-circular>
      <div class="tag-overview__text">
        <h2 class="text-title-medium" role="status">{{ headline }}</h2>
        <div v-if="kinds.length" class="tag-overview__kinds">
          <v-chip
            v-for="kind in kinds"
            :key="kind.key"
            :variant="kind.key === lacks ? 'flat' : 'tonal'"
            :color="kind.key === lacks ? 'primary' : undefined"
            :aria-pressed="kind.key === lacks"
            @click="filter(kind.key)"
          >
            {{ $t(`tools.overview.lacks.${kind.key}`) }}
            <strong class="tag-overview__count">{{ $n(kind.count) }}</strong>
          </v-chip>
        </div>
      </div>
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

    <div class="tag-overview__columns">
      <section class="tag-overview__albums">
        <div class="tag-overview__head">
          <h2 class="section-title">
            {{ $t(words ? 'tools.overview.found' : 'tools.overview.title') }}
          </h2>
          <v-text-field
            v-model="typed"
            :placeholder="$t('tools.overview.search')"
            :aria-label="$t('tools.overview.search')"
            prepend-inner-icon="mdi-magnify"
            variant="solo-filled"
            density="compact"
            flat
            clearable
            hide-details
            class="tag-overview__search"
          />
        </div>

        <p v-if="failure" class="text-body-medium text-error" role="alert">{{ failure }}</p>
        <ul v-if="albums.length" ref="wall" class="tag-overview__wall">
          <li v-for="(album, index) in albums" :key="album.id">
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
          :icon="words ? 'mdi-magnify' : 'mdi-check-circle-outline'"
          :title="$t(words ? 'tools.overview.noHits' : 'tools.overview.allTidy')"
          :text="$t('tools.overview.searchHint')"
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
      <tag-history-section class="tag-overview__history" />
    </div>
  </div>
</template>

<script lang="ts">
import EmptyState from '@/components/EmptyState.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import { listLibraries, type OwnLibrary } from '@/services/connect/ownLibrary'
import {
  ALBUM_LACKS,
  describeTagError,
  listAlbumGaps,
  type AlbumGap,
  type AlbumGapPage,
  type AlbumLack,
} from '@/services/connect/tagging'
import { useTaggingStore } from '@/stores/tagging'
import TagHistorySection from './TagHistorySection.vue'

const PAGE = 60
const TYPING_MS = 250
// A tile is 150 to 300 pixels wide.
const COVER_FETCH_SIZE = 320

/** Kept with the entry in the browser's history: how many albums were shown,
 * and which one was opened. */
interface Place {
  shown: number
  opened?: number
}

/**
 * Tags & files at a glance (docs/plans/tagging.md): how much of the library
 * is complete, the albums that lack something, each a click from the page it
 * is put right on, and what was changed. The search finds the others too.
 *
 * What is filtered by is in the address, so coming back from an album shows
 * the same ones; how far down it was is kept beside it (Place).
 */
export default {
  name: 'TagOverviewSection',
  components: { CoverArt, EmptyState, TagHistorySection },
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
      lacks: ALBUM_LACKS.find((kind) => kind === lacks) ?? ('' as AlbumLack | ''),
      typed: (typeof q === 'string' ? q : '') as string | null,
      words: typeof q === 'string' ? q.trim() : '',
      libraries: [] as OwnLibrary[],
      librariesFailure: '',
      loading: false,
      failure: '',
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
    this.$emitter.off('tagsChanged', this.reload)
    clearTimeout(this.timer)
    for (const stop of this.unguard) stop()
    this.asked += 1
  },
  methods: {
    filter(kind: AlbumLack): void {
      clearTimeout(this.timer)
      this.words = (this.typed ?? '').trim()
      this.lacks = this.lacks === kind ? '' : kind
      this.show()
    },
    show(): void {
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
        this.$emit('count', page.albums - page.tidy)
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

.tag-overview__sum {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 16px 28px;
  padding: 22px 26px;
}

.tag-overview__percent {
  color: rgb(var(--v-theme-on-surface));
  font-size: 1.35rem;
  font-weight: 700;
}

.tag-overview__text {
  display: flex;
  flex: 1 1 320px;
  flex-direction: column;
  gap: 12px;
}

.tag-overview__kinds,
.tag-overview__lacks {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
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

.tag-overview__search {
  flex: 0 1 300px;
  min-width: 200px;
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
  .tag-overview__columns {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
