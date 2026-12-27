<template>
  <!-- Still there while the list is open, even when the last job has just
     - ended: it would close under somebody's hand. -->
  <v-menu
    v-if="store.count || store.open"
    :model-value="store.open"
    :close-on-content-click="false"
    location="bottom end"
    offset="8"
    @update:model-value="store.setOpen($event)"
  >
    <template #activator="{ props: menuProps }">
      <v-badge
        :model-value="store.count > 0"
        :content="store.count"
        :color="store.shownFailures.length ? 'error' : 'primary'"
      >
        <v-btn
          v-bind="menuProps"
          icon="mdi-progress-wrench"
          variant="text"
          density="comfortable"
          :title="$t('tasks.title')"
          :aria-label="$t('tasks.title')"
        />
      </v-badge>
    </template>
    <task-list @leave="store.setOpen(false)" />
  </v-menu>
</template>

<script lang="ts">
import { useLibraryStore } from '@/stores/library'
import { useTasksStore } from '@/stores/tasks'
import TaskList from './TaskList.vue'

/** The icon in the top bar while Beacon's own library is working on
 * something. For who administers it only: the list is refused to others. */
export default {
  name: 'TaskButton',
  components: { TaskList },
  computed: {
    store() {
      return useTasksStore()
    },
    scanning(): boolean {
      return useLibraryStore().scanning
    },
  },
  watch: {
    /** Started through the media server's own call, which is none of the
     * library's jobs' (stores/tasks.ts hears of those by itself). */
    scanning() {
      this.store.nudge()
    },
  },
  mounted() {
    this.store.start()
  },
  beforeUnmount() {
    this.store.setOpen(false)
    this.store.stop()
  },
}
</script>
