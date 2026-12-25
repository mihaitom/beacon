<template>
  <component
    :is="asButton ? 'button' : 'div'"
    :type="asButton ? 'button' : undefined"
    :aria-pressed="asButton ? picked : undefined"
    class="song-option"
    :class="{ 'song-option--picked': picked }"
  >
    <span class="song-option__cover">
      <img v-if="cover" :src="cover" alt="" class="song-option__image" />
      <v-icon v-else icon="mdi-album" size="22" />
    </span>
    <span class="song-option__text">
      <span class="text-body-medium song-option__title">
        {{ option.artist }} - {{ option.title }}
      </span>
      <span class="text-body-small text-medium-emphasis">{{ album }}</span>
    </span>
    <span class="text-body-small text-medium-emphasis song-option__time">
      {{ formatDuration(option.length || null) }}
    </span>
  </component>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SongOption } from '@/services/connect/tagging'
import { editionCover } from '@/services/library/editionCovers'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { formatDuration } from '@/services/library/songFormat'

/** A song and an album it came out on. */
export default {
  name: 'SongOptionCard',
  props: {
    option: { type: Object as PropType<SongOption>, required: true },
    picked: { type: Boolean, default: false },
    /** One of several to choose from. */
    asButton: { type: Boolean, default: false },
  },
  data() {
    return { cover: '', left: new AbortController() }
  },
  computed: {
    album(): string {
      const { album, albumArtist, artist, date, types } = this.option
      const by = albumArtist === artist ? '' : albumArtist
      const kind = types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
      return [album, by, date.slice(0, 4), kind].filter(Boolean).join(' · ')
    },
  },
  async created() {
    try {
      this.cover = await editionCover(this.option.release, this.left.signal)
    } catch (error) {
      // Only there to recognise the album by.
      if (!this.left.signal.aborted) console.warn('[tagging] no small cover:', error)
    }
  },
  beforeUnmount() {
    this.left.abort()
  },
  methods: { formatDuration },
}
</script>

<style scoped>
.song-option {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-width: 0;
  padding: 6px 10px 6px 6px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
}

button.song-option {
  cursor: pointer;
  transition: background 0.15s ease;
}

button.song-option:hover {
  background: var(--beacon-hover);
}

button.song-option:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.song-option--picked {
  border-color: rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.1);
}

.song-option__cover {
  position: relative;
  display: grid;
  flex: none;
  place-items: center;
  width: 56px;
  height: 56px;
  overflow: hidden;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.song-option__image {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.song-option__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-option__title {
  font-weight: 600;
}

.song-option__time {
  flex: none;
  font-variant-numeric: tabular-nums;
}
</style>
