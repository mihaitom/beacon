<template>
  <album-row
    :name="album.name || $t('tagging.unnamed')"
    :line="line"
    :state="state"
    :refusal="refusal"
    :to="{
      name: 'tag-album',
      params: { id: album.id },
      ...(mode === 'all' ? { query: { mode } } : {}),
    }"
    :tickable="tickable"
    :ticked="ticked"
    @tick="$emit('tick', $event)"
  >
    <template #cover><cover-art :cover-art-id="album.coverArt" :size="44" /></template>
  </album-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import {
  bulkGroup,
  describeBulkRefusal,
  type BulkAlbum,
  type BulkMode,
} from '@/services/connect/tagBulk'
import { tagFieldLabel } from '@/services/connect/tagging'
import { groupsOf } from '@/services/library/tagEditing'
import AlbumRow from './AlbumRow.vue'

/** More of them say no more. */
const FIELDS_NAMED = 3

/** One album of the run: what would change, or what speaks against it. */
export default {
  name: 'TagBulkRow',
  components: { AlbumRow, CoverArt },
  props: {
    album: { type: Object as PropType<BulkAlbum>, required: true },
    mode: { type: String as PropType<BulkMode>, required: true },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
  },
  emits: { tick: (on: boolean) => typeof on === 'boolean' },
  computed: {
    line(): string {
      const { artist, songs } = this.album
      return [artist, this.$t('tagging.match.songCount', { n: this.$n(songs) }, songs)]
        .filter(Boolean)
        .join(' · ')
    },
    state(): string {
      const { album, mode } = this
      switch (bulkGroup(album, mode)) {
        case 'clear':
          return this.changes
        case 'check':
          return this.doubts
        case 'searching':
          return album.state === 'unavailable' ? this.$t('importing.matching.unavailable') : ''
        case 'written':
          return this.$t(`tagging.bulk.state.${album.state}`)
        default:
          return ''
      }
    },
    changes(): string {
      const { fields, cover, songs } = this.album[this.mode]
      const names = groupsOf(fields).map((field) => tagFieldLabel(field, this.$t))
      if (cover) names.push(this.$t('tagging.cover.title'))
      const more = names.length - FIELDS_NAMED
      const what = [names.slice(0, FIELDS_NAMED).join(', '), more > 0 ? `+${this.$n(more)}` : '']
      return [
        what.filter(Boolean).join(' '),
        songs && songs < this.album.songs
          ? this.$t('tagging.inSongs', { n: this.$n(songs) }, songs)
          : '',
        this.locked,
      ]
        .filter(Boolean)
        .join(' · ')
    },
    doubts(): string {
      const { doubts } = this.album
      return [
        ...doubts.map(({ kind, have, of }) =>
          this.$t(`importing.doubt.${kind}`, { have: this.$n(have), of: this.$n(of) }, have),
        ),
        this.album[this.mode].regroups ? this.$t('tagging.bulk.regroups') : '',
        this.locked,
      ]
        .filter(Boolean)
        .join(' · ')
    },
    locked(): string {
      const { locked } = this.album
      return locked ? this.$t('tagging.bulk.locked', { n: this.$n(locked) }, locked) : ''
    },
    refusal(): string {
      const { state, error, detail } = this.album
      return state === 'failed' ? describeBulkRefusal(error, detail, this.$t) : ''
    },
  },
}
</script>
