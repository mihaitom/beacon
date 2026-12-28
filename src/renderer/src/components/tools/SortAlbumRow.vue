<template>
  <list-row
    :name="album.target?.album ?? aloneName"
    :artist="album.artist"
    :line="line"
    :state="state"
    opens
    :current="current"
    :hears="album.songs.map(({ id }) => id)"
    :load="() => songsById(album.songs.map(({ id }) => id))"
    tickable
    :ticked="moving > 0"
    :partly="moving > 0 && moving < album.songs.length"
    :locked="locked"
    @open="$emit('open')"
    @tick="
      $emit(
        'skip',
        album.songs.map(({ id }) => id),
        moving === album.songs.length,
      )
    "
  >
    <template v-if="album.target" #cover>
      <release-thumb :release="album.target.release" />
    </template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ReleaseThumb from '@/components/tagging/ReleaseThumb.vue'
import {
  isMoving,
  sortAlbumLine,
  sortFilling,
  sortOrigins,
  type SortAlbum,
  type SortAlbumFate,
} from '@/services/library/artistSorting'
import { songsById } from '@/services/library/listening'
import ListRow from './ListRow.vue'

/** An album songs of a sorting go to, and what it has then. */
export default {
  name: 'SortAlbumRow',
  components: { ListRow, ReleaseThumb },
  props: {
    album: { type: Object as PropType<SortAlbum>, required: true },
    /** What the album of those out on compilations only is called. */
    aloneName: { type: String, default: '' },
    /** What becomes of the albums, by their key. */
    fates: { type: Map as PropType<Map<string, SortAlbumFate>>, required: true },
    current: { type: Boolean, default: false },
    locked: { type: Boolean, default: false },
  },
  emits: {
    open: () => true,
    skip: (songs: string[], skip: boolean) => songs.length > 0 && typeof skip === 'boolean',
  },
  computed: {
    moving(): number {
      return this.album.songs.filter(isMoving).length
    },
    line(): string {
      return sortAlbumLine(this.album, this.$t, this.$te)
    },
    state(): string {
      const { moving: n, album } = this
      const fate = this.fates.get(album.key)
      const filling = fate ? sortFilling(fate, this.$t, this.$n) : ''
      const origins = sortOrigins(album.songs)
      const from =
        origins.length > 1
          ? this.$t('tools.sort.fromMany', { n: this.$n(origins.length) })
          : this.$t('tools.sort.fromOne', { album: origins[0]!.song.album })
      return `${filling || this.$t('tools.sort.comes', { n: this.$n(n) }, n)} · ${from}`
    },
  },
  methods: { songsById },
}
</script>
