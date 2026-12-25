<template>
  <p v-if="text" class="text-body-small sound-says" :class="look.colour">
    <v-icon v-if="look.icon" :icon="look.icon" size="14" class="sound-says__icon" />
    <span>{{ text }}</span>
  </p>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { HeardSound, SoundVerdict } from '@/services/connect/tagging'
import { heardAs } from '@/services/library/tagFit'

const LOOKS = {
  other: { icon: 'mdi-alert-circle-outline', colour: 'text-error' },
  same: { icon: 'mdi-check-circle-outline', colour: 'text-success' },
  unknown: { icon: 'mdi-help-circle-outline', colour: 'text-warning' },
  unsure: { icon: '', colour: 'text-medium-emphasis' },
}

/** What AcoustID hears in a file, and whether that is the song it should be. */
export default {
  name: 'SoundSays',
  props: {
    sound: { type: Object as PropType<HeardSound>, default: undefined },
    /** Nothing where it cannot be said. */
    verdict: { type: String as PropType<SoundVerdict>, default: undefined },
    /** The song's name, where a better one than the sound's is known. */
    song: { type: String, default: '' },
  },
  computed: {
    text(): string {
      if (!this.sound) return ''
      const song = this.song || heardAs(this.sound)
      if (song) return this.$t('tagging.fit.soundsLike', { song })
      return this.sound.songs.length ? '' : this.$t('tagging.fit.soundUnknown')
    },
    look() {
      return LOOKS[this.sound?.songs.length ? (this.verdict ?? 'unsure') : 'unknown']
    },
  },
}
</script>

<style scoped>
.sound-says {
  display: flex;
  gap: 4px;
  overflow-wrap: anywhere;
}

.sound-says__icon {
  flex: none;
  margin-top: 2px;
}
</style>
