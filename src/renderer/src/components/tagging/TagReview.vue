<template>
  <div class="tag-review">
    <tag-what-changes :files="taking" :groups="groups" />
    <section>
      <h2 class="eyebrow-label tag-review__head">{{ $t('tagging.songs') }}</h2>
      <div role="list" class="beacon-panel beacon-panel--flush">
        <!-- A folder of loose songs is one album here, however many. -->
        <v-virtual-scroll renderless :items="files" :item-height="ROW_ESTIMATE">
          <template #default="{ item: file, itemRef }">
            <tag-review-row
              :ref="itemRef"
              :key="file.id"
              role="listitem"
              :file="file"
              :changes="changesOf.get(file.id)"
              :locked="!isWritable(file, hardlinks)"
              :written="written.includes(file.id)"
              :start-open="files.length <= 3"
              :optional="optional"
              :left-out="leftOut.includes(file.id)"
              :waiting="waiting"
              @take="take(file.id, $event)"
              @menu="(event: MouseEvent, of: TagFile) => $emit('menu', event, of)"
            >
              <template v-if="$slots.about" #about>
                <slot name="about" :file="file" />
              </template>
            </tag-review-row>
          </template>
        </v-virtual-scroll>
      </div>
    </section>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagFile, TagValueChange } from '@/services/connect/tagging'
import { isWritable, type FileChange, type GroupSummary } from '@/services/library/tagEditing'
import TagReviewRow from './TagReviewRow.vue'
import TagWhatChanges from './TagWhatChanges.vue'

const ROW_ESTIMATE = 49

/** What was typed by hand, before it is written: per field for the whole
 * album, and per song. Nothing is decided here, only shown and passed on. */
export default {
  name: 'TagReview',
  components: { TagReviewRow, TagWhatChanges },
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
    return { ROW_ESTIMATE }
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
    isWritable,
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
