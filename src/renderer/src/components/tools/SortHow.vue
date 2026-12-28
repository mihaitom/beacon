<template>
  <!-- Not a segmented control: which of the two is wanted shows only once both
   - are explained, beside each other. -->
  <div class="sort-how" role="radiogroup" :aria-label="$t('tools.sort.options')">
    <button
      v-for="{ value, icon } in ways"
      :key="value"
      type="button"
      role="radio"
      class="sort-how__way"
      :class="{ 'sort-how__way--picked': value === picked }"
      :aria-checked="value === picked"
      :aria-label="$t(`tools.sort.hows.${value}`)"
      :aria-describedby="`${id}-${value}`"
      @click="value !== picked && $emit('update:fresh', value === 'fresh')"
    >
      <v-icon :icon="icon" size="22" class="sort-how__icon" />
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
import { useId } from 'vue'

/** The two ways to sort an artist's songs, with what sets them apart. */
export default {
  name: 'SortHow',
  props: {
    fresh: { type: Boolean, default: false },
  },
  emits: { 'update:fresh': (fresh: boolean) => typeof fresh === 'boolean' },
  data() {
    return {
      id: useId(),
      ways: [
        { value: 'fill', icon: 'mdi-playlist-plus' },
        { value: 'fresh', icon: 'mdi-shuffle-variant' },
      ],
    }
  },
  computed: {
    picked(): string {
      return this.fresh ? 'fresh' : 'fill'
    },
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
