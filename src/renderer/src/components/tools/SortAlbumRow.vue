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
import { isMoving, sortAlbumLine, type SortAlbum } from '@/services/library/artistSorting'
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
      const { moving: n } = this
      const comes = this.$t('tools.sort.comes', { n: this.$n(n) }, n)
      const { target } = this.album
      if (!target?.of) return comes
      const then = this.$t('tools.sort.afterwards', {
        n: this.$n(Math.min(target.have + n, target.of)),
        of: this.$n(target.of),
      })
      return `${comes}, ${then}`
    },
  },
  methods: { songsById },
}
</script>
