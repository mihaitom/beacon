<template>
  <!-- MixInItems.vue one level down, for the right-click menus. -->
  <v-menu v-if="playbackStore.mixInAvailable" submenu>
    <template #activator="{ props: submenuProps }">
      <v-list-item
        v-bind="submenuProps"
        :disabled="!kinds.some((kind) => playbackStore.mixInReady(kind, queueIndex))"
      >
        <template #prepend><v-icon icon="mdi-vector-intersection" size="small" /></template>
        <v-list-item-title>{{ $t('player.mixIn.menu') }}</v-list-item-title>
        <template #append><v-icon icon="mdi-menu-right" size="small" /></template>
      </v-list-item>
    </template>
    <v-list density="compact" class="mix-in-submenu">
      <mix-in-items :queue-index="queueIndex" @mix-in="$emit('mix-in', $event)" />
    </v-list>
  </v-menu>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import { MIX_IN_KINDS } from '@/stores/transitions'
import MixInItems from './MixInItems.vue'

export default {
  name: 'MixInSubmenu',
  components: { MixInItems },
  props: {
    /** See MixInItems.vue. */
    queueIndex: { type: Number, default: -1 },
  },
  emits: ['mix-in'],
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    kinds: () => MIX_IN_KINDS,
  },
}
</script>

<style scoped>
.mix-in-submenu {
  max-width: 320px;
}
</style>
