<template>
  <span class="tag-change">
    <template v-if="change.before.length">
      <del class="tag-change__before">{{ text(change.before) }}</del>
      <v-icon icon="mdi-arrow-right" size="14" class="tag-change__arrow" />
    </template>
    <ins v-if="change.after.length" class="tag-change__after">{{ text(change.after) }}</ins>
    <span v-else class="text-medium-emphasis">{{ $t('tagging.removed') }}</span>
  </span>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagValueChange } from '@/services/connect/tagging'

/** Old and new value of one field, on a line that wraps. */
export default {
  name: 'TagChange',
  props: {
    change: { type: Object as PropType<TagValueChange>, required: true },
  },
  methods: {
    text(values: string[]): string {
      return values.join(' · ')
    },
  },
}
</script>

<style scoped>
.tag-change {
  /* MusicBrainz ids and unbroken titles. */
  overflow-wrap: anywhere;
  user-select: text;
}

.tag-change__before {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.tag-change__arrow {
  margin: 0 6px;
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.tag-change__after {
  text-decoration: none;
}
</style>
