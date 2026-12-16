<template>
  <!-- A figure's icon: a Material icon, or the logos of the media servers it
     - stands for, sized by the font like the logos on the login page. -->
  <span class="figure-icon" :style="{ fontSize: `${size}px` }">
    <template v-if="logos.length">
      <component :is="logo" v-for="(logo, index) in logos" :key="index" />
    </template>
    <v-icon v-else :icon="icon" :size="size" />
  </span>
</template>

<script lang="ts">
import type { Component } from 'vue'
import { serverIcon } from '@/components/auth/serverIcon'

const LOGOS: Record<string, Component> = {
  navidrome: serverIcon('subsonic'),
  jellyfin: serverIcon('jellyfin'),
  plex: serverIcon('plex'),
  beacon: serverIcon('beacon'),
}

/** `logo:navidrome`, or `logo:navidrome+jellyfin+plex` for "one of these";
 * anything else is a Material icon. */
export default {
  name: 'FigureIcon',
  props: {
    icon: { type: String, required: true },
    size: { type: Number, default: 18 },
  },
  computed: {
    logos(): Component[] {
      if (!this.icon.startsWith('logo:')) return []
      return this.icon
        .slice('logo:'.length)
        .split('+')
        .map((name) => LOGOS[name])
        .filter((logo): logo is Component => !!logo)
    },
  },
}
</script>

<style scoped>
.figure-icon {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  line-height: 1;
}

.figure-icon :deep(.beacon-library-icon) {
  font-size: inherit;
}
</style>
