<template>
  <!-- Not a segmented control: which one is wanted shows only once all
   - are explained, beside each other. -->
  <div class="sort-how" role="radiogroup" :aria-label="$t('tools.sort.options')">
    <button
      v-for="value in ways"
      :key="value"
      type="button"
      :aria-disabled="disabled"
      role="radio"
      class="sort-how__way"
      :class="{ 'sort-how__way--picked': value === way }"
      :aria-checked="value === way"
      :aria-label="$t(`tools.sort.hows.${value}`)"
      :aria-describedby="`${id}-${value}`"
      @click="!disabled && value !== way && $emit('update:way', value)"
    >
      <v-icon :icon="ICONS[value]" size="22" class="sort-how__icon" />
      <span class="sort-how__text">
        <strong class="text-body-large sort-how__name">{{ $t(`tools.sort.hows.${value}`) }}</strong>
        <span :id="`${id}-${value}`" class="sort-how__about">
          <span class="text-body-medium text-medium-emphasis">
            {{ $t(`tools.sort.hows.${value}Does`) }}
          </span>
          <span class="text-body-medium">{{ $t(`tools.sort.hows.${value}When`) }}</span>
        </span>
      </span>
    </button>
  </div>
</template>

<script lang="ts">
import { useId, type PropType } from 'vue'
import type { SortWay } from '@/services/library/artistSorting'

const ICONS: Record<SortWay, string> = {
  fill: 'mdi-playlist-plus',
  join: 'mdi-set-merge',
  fresh: 'mdi-shuffle-variant',
}

/** The ways to sort songs, with what sets them apart. */
export default {
  name: 'SortHow',
  props: {
    way: { type: String as PropType<SortWay>, required: true },
    ways: { type: Array as PropType<SortWay[]>, required: true },
    /** Without taking the focus from the one just picked. */
    disabled: { type: Boolean, default: false },
  },
  emits: { 'update:way': (way: SortWay) => !!way },
  data() {
    return { ICONS, id: useId() }
  },
}
</script>

<style scoped>
.sort-how {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(300px, 100%), 1fr));
  gap: 12px;
  width: 100%;
}

.sort-how__way {
  display: flex;
  gap: 14px;
  padding: 14px 16px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: start;
  cursor: pointer;
  transition:
    background 0.15s ease,
    border-color 0.15s ease;
}

.sort-how__way[aria-disabled='true'] {
  cursor: default;
}

.sort-how__way:hover {
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.sort-how__way:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}

.sort-how__way--picked,
.sort-how__way--picked:hover {
  border-color: rgb(var(--v-theme-primary));
  background: rgba(var(--v-theme-primary), 0.12);
}

.sort-how__icon {
  flex: none;
  margin-top: 1px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.sort-how__way--picked .sort-how__icon {
  color: rgb(var(--v-theme-primary));
}

.sort-how__text,
.sort-how__about {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.sort-how__name {
  font-weight: 600;
}
</style>
