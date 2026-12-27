<template>
  <div class="sort-song">
    <div class="sort-song__head">
      <button type="button" class="sort-song__open" :aria-expanded="open" @click="open = !open">
        <span class="sort-song__cover">
          <cover-art v-if="song.coverArt" :cover-art-id="song.coverArt" :size="44" />
          <v-icon v-else icon="mdi-music-note" size="20" />
        </span>
        <span class="sort-song__text">
          <span class="sort-song__name">{{ song.artist }} - {{ song.title }}</span>
          <span class="text-body-small text-medium-emphasis">{{ line }}</span>
        </span>
        <span
          class="text-body-small sort-song__state"
          :class="refusal ? 'text-error' : 'text-medium-emphasis'"
          :role="refusal ? 'alert' : undefined"
        >
          {{ refusal || state }}
        </span>
        <v-icon :icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="20" />
      </button>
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
    </div>
    <sort-places v-if="open" :song="song" :alone-name="aloneName" class="sort-song__places" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { SortSong } from '@/services/connect/artistSort'
import { sortDifference, sortGroupOf } from '@/services/library/artistSorting'
import SortPlaces from './SortPlaces.vue'

/** A song of a sorting that does not move by itself: what there is to know in
 * a few words, on a click where it is and where it could go, and the choice
 * where there is one. */
export default {
  name: 'SortSongRow',
  components: { CoverArt, SortPlaces },
  props: {
    song: { type: Object as PropType<SortSong>, required: true },
    /** What the album of those out on compilations only is called. */
    aloneName: { type: String, default: '' },
    /** Why it was not changed. */
    refusal: { type: String, default: '' },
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
}
</script>

<style scoped>
.sort-song {
  /* Not a border: the panel's edge clips it under the last row. */
  box-shadow: 0 1px var(--beacon-hairline);
}

.sort-song__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 0 8px;
  min-height: 64px;
  padding-inline: 18px;
}

.sort-song__head:hover {
  background: var(--beacon-hover);
}

.sort-song__open {
  display: flex;
  flex: 1 1 420px;
  align-items: center;
  gap: 14px;
  min-width: 0;
  padding: 8px 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
}

.sort-song__open:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.sort-song__cover {
  display: grid;
  flex: none;
  place-items: center;
  width: 44px;
  height: 44px;
  overflow: hidden;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.sort-song__text {
  display: flex;
  flex: 1 1 50%;
  flex-direction: column;
  min-width: 0;
}

.sort-song__text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sort-song__name {
  font-weight: 600;
}

.sort-song__state {
  flex: 0 1 auto;
  max-width: 50%;
  text-align: end;
  overflow-wrap: anywhere;
}

.sort-song__buttons {
  display: flex;
  flex: none;
  gap: 4px;
}

.sort-song__places {
  padding: 4px 18px 18px 76px;
}
</style>
