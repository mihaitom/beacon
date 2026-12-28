<template>
  <list-row
    :name="song.title"
    :artist="song.artist"
    :line="song.album"
    :state="rival ? $t('tools.sort.rival', { album: song.album, other: rival }) : state"
    :chosen="taken"
    :refusal="refusal"
    opens
    :current="current"
    :hears="song.id"
    :load="song.why === 'gone' ? null : () => songToHear(song.id)"
    @open="$emit('open')"
  >
    <template v-if="song.coverArt" #cover>
      <cover-art :cover-art-id="song.coverArt" :size="44" />
    </template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { SortSong } from '@/services/connect/artistSort'
import { isSortTaken, sortSongState } from '@/services/library/artistSorting'
import { songToHear } from '@/services/library/listening'
import ListRow from './ListRow.vue'

/** A song of a sorting that does not move by itself, and why in a few words. */
export default {
  name: 'SortSongRow',
  components: { CoverArt, ListRow },
  props: {
    song: { type: Object as PropType<SortSong>, required: true },
    current: { type: Boolean, default: false },
    /** Why it was not changed. */
    refusal: { type: String, default: '' },
    /** The album of another song that was chosen for the same track. */
    rival: { type: String, default: '' },
  },
  emits: { open: () => true },
  computed: {
    taken(): boolean {
      return isSortTaken(this.song)
    },
    state(): string {
      return sortSongState(this.song, this.$t)
    },
  },
  methods: { songToHear },
}
</script>
