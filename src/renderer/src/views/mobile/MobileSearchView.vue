<template>
  <v-container fluid>
    <div class="mobile-header">
      <h1 class="page-title mobile-header__title">
        {{ query ? $t('search.resultsFor', { query }) : $t('search.label') }}
      </h1>
    </div>

    <!-- The filters for the results under the top bar's field, kept in view
       - while scrolling. Only the kinds that have matches are offered. -->
    <sticky-filter v-if="query && chips.length > 1">
      <div class="mobile-search__filters" role="group" :aria-label="$t('search.label')">
        <v-btn
          v-for="chip in chips"
          :key="chip.value ?? 'all'"
          class="mobile-search__filter"
          size="small"
          rounded="pill"
          :variant="kind === chip.value ? 'tonal' : 'text'"
          :color="kind === chip.value ? 'primary' : undefined"
          :aria-pressed="kind === chip.value"
          @click="selectKind(chip.value)"
        >
          {{ chip.title }}
          <span v-if="chip.value" class="mobile-search__count">{{ $n(chip.count) }}</span>
        </v-btn>
      </div>
    </sticky-filter>

    <div v-if="kind && query" class="mobile-search__kind">
      <h2 class="section-title">{{ kindTitle }}</h2>
    </div>

    <empty-state v-if="!query" icon="mdi-magnify" :title="$t('search.everythingHint')" />
    <page-loader
      v-else-if="libraryStore.loading && !sections.length && !kindItems.length"
      :label="$t('search.searching')"
    />
    <!-- One kind's every match, from its "show all": as long as a list in
       - the library can be, so virtualized like those. -->
    <div v-else-if="kind" class="mobile-search__list">
      <empty-state
        v-if="!kindItems.length"
        icon="mdi-magnify-close"
        :title="$t('search.noResults', { query })"
        :text="$t('search.noResultsHint')"
      />
      <v-virtual-scroll v-else renderless :items="kindItems" :item-height="MOBILE_ROW_HEIGHT">
        <template #default="{ item }">
          <mobile-song-row
            v-if="kind === 'songs'"
            :key="item.id"
            :song="item as Song"
            @play="playSong(item as Song)"
            @open-actions="openActions(item as Song)"
          />
          <mobile-album-row
            v-else-if="kind === 'albums'"
            :key="`al-${item.id}`"
            :album="item as Album"
            @play="playAlbum(item as Album)"
          />
          <mobile-artist-row
            v-else-if="kind === 'artists'"
            :key="`ar-${item.id}`"
            :artist="item as Artist"
          />
          <mobile-playlist-row
            v-else-if="kind === 'playlists'"
            :key="`pl-${item.id}`"
            :playlist="item as Playlist"
            @play="playPlaylist(item as Playlist)"
          />
          <mobile-radio-row
            v-else
            :key="`st-${item.id}`"
            :station="item as RadioStation"
            @play="playStation(item as RadioStation)"
          />
        </template>
      </v-virtual-scroll>
    </div>
    <template v-else>
      <mobile-search-results
        :sections="sections"
        @show-all="showAll"
        @play-song="playSong"
        @play-album="playAlbum"
        @play-playlist="playPlaylist"
        @play-station="playStation"
        @open-actions="openActions"
      />
      <sonic-search-section
        v-for="sonicKind in SONIC_KINDS"
        :key="sonicKind"
        :kind="sonicKind"
        :query="query"
        :limit="LIMITS.songs"
        compact
        @play-song="playSong"
        @open-actions="openActions"
        @showing="sonicShowing[sonicKind] = $event"
      />
      <empty-state
        v-if="!sections.length && !sonicShowing.sound && !sonicShowing.lyrics"
        icon="mdi-magnify-close"
        :title="$t('search.noResults', { query })"
        :text="$t('search.noResultsHint')"
      />
    </template>

    <mobile-song-action-sheet v-model="actionsOpen" :song="activeSong" />
  </v-container>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useLibraryStore } from '@/stores/library'
import { usePlaybackStore } from '@/stores/playback'
import EmptyState from '@/components/EmptyState.vue'
import PageLoader from '@/components/PageLoader.vue'
import MobileSearchResults from '@/components/mobile/MobileSearchResults.vue'
import MobileSongActionSheet from '@/components/mobile/MobileSongActionSheet.vue'
import MobileAlbumRow from '@/components/mobile/MobileAlbumRow.vue'
import MobileArtistRow from '@/components/mobile/MobileArtistRow.vue'
import MobilePlaylistRow from '@/components/mobile/MobilePlaylistRow.vue'
import MobileRadioRow from '@/components/mobile/MobileRadioRow.vue'
import MobileSongRow from '@/components/mobile/MobileSongRow.vue'
import StickyFilter from '@/components/StickyFilter.vue'
import SonicSearchSection from '@/components/library/SonicSearchSection.vue'
import type { SonicSearchKind } from '@/services/connect/audiomuse'
import { MOBILE_ROW_HEIGHT } from '@/components/mobile/rowMetrics'
import {
  searchEverything,
  type SearchLimits,
  type SearchSection,
  type SearchSources,
} from '@/services/library/searchEverything'
import type { Album, Artist, Playlist, RadioStation, Song } from '@/types/library'

/** Every kind a search covers; a filter chip opens one of them in full. */
type SearchKind = keyof SearchSources
const SEARCH_KINDS: SearchKind[] = ['songs', 'albums', 'artists', 'playlists', 'stations']

interface FilterChip {
  /** null for "all". */
  value: SearchKind | null
  title: string
  count: number
}

/** How many of each kind show before "show all". */
const LIMITS: SearchLimits = {
  artists: 3,
  albums: 4,
  songs: 8,
  playlists: 5,
  stations: 5,
}

const EMPTY_SOURCES: SearchSources = {
  artists: [],
  albums: [],
  songs: [],
  playlists: [],
  stations: [],
}

/** The phone's search page, fed by the app bar's field
 * (MobileTopBarSearch.vue): every kind at once, the best-fitting first. */
export default {
  name: 'MobileSearchView',
  components: {
    EmptyState,
    PageLoader,
    MobileSearchResults,
    MobileSongActionSheet,
    MobileAlbumRow,
    MobileArtistRow,
    MobilePlaylistRow,
    MobileRadioRow,
    MobileSongRow,
    SonicSearchSection,
    StickyFilter,
  },
  data() {
    return {
      MOBILE_ROW_HEIGHT,
      LIMITS,
      SONIC_KINDS: ['sound', 'lyrics'] as SonicSearchKind[],
      // See SearchView.vue's own sonicShowing.
      sonicShowing: { sound: false, lyrics: false } as Record<SonicSearchKind, boolean>,
      actionsOpen: false,
      activeSong: null as Song | null,
    }
  },
  computed: {
    libraryStore() {
      return useLibraryStore()
    },
    hasRadio(): boolean {
      return useAuthStore().capabilities.internetRadio
    },
    query(): string {
      const q = this.$route.query.q
      return typeof q === 'string' ? q.trim() : ''
    },
    kind(): SearchKind | null {
      const kind = this.$route.query.kind
      return SEARCH_KINDS.includes(kind as SearchKind) ? (kind as SearchKind) : null
    },
    kindTitle(): string {
      return this.kind ? this.labelOf(this.kind) : ''
    },
    sources(): SearchSources {
      const store = this.libraryStore
      return {
        artists: store.artists,
        albums: store.albums,
        songs: store.allSongs,
        playlists: store.playlists,
        stations: this.hasRadio ? store.radioStations : [],
      }
    },
    /** The overview's sections, whatever kind is open: the filter chips count
     * from these, so they keep their numbers while a kind is showing. */
    allSections(): SearchSection[] {
      return searchEverything(this.query, this.sources, LIMITS)
    },
    sections(): SearchSection[] {
      if (this.kind) return []
      return this.allSections
    },
    chips(): FilterChip[] {
      const kinds = this.allSections.map((section) => ({
        value: section.kind as SearchKind,
        title: this.labelOf(section.kind as SearchKind),
        count: section.total,
      }))
      return [{ value: null, title: this.$t('playlists.segmentAll'), count: 0 }, ...kinds]
    },
    /** Every match of the one kind, ranked the same way as its section. */
    kindItems(): (Song | Album | Artist | Playlist | RadioStation)[] {
      const kind = this.kind
      if (!kind) return []
      const sources = { ...EMPTY_SOURCES, [kind]: this.sources[kind] }
      const limits = { ...LIMITS, [kind]: Number.POSITIVE_INFINITY }
      const [section] = searchEverything(this.query, sources, limits)
      return (section?.items ?? []) as (Song | Album | Artist | Playlist | RadioStation)[]
    },
  },
  created() {
    const store = this.libraryStore
    void store.fetchAllSongs()
    void store.fetchAlbums()
    void store.fetchArtists()
    void store.fetchPlaylists()
    // Not cached like the others, so asked for only once per session.
    if (this.hasRadio && !store.radioStations.length) void store.fetchRadioStations()
  },
  methods: {
    labelOf(kind: SearchKind): string {
      switch (kind) {
        case 'artists':
          return this.$t('search.artists')
        case 'albums':
          return this.$t('search.albums')
        case 'songs':
          return this.$t('search.songs')
        case 'playlists':
          return this.$t('nav.playlists')
        default:
          return this.$t('nav.radio')
      }
    },
    /** Every match of that kind, as a step back from to the overview. */
    showAll(kind: keyof SearchSources) {
      this.selectKind(kind)
    },
    /** A filter chip: the one kind's full list, or back to every kind. Pushed,
     * so the step back returns to the filter that was showing. */
    selectKind(kind: SearchKind | null) {
      const query = kind ? { q: this.query, kind } : { q: this.query }
      void this.$router.push({ name: 'm-search', query })
    },
    /** One song, not the matches around it - the same rule as the
     * desktop's search page. */
    async playSong(song: Song) {
      await usePlaybackStore().playSongList([song], 0)
    },
    /** Same call the library's album rows make. */
    async playAlbum(album: Album) {
      const full = await this.libraryStore.fetchAlbum(album.id)
      await usePlaybackStore().playSongList(full.songs, 0, false, true)
    },
    /** Same call MobilePlaylistsView.vue makes. */
    async playPlaylist(playlist: Playlist) {
      const full = await this.libraryStore.fetchPlaylist(playlist.id)
      await usePlaybackStore().playSongList(full.songs, 0, false)
    },
    playStation(station: RadioStation) {
      void usePlaybackStore().playRadioStation(station)
    },
    openActions(song: Song) {
      this.activeSong = song
      this.actionsOpen = true
    },
  },
}
</script>

<style scoped>
.mobile-search__kind {
  margin-bottom: 4px;
}

.mobile-search__list {
  display: flex;
  flex-direction: column;
}
</style>
