<template>
  <div class="sort-album">
    <header>
      <h3 class="text-title-large">
        <name-and-artist :name="album.target?.album ?? aloneName" :artist="album.artist" />
      </h3>
      <p class="text-body-medium text-medium-emphasis">{{ line }}</p>
    </header>
    <p class="eyebrow-label">{{ $t('tools.sort.coming') }}</p>
    <div class="sort-album__songs">
      <!-- On an album of many artists its own says whose it is. -->
      <list-row
        v-for="song in album.songs"
        :key="song.id"
        :name="song.title"
        :artist="song.artist === album.artist ? '' : song.artist"
        :line="lineOf(song)"
        :state="stateOf(song)"
        whole
        :hears="song.id"
        :load="() => songToHear(song.id)"
        tickable
        :ticked="song.choice !== 'skip'"
        :locked="locked"
        @tick="$emit('skip', [song.id], !$event)"
        @contextmenu.prevent="$emit('menu', $event, song)"
      >
        <template v-if="song.coverArt" #cover>
          <cover-art :cover-art-id="song.coverArt" :size="44" />
        </template>
        <router-link
          :to="{ name: 'album-detail', params: { id: song.albumId } }"
          class="text-body-small sort-album__from"
        >
          {{ $t('tools.sort.openOld') }}
        </router-link>
      </list-row>
    </div>
    <v-btn
      v-if="albumId"
      variant="tonal"
      rounded="pill"
      :to="{ name: 'album-detail', params: { id: albumId } }"
    >
      {{ $t('tools.sort.openAlbum') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { SortSong } from '@/services/connect/artistSort'
import {
  sortAlbumLine,
  sortRoom,
  sortTargetAbout,
  sortVerdict,
  type SortAlbum,
} from '@/services/library/artistSorting'
import { songToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import ListRow from './ListRow.vue'

/** The songs that go to an album, each with where it comes from. Any of them
 * can be left there. */
export default {
  name: 'SortAlbumDetail',
  components: { CoverArt, ListRow, NameAndArtist },
  props: {
    album: { type: Object as PropType<SortAlbum>, required: true },
    aloneName: { type: String, default: '' },
    /** The album in the library, '' where it is new. */
    albumId: { type: String, default: '' },
    locked: { type: Boolean, default: false },
  },
  emits: {
    skip: (songs: string[], skip: boolean) => songs.length > 0 && typeof skip === 'boolean',
    menu: (event: MouseEvent, song: SortSong) => !!event && !!song,
  },
  computed: {
    line(): string {
      return sortAlbumLine(this.album, this.$t, this.$te)
    },
  },
  methods: {
    songToHear,
    lineOf(song: SortSong): string {
      return [
        formatDuration(song.duration),
        this.$t('tools.sort.from', { album: song.album }),
        song.now ? sortTargetAbout(song.now, this.$t, this.$te, this.$n) : '',
      ]
        .filter(Boolean)
        .join(' · ')
    },
    stateOf(song: SortSong): string {
      const { target } = this.album
      return [target ? sortRoom(song, target, this.$t) : '', sortVerdict(song, this.$t)]
        .filter(Boolean)
        .join(' · ')
    },
  },
}
</script>

<style scoped>
.sort-album {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 16px;
}

.sort-album__songs {
  width: 100%;
  margin-top: -8px;
  overflow: hidden;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
}

.sort-album__from {
  color: rgb(var(--v-theme-primary));
}
</style>
