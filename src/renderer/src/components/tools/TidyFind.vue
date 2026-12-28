<template>
  <div class="tidy-find">
    <list-row
      :name="name"
      :artist="artist"
      :line="line"
      :state="state"
      whole
      :hears="hears"
      :load="load"
      class="tidy-find__row"
    >
      <template #cover><cover-art :cover-art-id="coverArt" :size="44" /></template>
    </list-row>
    <span class="tidy-find__buttons"><slot /></span>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { Song } from '@/types/library'
import ListRow from './ListRow.vue'

/** One of the few things a step for tidying up names, with what can be done
 * about it on the row itself: there is no detail beside so short a list. */
export default {
  name: 'TidyFind',
  components: { CoverArt, ListRow },
  props: {
    name: { type: String, required: true },
    artist: { type: String, default: '' },
    line: { type: String, default: '' },
    state: { type: String, default: '' },
    coverArt: { type: String, default: '' },
    hears: { type: String, default: '' },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
  },
}
</script>

<style scoped>
.tidy-find {
  display: flex;
  align-items: center;
}

.tidy-find:not(:last-child) {
  border-bottom: 1px solid var(--beacon-hairline);
}

.tidy-find__row {
  flex: 1;
  min-width: 0;
}

/* The line is under the buttons too, not between them and the row. */
.tidy-find .tidy-find__row:not(:last-child) {
  border-bottom: 0;
}

.tidy-find__buttons {
  display: flex;
  flex: none;
  flex-wrap: wrap;
  gap: 8px;
  padding-inline-end: 14px;
}

/* Measured on the tools page. */
@container (max-width: 760px) {
  .tidy-find {
    flex-direction: column;
    align-items: stretch;
  }

  /* Below the name. */
  .tidy-find__buttons {
    padding: 0 14px 12px 72px;
  }
}
</style>
