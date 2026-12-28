<template>
  <list-row
    :name="name"
    :artist="ownArtist(file)"
    :line="line"
    :muted="leftOut"
    opens
    :current="current"
    :hears="hears"
    :load="file.locked === 'unreadable' ? null : () => songsToHear([file], waiting)"
    :tickable="optional"
    :ticked="!leftOut"
    :tick-label="$t('importing.bench.include', { title: name })"
    :locked="file.locked === 'unreadable'"
    @open="$emit('open')"
    @tick="$emit('take', $event)"
    @contextmenu.prevent="$emit('menu', $event, file)"
  >
    <template #cover>
      <!-- No server knows a cover of what waits in the import folder. -->
      <cover-art v-if="!waiting" :cover-art-id="hears" :size="44" />
      <v-icon v-else icon="mdi-music-note" size="20" />
    </template>
    <template #state>
      <span v-if="locked" class="text-body-small text-error tag-review-row__state">
        {{ $t(`tagging.locked.${file.locked}`) }}
      </span>
      <span v-else-if="!leftOut" class="text-body-small text-medium-emphasis">
        <template v-if="titleChange"><tag-change :change="titleChange" /> · </template>
        {{
          changes.length
            ? $t('tagging.fieldCount', { n: $n(changes.length) }, changes.length)
            : $t('tagging.unchanged')
        }}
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
import type { TagFile, TagValueChange } from '@/services/connect/tagging'
import { listeningId, songsToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, ownArtist, valueText } from '@/services/library/tagEditing'
import TagChange from './TagChange.vue'

const NO_CHANGES: TagValueChange[] = []

/** One file under review: its new title, and how much changes in it. */
export default {
  name: 'TagReviewRow',
  components: { CoverArt, ListRow, TagChange },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => NO_CHANGES },
    /** It is the one shown beside the list. */
    current: { type: Boolean, default: false },
    locked: { type: Boolean, default: false },
    /** Its new values are in the file. */
    written: { type: Boolean, default: false },
    /** Nothing is done to it; `optional` offers the choice. */
    leftOut: { type: Boolean, default: false },
    optional: { type: Boolean, default: false },
    /** It waits in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  emits: {
    open: () => true,
    take: (on: boolean) => typeof on === 'boolean',
    menu: (event: MouseEvent, file: TagFile) => !!event && !!file,
  },
  computed: {
    name(): string {
      return valueText(this.file.fields.title) || fileName(this.file.path)
    },
    /** The length first: a long file name is cut off. */
    line(): string {
      const { duration, path } = this.file
      return [formatDuration(duration || null), fileName(path)].filter(Boolean).join(' · ')
    },
    hears(): string {
      return listeningId(this.file, this.waiting)
    },
    titleChange(): TagValueChange | undefined {
      return this.changes.find(({ name }) => name === 'title')
    },
  },
  methods: { ownArtist, songsToHear },
}
</script>

<style scoped>
.tag-review-row__state {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
