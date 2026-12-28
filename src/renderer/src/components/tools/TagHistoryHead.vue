<template>
  <header>
    <h3 class="text-title-large tag-history-head__name">
      {{ change.batch ? $t('tagging.bulk.title') : change.name }}
    </h3>
    <p class="text-body-medium text-medium-emphasis">{{ line }}</p>
    <p v-if="state" class="text-body-medium text-medium-emphasis">{{ state }}</p>
    <p v-if="refusal" class="text-body-medium text-error">{{ refusal }}</p>
  </header>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagChangeSummary } from '@/services/connect/tagging'
import { tagChangeLine, tagChangeState } from '@/services/library/tagHistoryTelling'

/** Which change of the history the details are of. */
export default {
  name: 'TagHistoryHead',
  props: {
    change: { type: Object as PropType<TagChangeSummary>, required: true },
    refusal: { type: String, default: '' },
  },
  computed: {
    line(): string {
      const style = { dateStyle: 'medium', timeStyle: 'short' } as const
      return tagChangeLine(this.change, this.$i18n.locale, this.$t, this.$n, style)
    },
    state(): string {
      return tagChangeState(this.change, this.$t, this.$n)
    },
  },
}
</script>

<style scoped>
.tag-history-head__name {
  overflow-wrap: anywhere;
}
</style>
