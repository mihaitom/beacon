<template>
  <!-- FadeCountdown.vue in words, where there is room: which song was picked,
   - when it fades in (once connect has said), and a way not to wait for it. -->
  <div v-if="playbackStore.fadingOut" class="fade-status">
    <span class="text-body-small text-medium-emphasis fade-status__label">{{ label }}</span>
    <v-btn
      v-if="seconds !== null"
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
    label(): string {
      const title = this.playbackStore.queuedSong?.title ?? ''
      return this.seconds === null
        ? this.$t('player.fadesInSoon', { title })
        : this.$t('player.fadesIn', { title, seconds: this.seconds })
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

/* Wraps instead of being cut off: the seconds come last. In the player bar,
 * which keeps every line to one, the countdown on the artwork has them too. */
.fade-status__label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  overflow-wrap: anywhere;
}
</style>
