<template>
  <list-row
    :name="importName(album, $t)"
    :artist="album.artist"
    :line="importLine(album, $t, $n)"
    :state="importState(album, { library, tags }, $t, $n).join(' · ')"
    :refusal="refusal"
    opens
    :current="current"
    :hears="album.id"
    :load="heard ? () => waitingAlbumSongs(album.id) : null"
    :tickable="tickable"
    :ticked="ticked"
    @open="$emit('open')"
    @tick="$emit('tick', $event)"
  >
    <template #cover><edition-image :release="album.match?.release" /></template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ListRow from '@/components/tools/ListRow.vue'
import type { ImportAlbum, ImportTags } from '@/services/connect/importing'
import { importLine, importName, importState, isImportRead } from '@/services/library/importTelling'
import { waitingAlbumSongs } from '@/services/library/listening'
import EditionImage from './EditionImage.vue'

/** One album in the import folder: which one it is, and in a few words what
 * is special about it. */
export default {
  name: 'ImportAlbumRow',
  components: { EditionImage, ListRow },
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    /** The library it would go to, 0 while that is not known. */
    library: { type: Number, required: true },
    /** Where the tags of new albums come from. */
    tags: { type: String as PropType<ImportTags>, default: 'musicbrainz' },
    /** Why nothing came of it. */
    refusal: { type: String, default: '' },
    current: { type: Boolean, default: false },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { open: () => true, tick: (on: boolean) => typeof on === 'boolean' },
  computed: {
    heard(): boolean {
      return isImportRead(this.album) && this.album.songs > this.album.unreadable
    },
  },
  methods: { importLine, importName, importState, waitingAlbumSongs },
}
</script>
