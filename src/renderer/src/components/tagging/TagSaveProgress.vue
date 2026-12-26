<template>
  <div class="tag-progress" role="status">
    <v-progress-linear
      :model-value="!waits && running?.total ? (running.done / running.total) * 100 : 0"
      :indeterminate="!!waits || !running?.total"
      color="primary"
      height="6"
      rounded
    />
    <p class="text-body-medium">
      {{
        waits
          ? waits
          : running?.total
            ? $t('tagging.writing', { done: $n(running.done), total: $n(running.total) })
            : $t('tagging.preparing')
      }}
    </p>
    <p class="text-body-small text-medium-emphasis">
      {{ $t(waits ? 'turns.hint' : 'tagging.writingHint') }}
    </p>
  </div>
</template>

<script lang="ts">
import { waitingFor } from '@/components/waitingWords'
import { useTaggingStore, type RunningTagChange } from '@/stores/tagging'

/** How far the change being written is, or what it waits for. */
export default {
  name: 'TagSaveProgress',
  props: {
    /** The action, see newTurn(). */
    turn: { type: Number, required: true },
  },
  computed: {
    waits(): string {
      return waitingFor(this.turn, this)
    },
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
