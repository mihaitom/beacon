<template>
  <p v-if="text" class="text-body-small sound-says" :class="look.colour">
    <v-icon v-if="look.icon" :icon="look.icon" size="14" class="sound-says__icon" />
    <span>
      {{ text }}
      <v-menu v-if="filed.length > 1" location="bottom start" max-width="420">
        <template #activator="{ props: menu }">
          <button v-bind="menu" type="button" class="sound-says__more">
            {{ $t('tagging.fit.soundMore', { n: $n(filed.length - 1) }, filed.length - 1) }}
          </button>
        </template>
        <v-card class="sound-says__songs">
          <p class="eyebrow-label">{{ $t('tagging.fit.soundSongs') }}</p>
          <ul class="sound-says__list">
            <li v-for="{ song, entries } in filed" :key="song" class="text-body-medium">
              <span>{{ song }}</span>
              <span class="text-body-small text-medium-emphasis sound-says__entries">
                {{ $t('tagging.fit.soundEntries', { n: $n(entries) }, entries) }}
              </span>
            </li>
          </ul>
          <p class="text-body-small text-medium-emphasis">{{ $t('tagging.fit.soundSongsHint') }}</p>
        </v-card>
      </v-menu>
    </span>
  </p>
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
  display: flex;
  gap: 4px;
  overflow-wrap: anywhere;
}

.sound-says__icon {
  flex: none;
  margin-top: 2px;
}

.sound-says__more {
  appearance: none;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: none;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
  font: inherit;
  text-decoration: underline;
  text-underline-offset: 2px;
  white-space: nowrap;
  cursor: pointer;
}

.sound-says__more:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.sound-says__songs {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 14px 16px;
}

.sound-says__list {
  display: flex;
  flex-direction: column;
  gap: 6px;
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
