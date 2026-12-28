<template>
  <div class="sort-album">
    <header>
      <h3 class="text-title-large">
        <name-and-artist :name="album.target?.album ?? aloneName" :artist="album.artist" />
      </h3>
      <p class="text-body-medium text-medium-emphasis">{{ line }}</p>
      <p v-if="filling" class="text-body-medium">{{ filling }}</p>
    </header>
    <section v-for="origin in origins" :key="origin.key" class="sort-album__origin">
      <p class="eyebrow-label">{{ $t('tools.sort.fromAlbum') }}</p>
      <p class="sort-album__old">
        <router-link
          :to="{ name: 'album-detail', params: { id: origin.song.albumId } }"
          :title="$t('tools.sort.openOld')"
          class="sort-album__from"
          >{{ origin.song.album }}</router-link
        >
        <span class="text-body-small text-medium-emphasis">{{ origin.about }}</span>
      </p>
      <p class="text-body-medium sort-album__fate">
        <v-icon :icon="origin.icon" size="18" />
        {{ origin.fate }}
      </p>
      <div class="sort-album__songs">
        <!-- On an album of many artists its own says whose it is. -->
        <list-row
          v-for="song in origin.songs"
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
        </list-row>
      </div>
    </section>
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
  isOnCompilation,
  sortAlbumLine,
  sortBecomes,
  sortFateText,
  sortFilling,
  sortOrigins,
  sortReleaseLine,
  sortThen,
  sortVerdict,
  type SortAlbum,
  type SortAlbumFate,
  type SortOrigin,
} from '@/services/library/artistSorting'
import { songToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import ListRow from './ListRow.vue'

/** The songs that go to an album, by the album they come from and with what
 * becomes of that. Any of them can be left there. */
export default {
  name: 'SortAlbumDetail',
  components: { CoverArt, ListRow, NameAndArtist },
  props: {
    album: { type: Object as PropType<SortAlbum>, required: true },
    aloneName: { type: String, default: '' },
    /** What becomes of the albums, by their key. */
    fates: { type: Map as PropType<Map<string, SortAlbumFate>>, required: true },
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
    filling(): string {
      const fate = this.fates.get(this.album.key)
      return fate ? sortFilling(fate, this.$t, this.$n) : ''
    },
    origins(): (SortOrigin & { about: string; fate: string; icon: string })[] {
      return sortOrigins(this.album.songs).map((origin) => {
        const { now } = origin.song
        const fate = this.fates.get(origin.key)
        const goes = fate && fate.leave > 0 && !sortThen(fate)
        return {
          ...origin,
          about: now ? sortReleaseLine(now, this.$t, this.$te) : '',
          fate: fate ? sortFateText(fate, this.$t, this.$n) : '',
          icon: goes ? 'mdi-close' : fate?.leave ? 'mdi-call-split' : 'mdi-check',
        }
      })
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
      if (!song.fits || (song.fits === 'listed' && !isOnCompilation(song))) return ''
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

.sort-album__origin {
  display: flex;
  flex-direction: column;
  gap: 4px;
  width: 100%;
}

.sort-album__old {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 2px 10px;
  overflow-wrap: anywhere;
}

.sort-album__fate {
  display: flex;
  align-items: center;
  gap: 6px;
}

.sort-album__songs {
  margin-top: 8px;
  overflow: hidden;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
}

.sort-album__from {
  color: rgb(var(--v-theme-primary));
}
</style>
