<template>
  <ol class="track-rows">
    <li
      v-for="row in rows"
      :key="row.id"
      class="text-body-small track-rows__row"
      :class="{ 'track-rows__row--this': row.current }"
      :aria-current="row.current || undefined"
    >
      <span class="text-medium-emphasis track-rows__number">{{ row.number }}</span>
      <span class="track-rows__title">{{ row.title }}</span>
      <span class="text-medium-emphasis track-rows__artist">{{ row.artist }}</span>
      <span class="track-rows__there">
        <v-icon
          v-if="row.there"
          icon="mdi-check"
          size="16"
          color="success"
          :title="$t('tagging.fit.say.there')"
          :aria-label="$t('tagging.fit.say.there')"
        />
      </span>
      <span class="text-medium-emphasis track-rows__time">
        {{ formatDuration(row.length || null) }}
      </span>
    </li>
  </ol>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { formatDuration } from '@/services/library/songFormat'
import type { TrackRow } from '@/services/library/trackRows'

/** An album's tracks, those it is about marked and those the library has
 * ticked. */
export default {
  name: 'TrackRows',
  props: { rows: { type: Array as PropType<TrackRow[]>, required: true } },
  methods: { formatDuration },
}
</script>

<style scoped>
.track-rows {
  margin: 0;
  padding: 0;
  list-style: none;
}

.track-rows__row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 4px 8px;
  border-radius: 4px;
}

.track-rows__row--this {
  background: rgba(var(--v-theme-primary), 0.14);
  font-weight: 600;
}

.track-rows__number {
  flex: none;
  min-width: 2.2em;
  text-align: right;
}

.track-rows__title {
  flex: 3 1 0;
  min-width: 0;
  overflow-wrap: anywhere;
}

/* A column of its own: at a glance it tells a sampler from a best-of. */
.track-rows__artist {
  flex: 2 1 0;
  min-width: 0;
  overflow-wrap: anywhere;
}

/* Kept free, or the columns beside it would not line up. */
.track-rows__there {
  flex: none;
  width: 16px;
}

.track-rows__time {
  flex: none;
  min-width: 3em;
  text-align: right;
}

.track-rows__number,
.track-rows__time {
  font-variant-numeric: tabular-nums;
}
</style>
