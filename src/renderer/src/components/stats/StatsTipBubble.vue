<template>
  <v-tooltip
    :model-value="target !== null"
    :activator="target ?? undefined"
    location="top"
    :open-on-hover="false"
    :transition="false"
  >
    {{ text }}
  </v-tooltip>
</template>

<script lang="ts">
/** StatsTips' tooltip, holding which target it is on. */
export default {
  name: 'StatsTipBubble',
  data() {
    return { target: null as HTMLElement | null, text: '' }
  },
  methods: {
    show(target: HTMLElement | null): void {
      this.target = target
      this.text = target?.dataset.tip ?? ''
    },
  },
}
</script>
