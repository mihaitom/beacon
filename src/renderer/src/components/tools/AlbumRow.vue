<template>
  <div class="album-row">
    <v-checkbox-btn
      v-if="tickable"
      :model-value="ticked"
      :aria-label="$t('importing.pick', { name })"
      color="primary"
      density="compact"
      class="album-row__tick"
      @update:model-value="$emit('tick', !!$event)"
    />
    <component :is="to ? 'router-link' : 'div'" v-bind="to ? { to } : {}" class="album-row__album">
      <span class="album-row__cover"><slot name="cover" /></span>
      <span class="album-row__text">
        <span class="album-row__name">{{ name }}</span>
        <span class="text-body-small text-medium-emphasis">{{ line }}</span>
      </span>
      <span
        class="text-body-small album-row__state"
        :class="refusal ? 'text-error' : 'text-medium-emphasis'"
        :role="refusal ? 'alert' : undefined"
      >
        {{ refusal || state }}
      </span>
      <v-icon v-if="to" icon="mdi-chevron-right" size="20" class="album-row__open" />
    </component>
    <slot name="action" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'

/** An album in a list something is done to many of (AlbumWorklist.vue):
 * which one it is, and in a few words what is special about it. */
export default {
  name: 'AlbumRow',
  props: {
    name: { type: String, required: true },
    line: { type: String, default: '' },
    /** What sets it apart from the others in its group. */
    state: { type: String, default: '' },
    /** Why nothing came of it, in place of the state. */
    refusal: { type: String, default: '' },
    /** Its page; without one the row leads nowhere. */
    to: { type: Object as PropType<RouteLocationRaw | null>, default: null },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { tick: (on: boolean) => typeof on === 'boolean' },
}
</script>

<style scoped>
.album-row {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 64px;
  padding-inline: 12px 18px;
  border-bottom: 1px solid var(--beacon-hairline);
}

.album-row:hover {
  background: var(--beacon-hover);
}

.album-row__tick {
  flex: none;
}

.album-row__album {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 14px;
  min-width: 0;
  padding-block: 8px;
  color: inherit;
  text-decoration: none;
}

.album-row__album:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.album-row__cover {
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

.album-row__text {
  display: flex;
  flex: 1 1 50%;
  flex-direction: column;
  min-width: 0;
}

.album-row__text > * {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.album-row__name {
  font-weight: 600;
}

.album-row__state {
  flex: 0 1 auto;
  max-width: 50%;
  text-align: end;
  overflow-wrap: anywhere;
}

.album-row__open {
  flex: none;
  opacity: 0.5;
}
</style>
