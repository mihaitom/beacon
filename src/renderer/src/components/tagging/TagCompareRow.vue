<template>
  <list-row
    :name="name"
    :artist="artist"
    :line="line"
    :muted="file ? !included : !there"
    opens
    :current="current"
    :hears="hears"
    :load="file?.locked === 'unreadable' ? null : load"
    :tickable="ticks"
    :ticked="included"
    :tick-label="$t('tagging.fit.write', { title: name })"
    :locked="file?.locked === 'unreadable'"
    @open="$emit('open')"
    @tick="$emit('take', $event)"
    @contextmenu="onMenu"
  >
    <template #cover>
      <!-- No server knows a cover of what waits in the import folder. -->
      <cover-art v-if="hears && !waiting" :cover-art-id="hears" :size="44" />
      <v-icon v-else :icon="hears ? 'mdi-music-note' : 'mdi-music-note-off'" size="20" />
    </template>
    <template #state>
      <span class="text-body-small tag-compare-row__fit">
        <span v-if="beside" class="text-medium-emphasis tag-compare-row__track">{{ beside }}</span>
        <span v-if="said" :class="`text-${tone}`">{{ beside ? ` · ${said}` : said }}</span>
      </span>
      <span v-if="file && there" class="text-body-small text-warning tag-compare-row__more">
        {{ $t('tagging.fit.thereToo', { file: fileName(there.path) }) }}
      </span>
      <span v-if="file && locked" class="text-body-small text-error tag-compare-row__more">
        {{ $t(`tagging.locked.${file.locked}`) }}
      </span>
      <slot name="mark" />
    </template>
    <template v-if="written" #end>
      <v-icon
        icon="mdi-check-circle"
        size="20"
        color="success"
        :aria-label="$t('tagging.written')"
      />
    </template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import CoverArt from '@/components/library/CoverArt.vue'
import ListRow from '@/components/tools/ListRow.vue'
import type { ReleaseTrack, SongThere, TagFile } from '@/services/connect/tagging'
import { formatDuration } from '@/services/library/songFormat'
import { fileName } from '@/services/library/tagEditing'
import type { Song } from '@/types/library'

/** A file with the track it was taken for, and whether it is that song; or a
 * track there is no file for, or one the library's album has. The rest is
 * beside the list (TagCompareDetail.vue). */
export default {
  name: 'TagCompareRow',
  components: { CoverArt, ListRow },
  props: {
    name: { type: String, required: true },
    artist: { type: String, default: '' },
    path: { type: String, default: '' },
    /** In seconds, 0 where nobody knows. */
    duration: { type: Number, default: 0 },
    /** What is played, without `load` nothing is. */
    hears: { type: String, default: '' },
    load: { type: Function as PropType<(() => Promise<Song[]>) | null>, default: null },
    file: { type: Object as PropType<TagFile>, default: undefined },
    track: { type: Object as PropType<ReleaseTrack>, default: undefined },
    /** The library has the track already, in the album this becomes. */
    there: { type: Object as PropType<SongThere>, default: undefined },
    /** The track's number, with its disc where there are several. */
    number: { type: String, default: '' },
    /** The file that has the track this one would be. */
    givenTo: { type: String, default: '' },
    /** Whether it is the song, and the colour of that. */
    said: { type: String, default: '' },
    tone: { type: String, default: 'medium-emphasis' },
    /** It is the one shown beside the list. */
    current: { type: Boolean, default: false },
    /** There is something a tick would decide. */
    ticks: { type: Boolean, default: false },
    /** It is written. */
    included: { type: Boolean, default: true },
    locked: { type: Boolean, default: false },
    /** Its new values are in the file. */
    written: { type: Boolean, default: false },
    /** It waits in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  emits: {
    open: () => true,
    take: (on: boolean) => typeof on === 'boolean',
    menu: (event: MouseEvent, file: TagFile) => !!event && !!file,
  },
  computed: {
    /** The length first: a long file name is cut off. */
    line(): string {
      return [formatDuration(this.duration || null), fileName(this.path)]
        .filter(Boolean)
        .join(' · ')
    },
    /** What the edition has for it. */
    beside(): string {
      const { track, givenTo } = this
      // A track without a file is the name above already.
      if (track) return this.file || this.there ? `${this.number} ${track.title}` : this.number
      return givenTo
        ? this.$t('tagging.pair.given', { file: givenTo })
        : this.$t('tagging.pair.none')
    },
  },
  methods: {
    fileName,
    onMenu(event: MouseEvent): void {
      if (!this.file) return
      event.preventDefault()
      this.$emit('menu', event, this.file)
    },
  },
}
</script>

<style scoped>
/* A long title makes way for what is said about it. */
.tag-compare-row__fit {
  display: flex;
}

.tag-compare-row__fit > * {
  flex: none;
  white-space: pre;
}

.tag-compare-row__fit > .tag-compare-row__track {
  flex: 0 1 auto;
}

.tag-compare-row__track,
.tag-compare-row__more {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
