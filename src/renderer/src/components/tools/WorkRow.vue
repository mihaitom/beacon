<template>
  <div class="work-row" :class="{ 'work-row--tickable': tickable }">
    <div class="work-row__main">
      <v-checkbox-btn
        v-if="tickable"
        :model-value="ticked"
        :aria-label="$t('importing.pick', { name })"
        color="primary"
        density="compact"
        class="work-row__tick"
        @update:model-value="$emit('tick', !!$event)"
      />
      <component
        :is="expandable ? 'button' : to ? 'router-link' : 'div'"
        v-bind="main"
        class="work-row__album"
        @click="expandable && $emit('toggle')"
      >
        <span class="work-row__cover"
          ><slot name="cover"><v-icon icon="mdi-music-note" size="20" /></slot
        ></span>
        <span class="work-row__text">
          <span class="work-row__name">{{ name }}</span>
          <span class="text-body-small text-medium-emphasis">{{ line }}</span>
        </span>
        <span
          class="text-body-small work-row__state"
          :class="refusal ? 'text-error' : 'text-medium-emphasis'"
          :role="refusal ? 'alert' : undefined"
        >
          {{ refusal || state }}
        </span>
        <v-icon v-if="icon" :icon="icon" size="20" class="work-row__open" />
      </component>
      <slot name="action" />
    </div>
    <div v-if="expandable && open" class="work-row__details"><slot name="details" /></div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'

/** An album or a song in a list on the tools page: which one it is, in a few
 * words what is special about it, and what can be done about it. */
export default {
  name: 'WorkRow',
  props: {
    name: { type: String, required: true },
    line: { type: String, default: '' },
    /** What sets it apart from the others in its group. */
    state: { type: String, default: '' },
    /** Why nothing came of it, in place of the state. */
    refusal: { type: String, default: '' },
    /** Its page; without one the row leads nowhere. */
    to: { type: Object as PropType<RouteLocationRaw | null>, default: null },
    /** A click opens the row (`details`) instead of leading to its page. */
    expandable: { type: Boolean, default: false },
    open: { type: Boolean, default: false },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { tick: (on: boolean) => typeof on === 'boolean', toggle: () => true },
  computed: {
    main(): Record<string, unknown> {
      if (this.expandable) return { type: 'button', 'aria-expanded': this.open }
      return this.to ? { to: this.to } : {}
    },
    icon(): string {
      if (this.expandable) return this.open ? 'mdi-chevron-up' : 'mdi-chevron-down'
      return this.to ? 'mdi-chevron-right' : ''
    },
  },
}
</script>

<style scoped>
.work-row {
  /* Not a border: the panel's edge clips it under the last row. */
  box-shadow: 0 1px var(--beacon-hairline);
}

.work-row__main {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 64px;
  padding-inline: 12px 18px;
}

.work-row__details {
  /* Below the name. */
  padding: 4px 18px 18px 76px;
}

.work-row--tickable .work-row__details {
  padding-inline-start: 108px;
}

.work-row__main:hover {
  background: var(--beacon-hover);
}

.work-row__tick {
  flex: none;
}

.work-row__album {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 14px;
  min-width: 0;
  padding: 8px 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: start;
  text-decoration: none;
}

.work-row__album:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.work-row__cover {
  display: grid;
  flex: none;
  place-items: center;
  width: 44px;
  height: 44px;
  margin-inline-start: 6px;
  overflow: hidden;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.work-row__text {
  display: flex;
  flex: 1 1 50%;
  flex-direction: column;
  min-width: 0;
}

.work-row__text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.work-row__name {
  font-weight: 600;
}

.work-row__state {
  flex: 0 1 auto;
  max-width: 50%;
  text-align: end;
  overflow-wrap: anywhere;
}

.work-row__open {
  flex: none;
  opacity: 0.5;
}
</style>
