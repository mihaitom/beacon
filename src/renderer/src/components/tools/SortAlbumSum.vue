<template>
  <section class="beacon-panel sort-sum">
    <p class="sort-sum__figures">
      <span v-for="{ key, n } in figures" :key="key" class="sort-sum__figure">
        <strong class="sort-sum__number">{{ $n(n) }}</strong>
        <span class="text-body-small text-medium-emphasis">{{
          $t(`tools.sort.albums.${key}`)
        }}</span>
      </span>
    </p>
    <dl v-if="changes.length" class="sort-sum__changes">
      <div v-for="{ key, names } in changes" :key="key">
        <dt class="text-body-medium">
          {{ $t(`tools.sort.albums.${key}`, { n: $n(names.length) }, names.length) }}
        </dt>
        <dd v-if="!brief" class="text-body-small text-medium-emphasis">{{ names.join(' · ') }}</dd>
      </div>
    </dl>
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SortAlbumCounts } from '@/services/library/artistSorting'

/** On how many albums the songs of a run are and will be, and which go,
 * come, or change. */
export default {
  name: 'SortAlbumSum',
  props: {
    counts: { type: Object as PropType<SortAlbumCounts>, required: true },
    /** Without the names, which of many artists' albums are too many. */
    brief: { type: Boolean, default: false },
  },
  computed: {
    figures(): { key: string; n: number }[] {
      return [
        { key: 'before', n: this.counts.before },
        { key: 'after', n: this.counts.after },
      ]
    },
    changes(): { key: string; names: string[] }[] {
      return [
        { key: 'gone', names: this.counts.gone },
        { key: 'added', names: this.counts.added },
        { key: 'fuller', names: this.counts.fuller },
        { key: 'torn', names: this.counts.torn },
      ].filter(({ names }) => names.length)
    },
  },
}
</script>

<style scoped>
.sort-sum {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 16px 36px;
}

.sort-sum__figures {
  display: flex;
  align-items: center;
}

.sort-sum__figure {
  display: flex;
  flex-direction: column;
}

/* From the first to the second. */
.sort-sum__figure + .sort-sum__figure::before {
  content: '';
  position: absolute;
  top: 14px;
  left: 18px;
  width: 9px;
  height: 9px;
  border: solid rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  border-width: 2px 2px 0 0;
  transform: rotate(45deg);
}

.sort-sum__figure + .sort-sum__figure {
  position: relative;
  padding-left: 48px;
}

.sort-sum__number {
  font-size: 2rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.2;
}

.sort-sum__figure:last-child .sort-sum__number {
  color: rgb(var(--v-theme-primary));
}

.sort-sum__changes {
  display: flex;
  flex: 1 1 320px;
  flex-direction: column;
  gap: 10px;
  min-width: 0;
  margin: 0;
}

.sort-sum__changes dd {
  margin: 0;
  overflow-wrap: anywhere;
}
</style>
