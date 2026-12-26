<template>
  <tool-progress
    :plain="plain"
    :title="headline"
    :line="hint"
    :failure="failure"
    :percent="(sums.done / Math.max(1, sums.total)) * 100"
    :bar="run.state !== 'ready'"
  >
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
  </tool-progress>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { BulkRun } from '@/services/connect/tagBulk'
import { describeTagError } from '@/services/connect/tagging'
import { useTagBulkStore } from '@/stores/tagBulk'
import ToolProgress from './ToolProgress.vue'

/** How far the search or the writing of many albums is, and the way to stop
 * it: over the results, and in the overview it was started from. */
export default {
  name: 'TagBulkProgress',
  components: { ToolProgress },
  props: {
    run: { type: Object as PropType<BulkRun>, required: true },
    plain: { type: Boolean, default: false },
  },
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
      const { state, unreachable, keyNeeded } = this.run
      if (unreachable) return this.$t('tagging.bulk.unreachable')
      if (keyNeeded && state === 'stopped') return this.$t('tagging.bulk.listen.keyNeeded')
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
