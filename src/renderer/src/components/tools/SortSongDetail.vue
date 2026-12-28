<template>
  <div class="sort-song">
    <header>
      <h3 class="text-title-large"><name-and-artist :name="song.title" :artist="song.artist" /></h3>
      <p class="text-body-medium text-medium-emphasis">{{ song.album }}</p>
    </header>
    <p v-if="refusal" class="text-body-medium text-error">{{ refusal }}</p>
    <sort-places :song="song" :alone-name="aloneName" />
    <p v-if="said" class="text-body-medium text-medium-emphasis">{{ said }}</p>
    <div v-if="deciding" class="sort-song__buttons">
      <v-btn
        :variant="taken ? 'tonal' : 'flat'"
        color="primary"
        :prepend-icon="taken ? 'mdi-check' : undefined"
        :aria-pressed="taken"
        :disabled="locked"
        rounded="pill"
        @click="$emit('choose', taken ? '' : 'take')"
      >
        {{ $t(`tools.sort.${taken ? 'willMove' : 'moveIt'}`) }}
      </v-btn>
      <v-btn variant="tonal" rounded="pill" :disabled="locked" @click="$emit('choose', 'skip')">
        {{ $t('tools.sort.keepIt') }}
      </v-btn>
    </div>
    <v-btn
      v-else-if="left"
      variant="tonal"
      rounded="pill"
      :disabled="locked"
      class="sort-song__again"
      @click="$emit('choose', '')"
    >
      {{ $t('tools.sort.decide') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import type { SortSong } from '@/services/connect/artistSort'
import {
  isSortLeft,
  isSortTaken,
  sortGroupOf,
  sortSongState,
} from '@/services/library/artistSorting'
import SortPlaces from './SortPlaces.vue'

/** Where a song of a sorting is and where it could go, and the choice where
 * there is one. */
export default {
  name: 'SortSongDetail',
  components: { NameAndArtist, SortPlaces },
  props: {
    song: { type: Object as PropType<SortSong>, required: true },
    /** What the album of those out on compilations only is called. */
    aloneName: { type: String, default: '' },
    refusal: { type: String, default: '' },
    /** The album of another song that was chosen for the same track. */
    rival: { type: String, default: '' },
    locked: { type: Boolean, default: false },
  },
  emits: {
    choose: (choice: SortSong['choice']) => typeof choice === 'string',
  },
  computed: {
    deciding(): boolean {
      return sortGroupOf(this.song) === 'maybe'
    },
    taken(): boolean {
      return isSortTaken(this.song)
    },
    /** Decided, and can be again. */
    left(): boolean {
      return isSortLeft(this.song)
    },
    said(): string {
      const { album, why } = this.song
      if (this.refusal || this.taken) return ''
      if (!this.deciding) return why === 'there' ? '' : sortSongState(this.song, this.$t)
      if (this.rival) return this.$t('tools.sort.rival', { album, other: this.rival })
      return why === 'alone'
        ? this.$t('tools.sort.unchosenAlone', { name: this.aloneName })
        : this.$t('tools.sort.unchosen', { album })
    },
  },
}
</script>

<style scoped>
.sort-song {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.sort-song__buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.sort-song__again {
  align-self: flex-start;
}
</style>
