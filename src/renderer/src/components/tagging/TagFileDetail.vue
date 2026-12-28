<template>
  <div class="tag-file">
    <header class="tag-file__head">
      <listen-button
        v-if="load"
        :song-id="hears"
        :name="name"
        :load="load"
        :disabled="unreadable"
      />
      <div class="tag-file__names">
        <h2 class="text-body-large"><name-and-artist :name="name" :artist="artist" /></h2>
        <slot name="says" />
      </div>
    </header>
    <slot />
    <p v-if="refusal" class="text-body-medium text-error">{{ refusal }}</p>
    <p v-else-if="written" class="text-body-medium tag-file__written">
      <v-icon icon="mdi-check-circle" size="18" color="success" />
      {{ $t('tagging.written') }}
    </p>
    <div v-else-if="changes.length">
      <h3 class="eyebrow-label tag-file__part">{{ $t('tagging.whatChanges') }}</h3>
      <tag-change-rows :changes="changes" />
    </div>
    <slot name="actions" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import NameAndArtist from '@/components/tools/NameAndArtist.vue'
import type { TagValueChange } from '@/services/connect/tagging'
import type { Song } from '@/types/library'
import ListenButton from './ListenButton.vue'
import TagChangeRows from './TagChangeRows.vue'

/** A song beside the list it is in (ListAndDetail), and what would be written
 * into its file. */
export default {
  name: 'TagFileDetail',
  components: { ListenButton, NameAndArtist, TagChangeRows },
  props: {
    name: { type: String, required: true },
    artist: { type: String, default: '' },
    /** What is played, without `load` nothing is. */
    hears: { type: String, default: '' },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
    unreadable: { type: Boolean, default: false },
    /** Why nothing can be written. */
    refusal: { type: String, default: '' },
    written: { type: Boolean, default: false },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => [] },
  },
}
</script>

<style scoped>
.tag-file {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.tag-file__head {
  display: flex;
  align-items: center;
  gap: 12px;
}

.tag-file__names {
  min-width: 0;
  overflow-wrap: anywhere;
}

.tag-file__written {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tag-file__part {
  margin-bottom: 8px;
}
</style>
