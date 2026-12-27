<template>
  <div>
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
        <v-btn
          v-if="target?.id"
          :icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          variant="text"
          size="small"
          :title="$t('tagging.single.tracks')"
          :aria-label="`${$t('tagging.single.tracks')}: ${target.name}`"
          :aria-expanded="open"
          @click="$emit('open', !open)"
        />
        <preview-button
          compact
          class="text-medium-emphasis"
          size="small"
          :load="() => waitingAlbumSongs(album.id)"
          :song-count="album.songs - album.unreadable"
        />
      </template>
    </work-row>
    <import-joined-tracks
      v-if="open && target?.id"
      :key="`${album.revision} ${library} ${target.id} ${release}`"
      :album="album.id"
      :library="library"
      :into="target.id"
      :release="release"
    />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import PreviewButton from '@/components/library/PreviewButton.vue'
import EditionImage from './EditionImage.vue'
import ImportJoinedTracks from './ImportJoinedTracks.vue'
import WorkRow from '@/components/tools/WorkRow.vue'
import { waitingAlbumSongs } from '@/services/library/listening'
import {
  describeImportRefusal,
  importGroup,
  isJoined,
  isSearched,
  songsToTake,
  type ImportAlbum,
  type ImportAlbumIn,
  type ImportTags,
} from '@/services/connect/importing'
import { formatSize } from '@/services/library/songFormat'

/** One album in the import folder: which one it is, and in a few words what
 * is special about it. Everything else is on its page. */
export default {
  name: 'ImportAlbumRow',
  components: { EditionImage, ImportJoinedTracks, PreviewButton, WorkRow },
  props: {
    album: { type: Object as PropType<ImportAlbum>, required: true },
    /** The library it would go to, 0 while that is not known. */
    library: { type: Number, required: true },
    /** Where the tags of new albums come from. */
    tags: { type: String as PropType<ImportTags>, default: 'musicbrainz' },
    /** Why it was refused just now. */
    refused: { type: String, default: '' },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
    /** The tracks of the album it joins are shown. */
    open: { type: Boolean, default: false },
  },
  emits: {
    tick: (on: boolean) => typeof on === 'boolean',
    open: (on: boolean) => typeof on === 'boolean',
  },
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
      const { album, library, tags } = this
      const there = album.there[library] ?? 0
      const better = album.better[library] ?? 0
      switch (importGroup(album, library, tags)) {
        case 'new': {
          const n = songsToTake(album, library)
          return this.together([
            there ? this.$t('importing.state.some', { n: this.$n(n), there }, n) : '',
            this.joins,
            // Their own tags stay, whatever MusicBrainz says.
            tags === 'own' ? this.unread : this.doubts,
          ])
        }
        case 'better':
          return this.$t('importing.state.better', { n: this.$n(better) }, better)
        // As a part of another, songs that are missing say nothing.
        case 'together':
          return this.unread
        case 'check':
          return this.together([this.joins, this.untagged, this.doubts])
        case 'preparing':
          return this.$t(`importing.state.${album.state === 'reading' ? 'reading' : 'arriving'}`)
        default:
          return ''
      }
    },
    /** The edition whose tags it gets, '' where it keeps its own. */
    release(): string {
      const { match } = this.album
      return this.tags === 'musicbrainz' && (match?.clear || match?.incomplete) ? match.release : ''
    },
    /** The library's album it becomes a part of. */
    target(): ImportAlbumIn | null {
      const { album, library, tags } = this
      const group = importGroup(album, library, tags)
      if (group !== 'new' && group !== 'check') return null
      // Not known before MusicBrainz has answered.
      if (tags === 'musicbrainz' && isSearched(album)) return null
      const into = album.into?.[library]
      const joined = this.release ? into?.matched : into?.own
      return joined?.name ? joined : null
    },
    joins(): string {
      return this.target ? this.$t('importing.state.joins', { name: this.target.name }) : ''
    },
    untagged(): string {
      const { untagged } = this.album
      if (!untagged) return ''
      return this.$t('importing.state.untagged', { n: this.$n(untagged) }, untagged)
    },
    doubts(): string {
      const { matching, match } = this.album
      const lines =
        matching === 'found' && !match?.clear
          ? (match?.doubts ?? []).map(({ kind, have, of }) =>
              this.$t(`importing.doubt.${kind}`, { have: this.$n(have), of: this.$n(of) }, have),
            )
          : [this.$t(`importing.matching.${matching}`)]
      return this.together([...lines, this.unread])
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
    together(lines: string[]): string {
      return lines.filter(Boolean).join(' · ')
    },
  },
}
</script>
