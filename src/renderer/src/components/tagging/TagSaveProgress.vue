<template>
  <div class="tag-progress" role="status">
    <v-progress-linear
      :model-value="running?.total ? (running.done / running.total) * 100 : 0"
      :indeterminate="!running?.total"
      color="primary"
      height="6"
      rounded
    />
    <p class="text-body-medium">
      {{
        running?.total
          ? $t('tagging.writing', { done: $n(running.done), total: $n(running.total) })
          : $t('tagging.preparing')
      }}
    </p>
    <p class="text-body-small text-medium-emphasis">{{ $t('tagging.writingHint') }}</p>
  </div>
</template>

<script lang="ts">
import { useTaggingStore, type RunningTagChange } from '@/stores/tagging'

/** How far the change being written is. */
export default {
  name: 'TagSaveProgress',
  computed: {
    running(): RunningTagChange | null {
      return useTaggingStore().running
    },
  },
}
</script>

<style scoped>
.tag-progress {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 24px 0;
}
</style>
