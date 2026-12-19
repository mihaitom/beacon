<template>
  <!-- One row of the log view's rail: a choice with, where it has one, how
     - many entries it holds and that number as a bar - so the areas read
     - as a picture of where the log's lines come from. -->
  <button type="button" class="log-facet" :class="{ 'log-facet--on': on }">
    <slot name="prepend" />
    <span class="log-facet__label"><slot /></span>
    <span v-if="count !== null" class="log-facet__count">{{ count }}</span>
    <span v-if="share !== null" class="log-facet__share">
      <span :style="{ width: `${share * 100}%` }" />
    </span>
  </button>
</template>

<script lang="ts">
export default {
  name: 'DiagnosticsLogFacet',
  props: {
    on: { type: Boolean, default: false },
    count: { type: Number as () => number | null, default: null },
    /** 0-1 of the largest row's count. */
    share: { type: Number as () => number | null, default: null },
  },
}
</script>

<style scoped>
.log-facet {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 32px;
  padding: 4px 8px 6px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  cursor: pointer;
  color: inherit;
  font: inherit;
  font-size: 0.8125rem;
  text-align: left;
}

.log-facet:hover {
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.log-facet:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

/* The accent says what the filters have done, as everywhere in the app. */
.log-facet--on {
  background: rgba(var(--v-theme-primary), 0.12);
  color: rgb(var(--v-theme-primary));
}

.log-facet--on:hover {
  background: rgba(var(--v-theme-primary), 0.16);
}

.log-facet__label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.log-facet__count {
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.log-facet__share {
  position: absolute;
  right: 8px;
  bottom: 2px;
  left: 8px;
  height: 2px;
  overflow: hidden;
  border-radius: 1px;
  background: rgba(var(--v-theme-on-surface), 0.05);
}

.log-facet__share span {
  display: block;
  height: 100%;
  background: rgba(var(--v-theme-on-surface), 0.22);
}

.log-facet--on .log-facet__share span {
  background: rgb(var(--v-theme-primary));
}
</style>
