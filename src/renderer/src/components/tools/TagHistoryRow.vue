<template>
  <list-row
    :name="change.batch ? $t('tagging.bulk.title') : change.name"
    :line="tagChangeLine(change, $i18n.locale, $t, $n)"
    :state="tagChangeState(change, $t, $n)"
    :refusal="refusal"
    opens
    :current="current"
    :hears="album"
    :load="album ? () => albumSongs([album]) : null"
    @open="$emit('open')"
  >
    <template #cover>
      <cover-art v-if="change.coverArt" :cover-art-id="change.coverArt" :size="44" />
      <v-icon v-else :icon="icon" size="20" />
    </template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { TagChangeSummary } from '@/services/connect/tagging'
import { albumSongs } from '@/services/library/listening'
import {
  albumOfTagChange,
  tagChangeLine,
  tagChangeState,
} from '@/services/library/tagHistoryTelling'
import ListRow from './ListRow.vue'

/** A change of the history, or many albums changed at once. */
export default {
  name: 'TagHistoryRow',
  components: { CoverArt, ListRow },
  props: {
    change: { type: Object as PropType<TagChangeSummary>, required: true },
    current: { type: Boolean, default: false },
    /** Why it could not be taken back. */
    refusal: { type: String, default: '' },
  },
  emits: { open: () => true },
  computed: {
    album(): string {
      return this.change.batch ? '' : albumOfTagChange(this.change)
    },
    icon(): string {
      if (this.change.batch) return 'mdi-tag-multiple-outline'
      return this.change.what === 'paths' ? 'mdi-folder-edit-outline' : 'mdi-tag-outline'
    },
  },
  methods: { albumSongs, tagChangeLine, tagChangeState },
}
</script>
