<template>
  <ul class="song-choices__list">
    <li v-for="song in listed" :key="song.song" class="song-choices__song">
      <listen-button
        :song-id="clips[song.song] || `clip of ${song.song}`"
        :name="song.song"
        :load="() => clipOf(song)"
        :disabled="clips[song.song] === ''"
      />
      <div v-if="settled" class="song-choices__settled">
        <span class="song-choices__names">
          <span class="text-body-medium song-choices__name">{{ song.song }}</span>
          <span class="text-body-small text-medium-emphasis">{{ about(song) }}</span>
        </span>
        <length-compared :length="lengthOf(song)" :file="duration" />
      </div>
      <button
        v-else
        type="button"
        class="song-choices__pick"
        :class="{ 'song-choices__pick--picked': song === picked }"
        :aria-pressed="song === picked"
        :disabled="disabled"
        @click="$emit('pick', song)"
      >
        <span class="song-choices__names">
          <span class="text-body-medium song-choices__name">{{ song.song }}</span>
          <span class="text-body-small text-medium-emphasis">{{ about(song) }}</span>
        </span>
        <length-compared :length="lengthOf(song)" :file="duration" />
      </button>
    </li>
  </ul>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { emitter } from '@/emitter'
import { findPreview } from '@/services/connect/previews'
import type { SongAlbums } from '@/services/connect/tagging'
import { previewSong } from '@/services/playback/preview'
import type { Song } from '@/types/library'
import LengthCompared from './LengthCompared.vue'
import ListenButton from './ListenButton.vue'

/** The songs a file may be, one below the other: a clip of each to hold
 * against the file, and how long it is. */
export default {
  name: 'SongChoices',
  components: { LengthCompared, ListenButton },
  props: {
    songs: { type: Array as PropType<SongAlbums[]>, required: true },
    picked: { type: Object as PropType<SongAlbums>, default: undefined },
    /** There is no doubt which one it is: only the picked one is shown. */
    settled: { type: Boolean, default: false },
    /** The file's. */
    duration: { type: Number, required: true },
    disabled: { type: Boolean, default: false },
  },
  emits: {
    pick: (song: SongAlbums) => !!song,
  },
  data() {
    return {
      /** The preview's id by the song's name, '' where there is none. */
      clips: {} as Record<string, string>,
    }
  },
  computed: {
    listed(): SongAlbums[] {
      return this.settled && this.picked ? [this.picked] : this.songs
    },
    entries(): number {
      return this.songs.reduce((sum, { entries }) => sum + entries, 0)
    },
  },
  methods: {
    about({ entries }: SongAlbums): string {
      const n = this.$n(entries)
      return entries
        ? this.$t('tagging.single.entries', { n, total: this.$n(this.entries) }, this.entries)
        : this.$t('tagging.single.byName')
    },
    /** Of its cuts the one nearest to the file. */
    lengthOf({ options }: SongAlbums): number {
      const off = (length: number) => Math.abs(length - this.duration)
      const known = options.map(({ length }) => length).filter((length) => length > 0)
      return known.reduce((best, one) => (off(one) < off(best) ? one : best), known[0] ?? 0)
    },
    async clipOf({ song, by, options }: SongAlbums): Promise<Song[]> {
      const { title, artist } = options[0]!
      const id = (await findPreview({ artist: by || artist, title })) ?? ''
      this.clips[song] = id
      if (id) return [previewSong(id, { title, artist })]
      const message = this.$t('builder.noPreview')
      emitter.emit('toast', { level: 'information', title: song, message })
      return []
    },
  },
}
</script>

<style scoped>
.song-choices__list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.song-choices__song {
  display: flex;
  align-items: center;
  gap: 4px;
}

.song-choices__pick {
  appearance: none;
  display: flex;
  flex: 1;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 10px 14px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.song-choices__settled {
  display: flex;
  flex: 1;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 0 14px;
}

.song-choices__pick:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.song-choices__pick:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.song-choices__pick--picked {
  border-color: rgba(var(--v-theme-primary), 0.45);
  background: rgba(var(--v-theme-primary), 0.1);
}

.song-choices__names {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  overflow-wrap: anywhere;
}

.song-choices__name {
  font-weight: 600;
}
</style>
