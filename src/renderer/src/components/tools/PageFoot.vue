<template>
  <footer class="page-foot">
    <v-btn variant="text" rounded="pill" prepend-icon="mdi-arrow-left" @click="back">
      {{ $t('nav.back') }}
    </v-btn>
    <p class="text-body-medium page-foot__say" role="status">{{ say }}</p>
    <slot />
  </footer>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'

/** The bar at the foot of a page a tool opens: the way back at the same place
 * on each of them, what would happen, and the page's own buttons. It stays in
 * reach while the page scrolls. */
export default {
  name: 'PageFoot',
  props: {
    say: { type: String, default: '' },
    /** Where back leads for a page opened from a link or a reload. */
    home: {
      type: Object as PropType<RouteLocationRaw>,
      default: () => ({ name: 'tools', params: { tool: 'tags' } }),
    },
  },
  methods: {
    back(): void {
      if (window.history.state?.back) this.$router.back()
      else void this.$router.push(this.home)
    },
  },
}
</script>

<style scoped>
.page-foot {
  position: sticky;
  /* The phone shell scrolls a pane that ends above the bars, and so does a
   * page that scrolls by itself. */
  bottom: var(--beacon-sticky-bottom, var(--v-layout-bottom, 0px));
  z-index: 1;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: auto -24px 0;
  padding: 12px 28px;
  border-top: 1px solid var(--beacon-hairline);
  background: rgb(var(--v-theme-background));
}

.page-foot__say {
  flex: 1 1 200px;
}
</style>
