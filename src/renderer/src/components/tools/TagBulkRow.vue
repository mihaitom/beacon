<template>
  <list-row
    :name="album.name || $t('tagging.unnamed')"
    :artist="album.artist"
    :line="bulkLine(album, $t, $n)"
    :state="bulkState(album, mode, $t, $n)"
    :refusal="bulkRefusal(album, $t)"
    opens
    :current="current"
    :hears="album.id"
    :load="album.songs ? hear : null"
    :tickable="tickable"
    :ticked="ticked"
    @open="$emit('open')"
    @tick="$emit('tick', $event)"
  >
    <template #cover><cover-art :cover-art-id="album.coverArt" :size="44" /></template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import type { BulkAlbum, BulkMode } from '@/services/connect/tagBulk'
import { bulkLine, bulkRefusal, bulkState } from '@/services/library/bulkTelling'
import { albumSongs } from '@/services/library/listening'
import type { Song } from '@/types/library'
import ListRow from './ListRow.vue'

/** One album of the run: what would change, or what speaks against it. */
export default {
  name: 'TagBulkRow',
  components: { CoverArt, ListRow },
  props: {
    album: { type: Object as PropType<BulkAlbum>, required: true },
    mode: { type: String as PropType<BulkMode>, required: true },
    current: { type: Boolean, default: false },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { open: () => true, tick: (on: boolean) => typeof on === 'boolean' },
  computed: {
    hear(): () => Promise<Song[]> {
      const { id, parts, state } = this.album
      // Written, they are one album: those of the parts are gone.
      const ids = parts?.length && state !== 'written' ? parts.map((part) => part.id) : [id]
      return () => albumSongs(ids)
    },
  },
  methods: { bulkLine, bulkRefusal, bulkState },
}
</script>
