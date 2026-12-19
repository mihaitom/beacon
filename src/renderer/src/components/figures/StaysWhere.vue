<template>
  <div class="stays-where">
    <div class="stays-where__grid">
      <div v-for="column in columns" :key="column.head" class="stays-where__column">
        <div class="stays-where__head">
          <v-icon :icon="column.icon" size="18" class="stays-where__icon" />
          {{ column.head }}
        </div>
        <ul class="stays-where__list">
          <li v-for="item in column.items" :key="item">{{ item }}</li>
        </ul>
      </div>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { StaysColumn } from './figure'

/** Who keeps what, side by side: under a setup figure where two
 * installations share some things and not others. */
export default {
  name: 'StaysWhere',
  props: {
    columns: { type: Array as PropType<StaysColumn[]>, required: true },
  },
}
</script>

<style scoped>
.stays-where {
  container-type: inline-size;
}

.stays-where__grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
  margin-top: 12px;
}

.stays-where__column {
  padding: 10px 12px;
  border-radius: 12px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}

.stays-where__head {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 6px;
  font-weight: 650;
}

.stays-where__icon {
  color: rgb(var(--v-theme-primary));
}

.stays-where__list {
  margin: 0;
  padding-left: 18px;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.75);
}

.stays-where__list li {
  margin: 2px 0;
}

@container (max-width: 560px) {
  .stays-where__grid {
    grid-template-columns: 1fr;
  }
}
</style>
