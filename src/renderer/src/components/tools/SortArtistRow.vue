<template>
  <list-row
    :name="artist.name"
    :state="state"
    opens
    :current="current"
    tickable
    :ticked="moving > 0"
    :partly="moving > 0 && moving < artist.songs.length"
    :locked="locked"
    @open="$emit('open')"
    @tick="
      $emit(
        'skip',
        artist.songs.map(({ id }) => id),
        moving === artist.songs.length,
      )
    "
  >
    <template #cover><cover-art :cover-art-id="artist.songs[0]!.coverArt" :size="44" /></template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import {
  isMoving,
  sortArtistSum,
  type SortAlbumFate,
  type SortedArtist,
} from '@/services/library/artistSorting'
import ListRow from './ListRow.vue'

/** An artist of a sorting of several, and what it does for them. */
export default {
  name: 'SortArtistRow',
  components: { CoverArt, ListRow },
  props: {
    artist: { type: Object as PropType<SortedArtist>, required: true },
    fates: { type: Map as PropType<Map<string, SortAlbumFate>>, required: true },
    current: { type: Boolean, default: false },
    locked: { type: Boolean, default: false },
  },
  emits: {
    open: () => true,
    skip: (songs: string[], skip: boolean) => songs.length > 0 && typeof skip === 'boolean',
  },
  computed: {
    moving(): number {
      return this.artist.songs.filter(isMoving).length
    },
    state(): string {
      return sortArtistSum(this.artist, this.fates, this.$t, this.$n)
    },
  },
}
</script>
