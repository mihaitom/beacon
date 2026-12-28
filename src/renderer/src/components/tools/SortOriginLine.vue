<template>
  <p class="text-body-small text-medium-emphasis sort-origin">
    <i18n-t keypath="tools.sort.fromOne" tag="span" scope="global">
      <template #album>
        <router-link
          :to="{ name: 'album-detail', params: { id: song.albumId } }"
          :title="$t('tools.sort.openOld')"
          class="sort-origin__album"
          >{{ song.album }}</router-link
        >
      </template>
    </i18n-t>
    <template v-if="about"> · {{ about }}</template>
    <template v-if="said">
      · <span class="sort-origin__fate">{{ said }}</span></template
    >
  </p>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SortSong } from '@/services/connect/artistSort'
import { sortFateText, sortReleaseLine, type SortAlbumFate } from '@/services/library/artistSorting'

/** The album a song leaves, and what becomes of it. */
export default {
  name: 'SortOriginLine',
  props: {
    song: { type: Object as PropType<SortSong>, required: true },
    fate: { type: Object as PropType<SortAlbumFate>, default: undefined },
  },
  computed: {
    about(): string {
      const { now } = this.song
      return now ? sortReleaseLine(now, this.$t, this.$te) : ''
    },
    said(): string {
      return this.fate ? sortFateText(this.fate, this.$t, this.$n) : ''
    },
  },
}
</script>

<style scoped>
.sort-origin {
  overflow-wrap: anywhere;
}

.sort-origin__album {
  color: rgb(var(--v-theme-on-surface));
  text-decoration: none;
}

.sort-origin__album:hover,
.sort-origin__album:focus-visible {
  text-decoration: underline;
}

.sort-origin__fate {
  color: rgb(var(--v-theme-on-surface));
}
</style>
