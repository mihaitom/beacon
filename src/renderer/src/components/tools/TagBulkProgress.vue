<template>
  <section class="beacon-panel bulk-progress">
    <div class="bulk-progress__line">
      <div class="bulk-progress__text">
        <h2 class="text-title-medium" role="status">{{ headline }}</h2>
        <p v-if="hint" class="text-body-small text-medium-emphasis">{{ hint }}</p>
        <p v-if="failure" class="text-body-small text-error" role="alert">{{ failure }}</p>
      </div>
      <v-btn
        v-if="run.state === 'stopped'"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-play"
        :loading="sending"
        @click="act('resume')"
      >
        {{ $t('tagging.bulk.resume') }}
      </v-btn>
      <v-btn
        v-else-if="run.state !== 'ready'"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-stop"
        :loading="sending"
        @click="act('stop')"
      >
        {{ $t('importing.stop') }}
      </v-btn>
      <slot />
    </div>
    <v-progress-linear
      v-if="run.state !== 'ready'"
      :model-value="(sums.done / Math.max(1, sums.total)) * 100"
      color="primary"
      rounded
      height="4"
      aria-hidden="true"
    />
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { BulkRun } from '@/services/connect/tagBulk'
import { describeTagError } from '@/services/connect/tagging'
import { useTagBulkStore } from '@/stores/tagBulk'

/** How far the search or the writing of many albums is, and the way to stop
 * it: over the results, and in the overview it was started from. */
export default {
  name: 'TagBulkProgress',
  props: { run: { type: Object as PropType<BulkRun>, required: true } },
  data() {
    return { sending: false, failure: '' }
  },
  computed: {
    sums(): { done: number; total: number } {
      const { state, writing, searched, total } = this.run
      return state === 'writing' || state === 'undoing' ? writing : { done: searched, total }
    },
    headline(): string {
      const { done, total } = this.sums
      return this.$t(
        `tagging.bulk.progress.${this.run.state}`,
        { done: this.$n(done), n: this.$n(total) },
        total,
      )
    },
    hint(): string {
      const { state, unreachable } = this.run
      if (unreachable) return this.$t('tagging.bulk.unreachable')
      if (state === 'searching') return this.$t('tagging.bulk.searchHint')
      return state === 'writing' || state === 'undoing' ? this.$t('tagging.bulk.leaveHint') : ''
    },
  },
  methods: {
    async act(what: 'stop' | 'resume'): Promise<void> {
      this.sending = true
      this.failure = ''
      try {
        await useTagBulkStore()[what]()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.sending = false
      }
    },
  },
}
</script>

<style scoped>
.bulk-progress {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.bulk-progress__line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
}

.bulk-progress__text {
  flex: 1 1 280px;
  min-width: 0;
}
</style>
