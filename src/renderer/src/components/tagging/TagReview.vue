<template>
  <div class="tag-review">
    <tag-what-changes :files="taking" :groups="groups" />
    <entry-list :entries="files">
      <template #list="{ current, open }">
        <h2 class="eyebrow-label tag-review__head">{{ $t('tagging.songs') }}</h2>
        <div role="list" class="beacon-panel beacon-panel--flush">
          <!-- A folder of loose songs is one album here, however many. -->
          <v-virtual-scroll
            renderless
            :items="files"
            :item-height="ROW_ESTIMATE"
            :overscan="SPARE_ROWS"
          >
            <template #default="{ item: file, itemRef }">
              <tag-review-row
                :ref="itemRef"
                :key="file.id"
                role="listitem"
                :file="file"
                :changes="changesOf.get(file.id)"
                :current="file.id === current"
                :locked="!isWritable(file, hardlinks)"
                :written="written.includes(file.id)"
                :optional="optional"
                :left-out="leftOut.includes(file.id)"
                :waiting="waiting"
                @open="open(file.id)"
                @take="take(file.id, $event)"
                @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
              >
                <template v-if="$slots.mark" #mark>
                  <slot name="mark" :file="file" />
                </template>
              </tag-review-row>
            </template>
          </v-virtual-scroll>
        </div>
      </template>
      <template #detail="{ entry: file }">
        <tag-file-detail
          :name="valueText(file.fields.title) || fileName(file.path)"
          :artist="valueText(file.fields.artist)"
          :hears="listeningId(file, waiting)"
          :load="() => songsToHear([file], waiting)"
          :unreadable="file.locked === 'unreadable'"
          :refusal="isWritable(file, hardlinks) ? '' : $t(`tagging.locked.${file.locked}`)"
          :written="written.includes(file.id)"
          :changes="changesOf.get(file.id)"
          @contextmenu.prevent="$emit('menu', $event, file)"
        >
          <template #says>
            <p class="text-body-small text-medium-emphasis">
              {{ [formatDuration(file.duration || null), file.path].filter(Boolean).join(' · ') }}
            </p>
          </template>
          <slot name="about" :file="file" />
        </tag-file-detail>
      </template>
    </entry-list>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import EntryList from '@/components/tools/EntryList.vue'
import type { TagFile, TagValueChange } from '@/services/connect/tagging'
import { listeningId, songsToHear } from '@/services/library/listening'
import { formatDuration } from '@/services/library/songFormat'
import {
  fileName,
  isWritable,
  valueText,
  type FileChange,
  type GroupSummary,
} from '@/services/library/tagEditing'
import TagFileDetail from './TagFileDetail.vue'
import TagReviewRow from './TagReviewRow.vue'
import TagWhatChanges from './TagWhatChanges.vue'

const ROW_ESTIMATE = 69
/** Beyond the screen on both sides: what stands above the list comes and goes,
 * which v-virtual-scroll only notices when scrolled. */
const SPARE_ROWS = 5

/** What was typed by hand, before it is written: per field for the whole
 * album, and per song beside the list. Nothing is decided here, only shown and passed on. */
export default {
  name: 'TagReview',
  components: { EntryList, TagFileDetail, TagReviewRow, TagWhatChanges },
  props: {
    files: { type: Array as PropType<TagFile[]>, required: true },
    /** They wait in the import folder. */
    waiting: { type: Boolean, default: false },
    changes: { type: Array as PropType<FileChange[]>, required: true },
    groups: { type: Array as PropType<GroupSummary[]>, required: true },
    hardlinks: { type: Boolean, default: false },
    /** The songs whose files have their new values by now. */
    written: { type: Array as PropType<string[]>, default: () => [] },
    /** Songs nothing is done to, by id. */
    leftOut: { type: Array as PropType<string[]>, default: () => [] },
    /** Which ones those are is the administrator's choice. */
    optional: { type: Boolean, default: false },
  },
  emits: ['update:leftOut', 'menu'],
  data() {
    return { ROW_ESTIMATE, SPARE_ROWS }
  },
  computed: {
    taking(): TagFile[] {
      return this.files.filter(({ id }) => !this.leftOut.includes(id))
    },
    changesOf(): Map<string, TagValueChange[]> {
      return new Map(this.changes.map(({ file, fields }) => [file.id, fields]))
    },
  },
  methods: {
    fileName,
    formatDuration,
    isWritable,
    listeningId,
    songsToHear,
    valueText,
    take(file: string, on: boolean): void {
      const others = this.leftOut.filter((id) => id !== file)
      this.$emit('update:leftOut', on ? others : [...others, file])
    },
  },
}
</script>

<style scoped>
.tag-review {
  display: flex;
  flex-direction: column;
  gap: 24px;
}

.tag-review__head {
  margin-bottom: 8px;
}
</style>
