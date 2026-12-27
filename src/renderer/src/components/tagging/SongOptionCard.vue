<template>
  <button
    type="button"
    :aria-pressed="picked"
    class="song-option"
    :class="{ 'song-option--picked': picked }"
  >
    <release-thumb :release="option.release" />
    <span class="song-option__text">
      <span class="text-body-medium song-option__title">{{ name }}</span>
      <span class="text-body-small text-medium-emphasis">{{ about }}</span>
      <span v-if="double" class="text-body-small text-warning" :title="double">
        {{ $t('tagging.single.twice', { file: fileName(double) }) }}
      </span>
      <span v-else-if="there" class="text-body-small song-option__there">{{ there }}</span>
    </span>
    <v-icon v-if="picked" icon="mdi-check-circle" color="primary" size="20" />
    <length-compared :length="option.length" :file="duration" />
  </button>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SongOption } from '@/services/connect/tagging'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { fileName } from '@/services/library/tagEditing'
import LengthCompared from './LengthCompared.vue'
import ReleaseThumb from './ReleaseThumb.vue'

/** An album a song came out on, by its main artist, and what the library has of it. */
export default {
  name: 'SongOptionCard',
  components: { LengthCompared, ReleaseThumb },
  props: {
    option: { type: Object as PropType<SongOption>, required: true },
    /** The name the song goes by above; on the album it may have another. */
    song: { type: String, default: '' },
    /** The file's, in seconds. */
    duration: { type: Number, default: 0 },
    picked: { type: Boolean, default: false },
  },
  computed: {
    name(): string {
      const { albumArtist, album } = this.option
      return [albumArtist, album].filter(Boolean).join(' - ')
    },
    about(): string {
      const { title, date, types, source } = this.option
      const named = this.song.endsWith(` - ${title}`) ? '' : title
      const kind = types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
      const from = source && this.$t(`tagging.single.from.${source}`)
      return [named, date.slice(0, 4), kind, from].filter(Boolean).join(' · ')
    },
    double(): string {
      return this.option.there?.double ?? ''
    },
    there(): string {
      const { there } = this.option
      if (!there) return ''
      return there.of > there.songs
        ? this.$t('tagging.match.completes', { n: this.$n(there.songs), total: this.$n(there.of) })
        : this.$t('tagging.single.completes')
    },
  },
  methods: { fileName },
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
  padding: 6px 12px 6px 6px;
  border: 1px solid transparent;
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.song-option:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.song-option:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.song-option--picked {
  border-color: rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.1);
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

.song-option__there {
  color: rgb(var(--v-theme-primary));
}
</style>
