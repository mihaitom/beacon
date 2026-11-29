<template>
  <div @pointerover="show" @pointerleave="hide">
    <slot />
    <!-- One tooltip moved between its targets: a year of days would otherwise
       - be 371 of them. Its state lives in a component of its own, as a
       - change here would render the whole slot again on every move. -->
    <stats-tip-bubble ref="bubble" />
  </div>
</template>

<script lang="ts">
import StatsTipBubble from './StatsTipBubble.vue'

export default {
  name: 'StatsTips',
  components: { StatsTipBubble },
  methods: {
    bubble(): InstanceType<typeof StatsTipBubble> {
      return this.$refs.bubble as InstanceType<typeof StatsTipBubble>
    },
    show(event: PointerEvent): void {
      this.bubble().show((event.target as HTMLElement).closest<HTMLElement>('[data-tip]'))
    },
    hide(): void {
      this.bubble().show(null)
    },
  },
}
</script>
