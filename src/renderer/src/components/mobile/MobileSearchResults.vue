<template>
  <div class="mobile-search-results">
    <!-- A handful of each kind rather than every match: this is for
       - landing on the one thing being looked for, and a section that runs
       - long pushes the next kind off the screen. "Show all" is the
       - library's own list for that kind, filtered by the same term. -->
    <section v-for="section in sections" :key="section.kind" class="mobile-search-results__section">
      <div class="mobile-search-results__head">
        <h2 class="section-title mobile-search-results__title">{{ titleOf(section.kind) }}</h2>
        <v-btn
          v-if="hasOwnList(section.kind) && section.total > section.items.length"
          variant="text"
          size="small"
          color="primary"
          @click="$emit('show-all', section.kind)"
        >
          {{ $t('library.showAllMatches', { count: $n(section.total) }) }}
        </v-btn>
      </div>

      <!-- Bands and albums scroll sideways: a row of covers takes a
       - screenful however many match, and the songs below stay a list. -->
      <v-slide-group v-if="section.kind === 'artists'" class="mobile-search-results__shelf">
        <div
          v-for="artist in section.items"
          :key="artist.id"
          class="mobile-search-results__shelf-item"
        >
          <mobile-cover-tile
            :title="artist.name"
            :to="`/m/artists/${artist.id}`"
            :cover-art-id="artist.coverArtId"
            :image-url="artist.imageUrl"
            fallback-icon="mdi-account-music"
            round
          />
        </div>
      </v-slide-group>
      <v-slide-group v-else-if="section.kind === 'albums'" class="mobile-search-results__shelf">
        <div
          v-for="album in section.items"
          :key="album.id"
          class="mobile-search-results__shelf-item"
        >
          <mobile-cover-tile
            :title="album.name"
            :subtitle="album.artist"
            :to="`/m/albums/${album.id}`"
            :cover-art-id="album.coverArtId"
            fallback-icon="mdi-album"
            playable
            @play="$emit('play-album', album)"
          />
        </div>
      </v-slide-group>
      <template v-else-if="section.kind === 'songs'">
        <mobile-song-row
          v-for="song in section.items"
          :key="song.id"
          :song="song"
          @play="$emit('play-song', song)"
          @open-actions="$emit('open-actions', song)"
        />
      </template>
      <template v-else-if="section.kind === 'playlists'">
        <mobile-playlist-row
          v-for="playlist in section.items"
          :key="playlist.id"
          :playlist="playlist"
          @play="$emit('play-playlist', playlist)"
        />
      </template>
      <template v-else>
        <!-- Play only: editing and deleting a station belong to the Radio
           - page, not to a search result. -->
        <mobile-radio-row
          v-for="station in section.items"
          :key="station.id"
          :station="station"
          @play="$emit('play-station', station)"
        />
      </template>
    </section>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import MobileCoverTile from './MobileCoverTile.vue'
import MobilePlaylistRow from './MobilePlaylistRow.vue'
import MobileRadioRow from './MobileRadioRow.vue'
import MobileSongRow from './MobileSongRow.vue'
import type { SearchSection, SearchSources } from '@/services/library/searchEverything'

export default {
  name: 'MobileSearchResults',
  components: {
    MobileCoverTile,
    MobilePlaylistRow,
    MobileRadioRow,
    MobileSongRow,
  },
  props: {
    sections: {
      type: Array as PropType<SearchSection[]>,
      required: true,
    },
  },
  emits: ['show-all', 'play-song', 'play-album', 'play-playlist', 'play-station', 'open-actions'],
  methods: {
    titleOf(kind: keyof SearchSources): string {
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
    /** Playlists and stations have no half of the library to open, and a
     * term rarely matches more of them than the section already shows. */
    hasOwnList(kind: keyof SearchSources): boolean {
      return kind === 'artists' || kind === 'albums' || kind === 'songs'
    },
  },
}
</script>

<style scoped>
.mobile-search-results {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.mobile-search-results__section {
  display: flex;
  flex-direction: column;
}

.mobile-search-results__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 36px;
  margin-bottom: 4px;
}

.mobile-search-results__title {
  margin: 0;
}

.mobile-search-results__shelf {
  margin: 0 -16px;
}

.mobile-search-results__shelf :deep(.v-slide-group__content) {
  gap: 12px;
  padding: 0 16px;
}

.mobile-search-results__shelf-item {
  flex: 0 0 128px;
  width: 128px;
}
</style>
