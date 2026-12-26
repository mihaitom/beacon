<template>
  <section class="tool-progress" :class="plain ? 'tool-progress--plain' : 'beacon-panel'">
    <div class="tool-progress__line">
      <div class="tool-progress__text">
        <h2 v-if="title" class="text-title-medium" role="status">{{ title }}</h2>
        <p v-if="line" class="text-body-small text-medium-emphasis">{{ line }}</p>
        <p v-if="failure" class="text-body-small text-error" role="alert">{{ failure }}</p>
      </div>
      <slot />
    </div>
    <v-progress-linear
      v-if="bar"
      :model-value="percent ?? 0"
      :indeterminate="percent === null"
      color="primary"
      rounded
      height="4"
      aria-hidden="true"
    />
  </section>
</template>

<script lang="ts">
import type { PropType } from 'vue'

/** Something under way on the tools page: what, how far, and in the slot the
 * ways to stop it. */
export default {
  name: 'ToolProgress',
  props: {
    title: { type: String, required: true },
    line: { type: String, default: '' },
    failure: { type: String, default: '' },
    /** Null while there is no telling how far it is. */
    percent: { type: Number as PropType<number | null>, default: null },
    /** Part of a panel, and no panel itself. */
    plain: { type: Boolean, default: false },
    /** Off for something that is not under way any more. */
    bar: { type: Boolean, default: true },
  },
}
</script>

<style scoped>
.tool-progress {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.tool-progress__line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
}

.tool-progress__text {
  flex: 1 1 240px;
  min-width: 0;
  font-variant-numeric: tabular-nums;
}
/* In line with the other buttons of what it is part of. */
.tool-progress--plain .tool-progress__text {
  flex-basis: 100%;
}
</style>
