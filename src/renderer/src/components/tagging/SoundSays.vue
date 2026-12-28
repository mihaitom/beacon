<template>
  <div v-if="text" class="sound-says">
    <p class="text-body-small sound-says__song" :class="look.colour">
      <v-icon v-if="look.icon" :icon="look.icon" size="14" class="sound-says__icon" />
      <span>{{ text }}</span>
    </p>
    <div v-if="filed.length > 1" class="sound-says__filed">
      <p class="text-body-small text-medium-emphasis">{{ $t('tagging.fit.soundSongs') }}</p>
      <ul class="sound-says__list">
        <li v-for="{ song: one, entries } in filed" :key="one" class="text-body-medium">
          <span>{{ one }}</span>
          <span class="text-body-small text-medium-emphasis sound-says__entries">
            {{ $t('tagging.fit.soundEntries', { n: $n(entries) }, entries) }}
          </span>
        </li>
      </ul>
      <p class="text-body-small text-medium-emphasis">{{ $t('tagging.fit.soundSongsHint') }}</p>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { FiledSong, HeardSound, SoundVerdict } from '@/services/connect/tagging'
import { heardAs } from '@/services/library/tagFit'

const LOOKS = {
  other: { icon: 'mdi-alert-circle-outline', colour: 'text-error' },
  same: { icon: 'mdi-check-circle-outline', colour: 'text-success' },
  unknown: { icon: 'mdi-help-circle-outline', colour: 'text-warning' },
  stray: { icon: 'mdi-help-circle-outline', colour: 'text-warning' },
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
    /** The song it should be is there too, but likely by mistake. */
    stray: { type: Boolean, default: false },
    /** All the songs the sound is filed as, likeliest first. */
    filed: { type: Array as PropType<FiledSong[]>, default: () => [] },
  },
  computed: {
    text(): string {
      if (!this.sound) return ''
      const song = this.song || heardAs(this.sound)
      if (song)
        return this.$t(`tagging.fit.${this.stray ? 'soundsRather' : 'soundsLike'}`, { song })
      return this.sound.songs.length ? '' : this.$t('tagging.fit.soundUnknown')
    },
    look() {
      if (this.stray) return LOOKS.stray
      return LOOKS[this.sound?.songs.length ? (this.verdict ?? 'unsure') : 'unknown']
    },
  },
}
</script>

<style scoped>
.sound-says {
  overflow-wrap: anywhere;
}

.sound-says__song {
  display: flex;
  gap: 4px;
}

.sound-says__icon {
  flex: none;
  margin-top: 2px;
}

.sound-says__filed {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 8px;
}

.sound-says__list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.sound-says__list > li {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 20px;
}

.sound-says__entries {
  flex: none;
}
</style>
