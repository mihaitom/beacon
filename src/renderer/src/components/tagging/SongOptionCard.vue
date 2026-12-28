<template>
  <list-row
    :name="name"
    :line="about"
    :state="double ? $t('tagging.single.twice', { file: fileName(double) }) : there"
    :chosen="!double"
    :tone="double ? 'warning' : ''"
    :title="double || undefined"
    whole
    pickable
    :picked="picked"
    :locked="disabled"
    @pick="$emit('pick')"
  >
    <template #cover><release-thumb :release="option.release" /></template>
    <template #end>
      <length-compared :length="option.length" :file="duration" />
      <slot />
    </template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import ListRow from '@/components/tools/ListRow.vue'
import type { SongOption } from '@/services/connect/tagging'
import { releaseTypeName } from '@/services/library/releaseTypes'
import { fileName } from '@/services/library/tagEditing'
import LengthCompared from './LengthCompared.vue'
import ReleaseThumb from './ReleaseThumb.vue'

/** An album a song came out on, by its main artist, and what the library has of it. */
export default {
  name: 'SongOptionCard',
  components: { LengthCompared, ListRow, ReleaseThumb },
  props: {
    option: { type: Object as PropType<SongOption>, required: true },
    /** The name the song goes by above; on the album it may have another. */
    song: { type: String, default: '' },
    /** The file's, in seconds. */
    duration: { type: Number, default: 0 },
    picked: { type: Boolean, default: false },
    disabled: { type: Boolean, default: false },
  },
  emits: { pick: () => true },
  computed: {
    name(): string {
      const { albumArtist, album } = this.option
      return [albumArtist, album].filter(Boolean).join(' - ')
    },
    about(): string {
      const { title, date, types, source } = this.option
      const named = this.song.endsWith(` - ${title}`) ? '' : title
      const kind = types.map((type) => releaseTypeName(type, this.$t, this.$te)).join(' + ')
      const from = source && this.$t(`tagging.single.from.${source}`)
      return [named, date.slice(0, 4), kind, from].filter(Boolean).join(' · ')
    },
    double(): string {
      return this.option.there?.double ?? ''
    },
    there(): string {
      const { there } = this.option
      if (!there) return ''
      return there.of > there.songs
        ? this.$t('tagging.match.completes', { n: this.$n(there.songs), total: this.$n(there.of) })
        : this.$t('tagging.single.completes')
    },
  },
  methods: { fileName },
}
</script>
