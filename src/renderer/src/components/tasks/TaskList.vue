<template>
  <v-card class="task-list">
    <div class="task-list__line">
      <h2 class="task-list__title text-title-medium">{{ $t('tasks.title') }}</h2>
      <v-btn v-if="ends.length > 1" variant="text" size="small" @click="store.tickOff(ends)">
        {{ $t('tasks.tickOffAll') }}
      </v-btn>
    </div>
    <p v-if="store.empty" class="text-body-small text-medium-emphasis" role="status">
      {{ $t('tasks.idle') }}
    </p>
    <ul v-else class="task-list__rows">
      <li v-for="failure in store.shownFailures" :key="failure.id" class="task-list__row">
        <div class="task-list__line">
          <v-icon icon="mdi-alert-circle-outline" color="error" size="small" />
          <component :is="page(failure) ? 'router-link' : 'div'" v-bind="link(failure)">
            <span class="text-body-medium">{{ title(failure) }}</span>
            <span v-if="failure.name" class="text-body-small text-medium-emphasis">
              {{ failure.name }}
            </span>
            <span
              v-for="line in whatFailed(failure)"
              :key="line"
              class="text-body-small text-error"
              >{{ line }}</span
            >
            <span class="text-body-small text-medium-emphasis">{{ ago(failure) }}</span>
          </component>
          <v-btn
            icon="mdi-check"
            variant="text"
            density="comfortable"
            size="small"
            :title="$t('tasks.tickOff')"
            :aria-label="`${$t('tasks.tickOff')}: ${title(failure)}`"
            @click="store.tickOff([failure.id])"
          />
        </div>
      </li>
      <li v-for="task in store.shown" :key="task.id" class="task-list__row">
        <div class="task-list__line">
          <component :is="page(task) ? 'router-link' : 'div'" v-bind="link(task)">
            <span class="text-body-medium">{{ title(task) }}</span>
            <span class="text-body-small text-medium-emphasis">{{ about(task) }}</span>
            <span v-if="standing(task)" class="text-body-small text-medium-emphasis">
              {{ standing(task) }}
            </span>
            <span v-if="held(task)" class="text-body-small text-medium-emphasis">
              {{ $t('tasks.held', { n: $n(store.waiting) }, store.waiting) }}
            </span>
          </component>
          <v-btn
            v-for="action in actions(task)"
            :key="action"
            :icon="ICONS[action]"
            variant="text"
            density="comfortable"
            size="small"
            :disabled="store.acting.includes(task.id)"
            :title="$t(`tasks.${action}`)"
            :aria-label="`${$t(`tasks.${action}`)}: ${title(task)}`"
            @click="act(task, action)"
          />
        </div>
        <v-progress-linear
          v-if="task.total"
          :model-value="(task.done / task.total) * 100"
          color="primary"
          rounded
          height="4"
          aria-hidden="true"
        />
      </li>
      <li v-for="end in store.shownFinished" :key="end.id" class="task-list__row">
        <div class="task-list__line">
          <v-icon icon="mdi-check-circle-outline" color="success" size="small" />
          <component :is="page(end) ? 'router-link' : 'div'" v-bind="link(end)">
            <span class="text-body-medium">{{ title(end) }}</span>
            <span class="text-body-small text-medium-emphasis">{{ whatFinished(end) }}</span>
            <span class="text-body-small text-medium-emphasis">
              {{ $t('tasks.finished', { ago: ago(end) }) }}
            </span>
          </component>
          <v-btn
            icon="mdi-check"
            variant="text"
            density="comfortable"
            size="small"
            :title="$t('tasks.tickOff')"
            :aria-label="`${$t('tasks.tickOff')}: ${title(end)}`"
            @click="store.tickOff([end.id])"
          />
        </div>
      </li>
    </ul>
  </v-card>
</template>

<script lang="ts">
import { describeTagError } from '@/services/connect/tagging'
import {
  taskActions,
  type FailedTask,
  type FinishedTask,
  type Task,
  type TaskAction,
} from '@/services/connect/tasks'
import { timeAgo } from '@/services/relativeTime'
import { hasWord, taskPage, taskTitle, whatFailed, whatFinished } from '@/services/taskWords'
import { useTasksStore } from '@/stores/tasks'

const ICONS: Record<TaskAction, string> = {
  stop: 'mdi-stop',
  pause: 'mdi-pause',
  resume: 'mdi-play',
}

/** What the library is working on, and what went wrong: the inside of the
 * menu in the top bar. */
export default {
  name: 'TaskList',
  emits: ['leave'],
  computed: {
    ICONS: () => ICONS,
    store() {
      return useTasksStore()
    },
    /** All that can be ticked off. */
    ends(): string[] {
      return [...this.store.shownFailures, ...this.store.shownFinished].map(({ id }) => id)
    },
  },
  methods: {
    title: taskTitle,
    whatFailed,
    whatFinished,
    ago({ at }: FinishedTask | FailedTask): string {
      return timeAgo(Date.parse(at), this.store.now, this.$i18n.locale)
    },
    page: ({ kind }: Task | FailedTask | FinishedTask) => taskPage(kind),
    link(entry: Task | FailedTask | FinishedTask) {
      const to = this.page(entry)
      const looks = { class: ['task-list__text', to && 'task-list__text--link'] }
      return to ? { ...looks, to, onClick: () => this.follow(entry) } : looks
    },
    /** To the page that shows how it went, which sees to it. */
    follow(entry: Task | FailedTask | FinishedTask): void {
      if ('at' in entry) this.store.tickOff([entry.id])
      this.$emit('leave')
    },
    about({ name, done, total, unit }: Task): string {
      const values = { done: this.$n(done), n: this.$n(total || done) }
      const far = this.$t(`tasks.${unit}.${total ? 'of' : 'done'}`, values, total || done)
      return name ? `${name} · ${far}` : far
    },
    /** Why it does not get on. */
    standing({ state, waitingFor }: Task): string {
      if (state === 'paused') return this.$t('tasks.paused')
      if (state !== 'waiting' || !waitingFor) return ''
      const known = [`tasks.for.${waitingFor}`, `turns.for.${waitingFor}`].find(hasWord)
      return this.$t(known ?? 'tasks.for.other')
    },
    held(task: Task): boolean {
      return this.store.waiting > 0 && task.id === this.store.inTheWay
    },
    actions(task: Task): TaskAction[] {
      return taskActions(task)
    },
    async act(task: Task, action: TaskAction): Promise<void> {
      const title = this.title(task)
      const t = this.$t
      try {
        await this.store.act(task, action)
      } catch (error) {
        this.$emitter.emit('toast', { level: 'error', title, message: describeTagError(error, t) })
      }
    },
  },
}
</script>

<style scoped>
.task-list {
  width: 400px;
  max-width: calc(100vw - 32px);
  padding: 16px 20px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.task-list__title {
  flex: 1;
}

.task-list__rows {
  margin: 0;
  padding: 0;
  list-style: none;
}

.task-list__row {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding-block: 12px;
}

.task-list__row + .task-list__row {
  border-top: 1px solid var(--beacon-hairline);
}

.task-list__row:last-child {
  padding-bottom: 4px;
}

.task-list__line {
  display: flex;
  align-items: center;
  gap: 8px;
}

.task-list__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  color: inherit;
  text-decoration: none;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}

.task-list__text--link:hover > :first-child,
.task-list__text--link:focus-visible > :first-child {
  text-decoration: underline;
}
</style>
