<template>
  <work-row
    :name="`${song.artist} - ${song.title}`"
    :line="line"
    :state="state"
    :refusal="refusal"
    expandable
    :open="open"
    @toggle="open = !open"
  >
    <template v-if="song.coverArt" #cover>
      <cover-art :cover-art-id="song.coverArt" :size="44" />
    </template>
    <template #action>
      <listen-button
        v-if="song.why !== 'gone'"
        :song-id="song.id"
        :name="song.title"
        :load="() => songToHear(song.id)"
      />
      <div v-if="deciding" class="sort-song__buttons">
        <v-btn
          variant="text"
          rounded="pill"
          size="small"
          :disabled="locked"
          @click="$emit('choose', 'skip')"
        >
          {{ $t('tools.sort.keepIt') }}
        </v-btn>
        <v-btn
          :variant="taken ? 'flat' : 'tonal'"
          :color="taken ? 'primary' : undefined"
          :prepend-icon="taken ? 'mdi-check' : undefined"
          :aria-pressed="taken"
          :disabled="locked"
          rounded="pill"
          size="small"
          @click="$emit('choose', taken ? '' : 'take')"
        >
          {{ $t(`tools.sort.${taken ? 'willMove' : 'moveIt'}`) }}
        </v-btn>
      </div>
      <v-btn
        v-else-if="left"
        variant="text"
        rounded="pill"
        size="small"
        :disabled="locked"
        @click="$emit('choose', '')"
      >
        {{ $t('tools.sort.decide') }}
      </v-btn>
    </template>
    <template #details><sort-places :song="song" :alone-name="aloneName" /></template>
  </work-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import ListenButton from '@/components/tagging/ListenButton.vue'
import type { SortSong } from '@/services/connect/artistSort'
import { sortDifference, sortGroupOf } from '@/services/library/artistSorting'
import { songToHear } from '@/services/library/listening'
import SortPlaces from './SortPlaces.vue'
import WorkRow from './WorkRow.vue'

/** A song of a sorting that does not move by itself: what there is to know in
 * a few words, on a click where it is and where it could go, and the choice
 * where there is one. */
export default {
  name: 'SortSongRow',
  components: { CoverArt, ListenButton, SortPlaces, WorkRow },
  props: {
    song: { type: Object as PropType<SortSong>, required: true },
    /** What the album of those out on compilations only is called. */
    aloneName: { type: String, default: '' },
    /** Why it was not changed. */
    refusal: { type: String, default: '' },
    /** The album of another song that was chosen for the same track. */
    rival: { type: String, default: '' },
    locked: { type: Boolean, default: false },
  },
  emits: {
    choose: (choice: SortSong['choice']) => typeof choice === 'string',
  },
  data() {
    return { open: false }
  },
  computed: {
    deciding(): boolean {
      return sortGroupOf(this.song) === 'maybe'
    },
    taken(): boolean {
      return this.song.choice === 'take'
    },
    /** Decided, and can be again. */
    left(): boolean {
      const { maybe, choice, state } = this.song
      return Boolean(maybe) && choice === 'skip' && !state
    },
    line(): string {
      const { album, why } = this.song
      if (!this.deciding || this.taken) return album
      if (this.rival) return this.$t('tools.sort.rival', { album, other: this.rival })
      return why === 'alone'
        ? this.$t('tools.sort.unchosenAlone', { name: this.aloneName })
        : this.$t('tools.sort.unchosen', { album })
    },
    state(): string {
      const { song } = this
      const { why, to, maybe } = song
      if (this.deciding && maybe)
        return `${maybe.albumArtist} - ${maybe.album} · ${sortDifference(song, maybe, this.$t)}`
      if (this.left) return this.$t('tools.sort.left')
      if (song.state) return ''
      if (why === 'there' && to) return `${to.albumArtist} - ${to.album}`
      return why ? this.$t(`tools.sort.why.${why}`) : ''
    },
  },
  methods: { songToHear },
}
</script>

<style scoped>
.sort-song__buttons {
  display: flex;
  flex: none;
  gap: 4px;
}
</style>
