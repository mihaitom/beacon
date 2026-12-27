<template>
  <!-- Still there while the list is open, even when the last job has just
     - ended: it would close under somebody's hand. -->
  <v-menu
    v-if="!store.empty || store.open"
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
import type { FailedTask, FinishedTask } from '@/services/connect/tasks'
import { isOnTaskPage, taskPage, taskTitle, whatFailed, whatFinished } from '@/services/taskWords'
import { useLibraryStore } from '@/stores/library'
import { useTasksStore } from '@/stores/tasks'
import TaskList from './TaskList.vue'

/** Jobs whose own store tells how they went, to whoever began them. */
const TELL_THEMSELVES = [
  'import_',
  'download_',
  'change_tags',
  'change_paths',
  'change_undo',
  'bulk_writing',
  'bulk_undoing',
  'sorting_writing',
  'sorting_undoing',
]

/** The icon in the top bar while Beacon's own library is working on
 * something, or was and nobody has seen to it. For who administers it only: the list is refused to others. */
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
    /** Finished jobs whose page is open: it shows how they went. */
    inFront(): string[] {
      return this.store.shownFinished
        .filter(({ kind }) => isOnTaskPage(kind, this.$route))
        .map(({ id }) => id)
    },
    news(): (FailedTask | FinishedTask)[] {
      return this.store.news
    },
  },
  watch: {
    /** Started through the media server's own call, which is none of the
     * library's jobs' (stores/tasks.ts hears of those by itself). */
    scanning() {
      this.store.nudge()
    },
    inFront: {
      immediate: true,
      handler(ids: string[]) {
        this.store.tickOff(ids)
      },
    },
    news(news: (FailedTask | FinishedTask)[]) {
      if (!this.store.open) news.forEach(this.tell)
    },
  },
  methods: {
    tell(end: FailedTask | FinishedTask): void {
      const { kind, phase } = end
      if (TELL_THEMSELVES.includes(`${kind}_${phase}`) || isOnTaskPage(kind, this.$route)) return
      const failed = 'failed' in end
      const page = taskPage(kind)
      this.$emitter.emit('toast', {
        level: !failed ? 'success' : end.failed ? 'information' : 'error',
        title: failed ? taskTitle(end) : this.$t('tasks.through', { task: taskTitle(end) }),
        message: failed ? whatFailed(end).join(' ') : whatFinished(end),
        ...(page && {
          action: {
            label: this.$t('tasks.see'),
            onClick: () => {
              this.store.tickOff([end.id])
              void this.$router.push(page)
            },
          },
        }),
      })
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
