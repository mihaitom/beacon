<template>
  <div class="sort-album">
    <header>
      <component :is="part ? 'h4' : 'h3'" :class="`text-title-${part ? 'medium' : 'large'}`">
        <name-and-artist :name="album.target?.album ?? aloneName" :artist="album.artist" />
      </component>
      <p class="text-body-medium text-medium-emphasis">{{ line }}</p>
      <p v-if="filling" class="text-body-medium">{{ filling }}</p>
    </header>
    <div class="sort-album__songs">
      <template v-for="{ key, song: first, songs } in origins" :key="key">
        <sort-origin-line
          v-if="songs.length > 1"
          :song="first"
          :fate="fates.get(key)"
          class="sort-album__origin"
        />
        <!-- On an album of many artists its own says whose it is. -->
        <list-row
          v-for="song in songs"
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
          <sort-origin-line v-if="songs.length === 1" :song="song" :fate="fates.get(key)" />
        </list-row>
      </template>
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
  sortBecomes,
  sortFilling,
  sortOrigins,
  sortVerdict,
  type SortAlbum,
  type SortAlbumFate,
  type SortOrigin,
} from '@/services/library/artistSorting'
import { songToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import ListRow from './ListRow.vue'
import SortOriginLine from './SortOriginLine.vue'

/** The songs that go to an album, by the album they come from and with what
 * becomes of that. Any of them can be left there. */
export default {
  name: 'SortAlbumDetail',
  components: { CoverArt, ListRow, NameAndArtist, SortOriginLine },
  props: {
    album: { type: Object as PropType<SortAlbum>, required: true },
    aloneName: { type: String, default: '' },
    /** What becomes of the albums, by their key. */
    fates: { type: Map as PropType<Map<string, SortAlbumFate>>, required: true },
    /** The album in the library, '' where it is new. */
    albumId: { type: String, default: '' },
    locked: { type: Boolean, default: false },
    /** One of several below a heading. */
    part: { type: Boolean, default: false },
  },
  emits: {
    skip: (songs: string[], skip: boolean) => songs.length > 0 && typeof skip === 'boolean',
    menu: (event: MouseEvent, song: SortSong) => !!event && !!song,
  },
  computed: {
    line(): string {
      return sortAlbumLine(this.album, this.$t, this.$te)
    },
    filling(): string {
      const fate = this.fates.get(this.album.key)
      return fate ? sortFilling(fate, this.$t, this.$n) : ''
    },
    /** Albums of one song first: those have no heading, and below another's
     * they would seem to come from that. */
    origins(): SortOrigin[] {
      const several = ({ songs }: SortOrigin): number => Number(songs.length > 1)
      return sortOrigins(this.album.songs).sort((a, b) => several(a) - several(b))
    },
  },
  methods: {
    songToHear,
    lineOf(song: SortSong): string {
      return [formatDuration(song.duration), sortBecomes(song.to ?? null, this.$t)]
        .filter(Boolean)
        .join(' · ')
    },
    /** What is wrong with it where it is. That nothing is would read as if it
     * spoke of the album it goes to. */
    stateOf(song: SortSong): string {
      if (!song.fits || song.fits === 'listed') return ''
      return this.$t('tools.sort.soFar', { said: sortVerdict(song, this.$t) })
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
  overflow: hidden;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
}

/* Heads the songs below it. */
.sort-album__origin {
  padding: 10px 14px;
  border-bottom: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.04);
}
</style>
