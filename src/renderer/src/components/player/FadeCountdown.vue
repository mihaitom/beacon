<template>
  <!-- Over the artwork of the song on its way out: seconds until the one
   - picked fades in. Pressing it starts that one at once. -->
  <button
    v-if="playbackStore.fadingOut && seconds !== null"
    type="button"
    class="fade-countdown"
    :title="label"
    :aria-label="label"
    @click.stop="playbackStore.startPickedNow()"
  >
    {{ seconds }}
  </button>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'

export default {
  name: 'FadeCountdown',
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    seconds(): number | null {
      const startsIn = this.playbackStore.fadingOut?.startsIn ?? null
      return startsIn === null ? null : Math.ceil(startsIn)
    },
    label(): string {
      return this.$t('player.startPickedNow', { title: this.playbackStore.queuedSong?.title ?? '' })
    },
  },
}
</script>

<style scoped>
.fade-countdown {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 0;
  border: 0;
  border-radius: inherit;
  /* Dark over any cover, in either theme. */
  background: rgb(0 0 0 / 60%);
  color: #fff;
  font-size: 1.125rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  cursor: pointer;
}

.fade-countdown:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 2px;
}
</style>
