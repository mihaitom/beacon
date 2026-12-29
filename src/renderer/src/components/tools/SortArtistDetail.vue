<template>
  <div class="sort-artist-detail">
    <header>
      <h3 class="text-title-large">
        <name-and-artist :name="artist.name" />
      </h3>
      <p class="text-body-medium text-medium-emphasis">{{ sum }}</p>
    </header>
    <sort-album-detail
      v-for="album in artist.albums.slice(0, limit)"
      :key="album.key"
      part
      :album="album"
      :album-id="there[album.key] ?? ''"
      :fates="fates"
      :alone-name="aloneName"
      :locked="locked"
      @skip="(songs, skip) => $emit('skip', songs, skip)"
      @menu="(event, song) => $emit('menu', event, song)"
    />
    <v-btn
      v-if="artist.albums.length > limit"
      variant="tonal"
      rounded="pill"
      class="sort-artist-detail__more"
      @click="limit += STEP"
    >
      {{ $t('tools.sort.more', { n: $n(artist.albums.length - limit) }) }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SortSong } from '@/services/connect/artistSort'
import {
  sortArtistSum,
  type SortAlbumFate,
  type SortedArtist,
} from '@/services/library/artistSorting'
import NameAndArtist from './NameAndArtist.vue'
import SortAlbumDetail from './SortAlbumDetail.vue'

/** Albums shown at once: "Various Artists" can have hundreds. */
const STEP = 20

/** The albums an artist's songs go to, one below the other: mostly it is a
 * single one, not worth another click. */
export default {
  name: 'SortArtistDetail',
  components: { NameAndArtist, SortAlbumDetail },
  props: {
    artist: { type: Object as PropType<SortedArtist>, required: true },
    fates: { type: Map as PropType<Map<string, SortAlbumFate>>, required: true },
    /** The albums in the library, by their release. */
    there: { type: Object as PropType<Record<string, string>>, required: true },
    aloneName: { type: String, default: '' },
    locked: { type: Boolean, default: false },
  },
  emits: {
    skip: (songs: string[], skip: boolean) => songs.length > 0 && typeof skip === 'boolean',
    menu: (event: MouseEvent, song: SortSong) => !!event && !!song,
  },
  data() {
    return { STEP, limit: STEP }
  },
  computed: {
    sum(): string {
      return sortArtistSum(this.artist, this.fates, this.$t, this.$n)
    },
  },
}
</script>

<style scoped>
.sort-artist-detail {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.sort-artist-detail__more {
  align-self: flex-start;
}
</style>
