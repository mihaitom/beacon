<template>
  <!-- FadeCountdown.vue in words, where there is room: which song was picked,
   - when it fades in, and a way not to wait for it. -->
  <div v-if="playbackStore.fadingOut && seconds !== null" class="fade-status">
    <span class="text-body-small text-medium-emphasis fade-status__label">{{
      $t('player.fadesIn', { title: playbackStore.queuedSong?.title ?? '', seconds })
    }}</span>
    <v-btn
      size="x-small"
      variant="tonal"
      rounded="pill"
      color="primary"
      @click.stop="playbackStore.startPickedNow()"
    >
      {{ $t('player.startNow') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'

export default {
  name: 'FadeStatus',
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    seconds(): number | null {
      const startsIn = this.playbackStore.fadingOut?.startsIn ?? null
      return startsIn === null ? null : Math.ceil(startsIn)
    },
  },
}
</script>

<style scoped>
.fade-status {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

/* Wraps instead of being cut off: the seconds come last. */
.fade-status__label {
  min-width: 0;
  overflow-wrap: anywhere;
}
</style>
