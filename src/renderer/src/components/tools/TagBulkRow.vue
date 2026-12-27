<template>
  <work-row
    :name="album.name || $t('tagging.unnamed')"
    :line="line"
    :state="state"
    :refusal="refusal"
    expandable
    :open="open"
    @toggle="opened = open ? '' : album.id"
    :tickable="tickable"
    :ticked="ticked"
    @tick="$emit('tick', $event)"
  >
    <template #cover><cover-art :cover-art-id="album.coverArt" :size="44" /></template>
    <template #action>
      <preview-button
        compact
        class="text-medium-emphasis"
        size="small"
        :load="hear"
        :song-count="album.songs"
      />
      <v-btn
        v-if="splittable"
        icon="mdi-call-split"
        variant="text"
        size="small"
        :aria-label="`${$t('tagging.bulk.split')}: ${album.name || $t('tagging.unnamed')}`"
        :title="$t('tagging.bulk.split')"
        :disabled="busy"
        @click="$emit('split')"
      />
    </template>
    <template #details>
      <tag-bulk-details :album="album" :mode="mode" :page="page" :reasons="against" />
    </template>
  </work-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { RouteLocationRaw } from 'vue-router'
import CoverArt from '@/components/library/CoverArt.vue'
import PreviewButton from '@/components/library/PreviewButton.vue'
import { albumSongs } from '@/services/library/listening'
import type { Song } from '@/types/library'
import {
  bulkGroup,
  describeBulkRefusal,
  isUnheardOf,
  type BulkAlbum,
  type BulkMode,
} from '@/services/connect/tagBulk'
import { describeAkin } from '@/services/connect/importing'
import { tagFieldLabel } from '@/services/connect/tagging'
import { groupsOf } from '@/services/library/tagEditing'
import TagBulkDetails from './TagBulkDetails.vue'
import WorkRow from './WorkRow.vue'

/** More of them say no more. */
const FIELDS_NAMED = 3

/** Doubts, those that rather mean another album first. */
const WEIGHTS = ['sound', 'lengths', 'pairs', 'extra', 'missing', 'score']

/** One album of the run: what would change, or what speaks against it. */
export default {
  name: 'TagBulkRow',
  components: { CoverArt, PreviewButton, TagBulkDetails, WorkRow },
  props: {
    album: { type: Object as PropType<BulkAlbum>, required: true },
    mode: { type: String as PropType<BulkMode>, required: true },
    tickable: { type: Boolean, default: false },
    ticked: { type: Boolean, default: false },
    /** Something is being written or sent. */
    busy: { type: Boolean, default: false },
  },
  emits: { tick: (on: boolean) => typeof on === 'boolean', split: () => true },
  data() {
    /** The album that is open: the list puts another one into the row. */
    return { opened: '' }
  },
  computed: {
    open(): boolean {
      return this.opened === this.album.id
    },
    page(): RouteLocationRaw {
      const { album, mode } = this
      // Once written they are one album, and the others are gone.
      const others =
        album.state === 'written'
          ? []
          : (album.parts ?? []).map(({ id }) => id).filter((id) => id !== album.id)
      const query = {
        ...(mode === 'all' ? { mode } : {}),
        ...(others.length ? { with: others } : {}),
      }
      return { name: 'tag-album', params: { id: album.id }, query }
    },
    splittable(): boolean {
      const { parts, state } = this.album
      return (parts?.length ?? 0) > 1 && (state === 'found' || state === 'failed')
    },
    line(): string {
      const { artist, songs, parts = [], beside = [] } = this.album
      const count = this.$t('tagging.match.songCount', { n: this.$n(songs) }, songs)
      return [
        artist,
        parts.length > 1
          ? this.$t('tagging.bulk.parts', { songs: count, n: this.$n(parts.length) })
          : count,
        beside.length
          ? this.$t('tagging.bulk.beside', { n: this.$n(beside.length) }, beside.length)
          : '',
      ]
        .filter(Boolean)
        .join(' · ')
    },
    state(): string {
      const { album, mode } = this
      switch (bulkGroup(album, mode)) {
        case 'clear':
        case 'join':
          return this.changes
        case 'loose':
          return this.$t('tagging.bulk.loose')
        case 'check':
          return this.gist
        case 'searching':
          return album.state === 'unavailable' ? this.$t('importing.matching.unavailable') : ''
        case 'written':
          return this.$t(
            `tagging.bulk.state.${album.state === 'undone' && album.kept ? 'undoneMostly' : album.state}`,
          )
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
        this.album.incomplete ? this.reasons.join(' · ') : '',
        what.filter(Boolean).join(' '),
        songs && songs < this.album.songs
          ? this.$t('tagging.inSongs', { n: this.$n(songs) }, songs)
          : '',
        this.unheardOf,
        this.locked,
      ]
        .filter(Boolean)
        .join(' · ')
    },
    unheardOf(): string {
      return isUnheardOf(this.album) ? this.$t('tagging.bulk.listen.unknown') : ''
    },
    reasons(): string[] {
      const weight = (kind: string): number => WEIGHTS.indexOf(kind)
      const doubts = [...this.album.doubts].sort((a, b) => weight(a.kind) - weight(b.kind))
      return doubts.map(({ kind, have, of }) =>
        this.$t(`importing.doubt.${kind}`, { have: this.$n(have), of: this.$n(of) }, have),
      )
    },
    /** All that speaks against it, what weighs most first. */
    against(): string[] {
      return [
        this.album[this.mode].regroups ? this.$t('tagging.bulk.regroups') : '',
        describeAkin(this.album.akin, this.$t),
        ...this.reasons,
        this.unheardOf,
        this.locked,
      ].filter(Boolean)
    },
    gist(): string {
      const [first = '', ...others] = this.against
      return others.length
        ? `${first} · ${this.$t('tagging.bulk.moreReasons', { n: this.$n(others.length) }, others.length)}`
        : first
    },
    locked(): string {
      const { locked } = this.album
      return locked ? this.$t('tagging.bulk.locked', { n: this.$n(locked) }, locked) : ''
    },
    hear(): () => Promise<Song[]> {
      const { id, parts, state } = this.album
      // Written, they are one album: those of the parts are gone.
      const ids = parts?.length && state !== 'written' ? parts.map((part) => part.id) : [id]
      return () => albumSongs(ids)
    },
    refusal(): string {
      const { state, error, detail } = this.album
      return state === 'failed' ? describeBulkRefusal(error, detail, this.$t) : ''
    },
  },
}
</script>
