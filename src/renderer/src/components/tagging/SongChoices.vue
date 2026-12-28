<template>
  <div class="beacon-panel beacon-panel--flush">
    <list-row
      v-for="song in listed"
      :key="song.song"
      :name="song.song"
      :line="about(song)"
      whole
      :hears="clips[song.song] || `clip of ${song.song}`"
      :load="clips[song.song] === '' ? null : () => clipOf(song)"
      :pickable="!settled"
      :picked="song === picked"
      :locked="disabled"
      @pick="$emit('pick', song)"
    >
      <template #end><length-compared :length="lengthOf(song)" :file="duration" /></template>
    </list-row>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ListRow from '@/components/tools/ListRow.vue'
import { emitter } from '@/emitter'
import { findPreview } from '@/services/connect/previews'
import type { SongAlbums } from '@/services/connect/tagging'
import { previewSong } from '@/services/playback/preview'
import type { Song } from '@/types/library'
import LengthCompared from './LengthCompared.vue'

/** The songs a file may be, one below the other: a clip of each to hold
 * against the file, and how long it is. */
export default {
  name: 'SongChoices',
  components: { LengthCompared, ListRow },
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
