<template>
  <span class="tag-change">
    <template v-if="parts">
      <template v-for="({ text, kind }, index) in parts" :key="index">
        <component :is="ELEMENTS[kind]" :class="`tag-change__${kind}`">{{ text }}</component>
        {{ ' ' }}
      </template>
    </template>
    <template v-else>
      <template v-if="change.before.length">
        <del class="tag-change__gone">{{ joined(change.before) }}</del>
        <v-icon icon="mdi-arrow-right" size="14" class="tag-change__arrow" />
      </template>
      <ins v-if="change.after.length" class="tag-change__new">{{ joined(change.after) }}</ins>
      <span v-else class="text-medium-emphasis">{{ $t('tagging.removed') }}</span>
    </template>
  </span>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagValueChange } from '@/services/connect/tagging'
import { wordDiff, type DiffPart } from '@/services/library/wordDiff'

const ELEMENTS = { same: 'span', gone: 'del', new: 'ins' } as const

/** Old and new value of one field, on a line that wraps: a text word by
 * word, a list as a whole. */
export default {
  name: 'TagChange',
  props: {
    change: { type: Object as PropType<TagValueChange>, required: true },
  },
  data() {
    return { ELEMENTS }
  },
  computed: {
    parts(): DiffPart[] | null {
      const { before, after } = this.change
      return before.length === 1 && after.length === 1 ? wordDiff(before[0]!, after[0]!) : null
    },
  },
  methods: {
    joined(values: string[]): string {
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

.tag-change__gone {
  color: rgba(var(--v-theme-on-surface), 0.5);
  text-decoration-color: rgb(var(--v-theme-error));
}

.tag-change__arrow {
  margin: 0 6px;
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.tag-change__new {
  color: rgb(var(--v-theme-success));
  text-decoration: none;
}
</style>
