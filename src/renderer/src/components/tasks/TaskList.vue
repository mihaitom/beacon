<template>
  <v-card class="task-list">
    <h2 class="text-title-medium">{{ $t('tasks.title') }}</h2>
    <p v-if="!store.count" class="text-body-small text-medium-emphasis" role="status">
      {{ $t('tasks.idle') }}
    </p>
    <ul v-else class="task-list__rows">
      <li v-for="failure in store.shownFailures" :key="failure.id" class="task-list__row">
        <div class="task-list__line">
          <v-icon icon="mdi-alert-circle-outline" color="error" size="small" />
          <component :is="to(failure) ? 'router-link' : 'div'" v-bind="link(failure)">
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
          </component>
        </div>
      </li>
      <li v-for="task in store.shown" :key="task.id" class="task-list__row">
        <div class="task-list__line">
          <component :is="to(task) ? 'router-link' : 'div'" v-bind="link(task)">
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
    </ul>
  </v-card>
</template>

<script lang="ts">
import type { RouteLocationRaw } from 'vue-router'
import { describeImportRefusal } from '@/services/connect/importing'
import { describeTagError, describeTagRefusal } from '@/services/connect/tagging'
import {
  taskActions,
  type FailedTask,
  type Task,
  type TaskAction,
  type TaskKind,
} from '@/services/connect/tasks'
import { useTasksStore } from '@/stores/tasks'

/** Where each job is at home. A download has no page. */
const PAGES: Partial<Record<TaskKind, RouteLocationRaw>> = {
  scan: { name: 'settings', params: { tab: 'library' } },
  measure: { name: 'tools', params: { tool: 'measure' } },
  duplicates: { name: 'tools', params: { tool: 'duplicates' } },
  sound: { name: 'sound-check' },
  import: { name: 'tools', params: { tool: 'import' } },
  bulk: { name: 'tag-bulk' },
  sorting: { name: 'sort-artist' },
  change: { name: 'tools', params: { tool: 'tags' } },
}

const ICONS: Record<TaskAction, string> = {
  stop: 'mdi-stop',
  pause: 'mdi-pause',
  resume: 'mdi-play',
}

/** Whose failures are albums. Measuring names the songs, though it goes by
 * album. */
const IN_ALBUMS: TaskKind[] = ['import', 'bulk']

/** Reasons no refused call knows. */
const REASONS: Record<string, string> = {
  acoustid_key: 'tagging.refused.acoustid_key_needed',
  no_answer: 'tasks.noAnswer',
}
const SOUND_REASONS: Record<string, string> = {
  failed: 'tools.sound.failure.failed',
  no_fingerprints: 'tools.sound.failure.no_fingerprints',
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
  },
  methods: {
    title({ kind, phase }: Task | FailedTask): string {
      const key = `tasks.kind.${phase ? `${kind}_${phase}` : kind}`
      // A newer library may have jobs without a word here.
      return this.$t(this.$te(key) || this.$te(key, 'en') ? key : 'tasks.kind.other')
    },
    to({ kind }: Task | FailedTask): RouteLocationRaw | undefined {
      return PAGES[kind]
    },
    link(entry: Task | FailedTask) {
      const to = this.to(entry)
      const looks = { class: ['task-list__text', to && 'task-list__text--link'] }
      return to ? { ...looks, to, onClick: () => this.$emit('leave') } : looks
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
      const ours = waitingFor === 'answer' || waitingFor === 'folder'
      return this.$t(`${ours ? 'tasks' : 'turns'}.for.${waitingFor}`)
    },
    held(task: Task): boolean {
      return this.store.waiting > 0 && task.id === this.store.inTheWay?.id
    },
    /** How many, and why where that is known. */
    whatFailed({ kind, failed, total, error }: FailedTask): string[] {
      const why = this.reason(kind, error)
      if (!failed || (total === 1 && why)) return [why || this.$t('tasks.failed')]
      const unit = IN_ALBUMS.includes(kind) ? 'albums' : 'songs'
      const n = total || failed
      const values = { failed: this.$n(failed), n: this.$n(n) }
      const many = this.$t(`tasks.${unit}.${total ? 'failed' : 'failedSome'}`, values, n)
      return why ? [many, why] : [many]
    },
    reason(kind: TaskKind, error: string): string {
      if (kind === 'sound' && error in SOUND_REASONS) return this.$t(SOUND_REASONS[error]!)
      if (error in REASONS) return this.$t(REASONS[error]!)
      if (!error || error === 'failed') return ''
      return kind === 'import'
        ? describeImportRefusal(error, '', this.$t)
        : describeTagRefusal(error, '', this.$t)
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
