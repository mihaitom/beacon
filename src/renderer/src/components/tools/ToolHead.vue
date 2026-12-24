<template>
  <section class="beacon-panel tool-head">
    <div class="tool-head__line">
      <div class="tool-head__text">
        <p class="text-body-medium">{{ text }}</p>
        <slot name="status" />
      </div>
      <div v-if="$slots.default" class="tool-head__actions"><slot /></div>
    </div>
    <div v-if="$slots.options" class="tool-head__options"><slot name="options" /></div>
  </section>
</template>

<script lang="ts">
/** The top of a tool on the tools page, the same for each: what it does in a
 * sentence or two, how things stand, and its one main action. What is worth
 * more words is in the help. */
export default {
  name: 'ToolHead',
  props: { text: { type: String, required: true } },
}
</script>

<style scoped>
.tool-head__line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 32px;
}

.tool-head__text {
  display: flex;
  flex: 1 1 360px;
  flex-direction: column;
  gap: 4px;
  max-width: 80ch;
}

.tool-head__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin-inline-start: auto;
}

.tool-head__options {
  margin-top: 18px;
  padding-top: 18px;
  border-top: 1px solid var(--beacon-hairline);
}
</style>
