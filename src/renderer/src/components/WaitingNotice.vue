<template>
  <ul v-if="actions.length" class="waiting-notice" :aria-label="$t('turns.title')">
    <li v-for="action in actions" :key="action.key" class="waiting-notice__action">
      <v-icon icon="mdi-timer-sand" size="18" class="waiting-notice__icon" />
      <div class="waiting-notice__text">
        <span class="waiting-notice__name">{{ action.name }}</span>
        <span class="waiting-notice__words">{{ wordsOf(action) }}</span>
        <span class="waiting-notice__buttons">
          <button type="button" :disabled="action.stopping" @click="stop(action.key)">
            {{ $t('common.cancel') }}
          </button>
          <router-link v-if="pageOf(action)" :to="pageOf(action)!">
            {{ $t(`turns.see.${action.waiting.for}`) }}
          </router-link>
        </span>
      </div>
    </li>
  </ul>
</template>

<script lang="ts">
import { defineComponent } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import { useTurnsStore, type WaitingAction } from '@/stores/turns'
import { waitingWords } from './waitingWords'

/** What can take long, and the tool it is stopped in. */
const TOOLS: Partial<Record<WaitingAction['waiting']['for'], string>> = {
  measure: 'measure',
  duplicates: 'duplicates',
}

/** What waits for the library to be free (stores/turns.ts), at the foot of
 * toast.vue's stack: seen wherever somebody went meanwhile, and above the
 * dialog it was asked for in. */
export default defineComponent({
  name: 'WaitingNotice',
  computed: {
    actions(): WaitingAction[] {
      return useTurnsStore().actions
    },
  },
  methods: {
    wordsOf({ waiting }: WaitingAction): string {
      return waitingWords(waiting, this)
    },
    pageOf({ waiting }: WaitingAction): RouteLocationRaw | null {
      const tool = TOOLS[waiting.for]
      return tool ? { name: 'tools', params: { tool } } : null
    },
    stop(key: number): void {
      useTurnsStore().stop(key)
    },
  },
})
</script>

<style scoped>
.waiting-notice {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  max-height: 40vh;
  margin: 0;
  padding: 0.75rem 1rem;
  overflow-y: auto;
  list-style: none;
  border-radius: 12px;
  background: rgb(var(--v-theme-surface));
  box-shadow:
    inset 0 0 0 1px var(--beacon-hairline),
    0 12px 28px rgba(0, 0, 0, 0.4);
}

.waiting-notice__action {
  display: flex;
  gap: 0.75rem;
}

.waiting-notice__icon {
  flex: none;
  margin-top: 1px;
  color: rgb(var(--v-theme-primary));
}

.waiting-notice__text {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.waiting-notice__name {
  font-size: 0.875rem;
  font-weight: 600;
  line-height: 1.3;
  overflow-wrap: anywhere;
}

.waiting-notice__words {
  font-size: 0.8rem;
  line-height: 1.45;
  font-variant-numeric: tabular-nums;
  color: color-mix(in srgb, rgb(var(--v-theme-on-surface)) 68%, transparent);
}

.waiting-notice__buttons {
  display: flex;
  gap: 1rem;
  margin-top: 0.25rem;
}

.waiting-notice__buttons > * {
  padding: 0;
  border: none;
  background: none;
  font: inherit;
  font-size: 0.8rem;
  font-weight: 600;
  text-decoration: none;
  color: rgb(var(--v-theme-primary));
  cursor: pointer;
}

.waiting-notice__buttons > :hover {
  text-decoration: underline;
}

.waiting-notice__buttons > :disabled {
  opacity: 0.5;
  cursor: default;
}
</style>
