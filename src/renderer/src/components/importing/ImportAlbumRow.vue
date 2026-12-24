<template>
  <work-row
    :name="name"
    :line="line"
    :state="state"
    :refusal="refusal"
    :to="canOpen ? { name: 'import-album', params: { id: album.id } } : null"
    :tickable="tickable"
    :ticked="ticked"
    @tick="$emit('tick', $event)"
  >
    <template #cover>
      <edition-image :release="album.match?.release" />
    </template>
    <template v-if="canOpen" #action>
      <preview-button
        compact
        class="text-medium-emphasis"
        size="small"
        :load="() => waitingAlbumSongs(album.id)"
        :song-count="album.songs - album.unreadable"
      />
    </template>
  </work-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import PreviewButton from '@/components/library/PreviewButton.vue'
import EditionImage from './EditionImage.vue'
import WorkRow from '@/components/tools/WorkRow.vue'
import { waitingAlbumSongs } from '@/services/library/listening'
import {
  describeImportRefusal,
  importGroup,
  isJoined,
  songsToTake,
  type ImportAlbum,
} from '@/services/connect/importing'
import { formatSize } from '@/services/library/songFormat'

/** One album in the import folder: which one it is, and in a few words what
 * is special about it. Everything else is on its page. */
export default {
  name: 'ImportAlbumRow',
  components: { EditionImage, PreviewButton, WorkRow },
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    /** The library it would go to, 0 while that is not known. */
    library: { type: Number, required: true },
    /** Why it was refused just now. */
    refused: { type: String, default: '' },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { tick: (on: boolean) => typeof on === 'boolean' },
  computed: {
    name(): string {
      return this.album.name || this.album.folder || this.$t('tagging.unnamed')
    },
    line(): string {
      const { artist, year, songs, folders, formats, size } = this.album
      const count = this.$t('tagging.match.songCount', { n: this.$n(songs) }, songs)
      return [
        artist,
        year || '',
        isJoined(this.album)
          ? this.$t('importing.fromFolders', { songs: count, n: this.$n(folders!.length) })
          : count,
        formats.join(', '),
        formatSize(size),
      ]
        .filter(Boolean)
        .join(' · ')
    },
    canOpen(): boolean {
      return this.album.state === 'ready' || this.album.state === 'failed'
    },
    /** What sets it apart from the others in its group. */
    state(): string {
      const { album, library } = this
      const there = album.there[library] ?? 0
      const better = album.better[library] ?? 0
      switch (importGroup(album, library)) {
        case 'new': {
          const n = songsToTake(album, library)
          if (there) return this.$t('importing.state.some', { n: this.$n(n), there }, n)
          return album.match?.incomplete ? this.doubts : ''
        }
        case 'better':
          return this.$t('importing.state.better', { n: this.$n(better) }, better)
        // As a part of another, songs that are missing say nothing.
        case 'together':
          return this.unread
        case 'check':
          return this.doubts
        case 'preparing':
          return this.$t(`importing.state.${album.state === 'reading' ? 'reading' : 'arriving'}`)
        default:
          return ''
      }
    },
    doubts(): string {
      const { matching, match } = this.album
      const lines =
        matching === 'found'
          ? (match?.doubts ?? []).map(({ kind, have, of }) =>
              this.$t(`importing.doubt.${kind}`, { have: this.$n(have), of: this.$n(of) }, have),
            )
          : [this.$t(`importing.matching.${matching}`)]
      return [...lines, this.unread].filter(Boolean).join(' · ')
    },
    unread(): string {
      const { unreadable } = this.album
      if (!unreadable) return ''
      return this.$t('importing.unreadable', { n: this.$n(unreadable) }, unreadable)
    },
    refusal(): string {
      if (this.refused) return this.refused
      const { state, error, detail } = this.album
      return state === 'failed' ? describeImportRefusal(error, detail, this.$t) : ''
    },
  },
  methods: {
    waitingAlbumSongs,
  },
}
</script>
