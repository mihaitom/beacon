<template>
  <div class="tag-history-change">
    <tag-history-head :change="change" :refusal="refusal" />
    <v-btn
      v-if="change.undoable && !change.undone"
      variant="tonal"
      rounded="pill"
      class="tag-history-change__undo"
      :prepend-icon="change.kind === 'undo' ? 'mdi-redo-variant' : 'mdi-undo-variant'"
      :loading="busy"
      @click="$emit('undo')"
    >
      {{ $t(change.kind === 'undo' ? 'tools.tags.redo' : 'common.undo') }}
    </v-btn>

    <div class="tag-history-change__files">
      <p v-if="detailError" class="text-body-small text-error">{{ detailError }}</p>
      <p v-else-if="!detail" class="text-body-small text-medium-emphasis">
        {{ $t('common.loading') }}
      </p>
      <template v-else>
        <p v-if="detail.error" class="text-body-small text-error">
          {{ failureOf(detail) }}
        </p>
        <path-list
          v-if="detail.what === 'paths' && detail.listed"
          :total="detail.listed"
          :load="pathsOf(detail.id)"
          :label="detail.name"
        />
        <div v-for="file in files" :key="file.path" class="tag-history-change__file">
          <span class="text-body-medium">{{ file.title || fileName(file.path) }}</span>
          <span class="text-body-small text-medium-emphasis tag-history-change__path">
            {{ file.path }}
          </span>
          <tag-change-rows
            v-if="file.fields.length || file.cover"
            :changes="file.fields"
            :cover="file.cover"
          />
          <p v-if="file.skipped.length" class="text-body-small text-warning">
            {{ skippedOf(file) }}
          </p>
        </div>
        <v-btn
          v-if="detail.what !== 'paths' && files.length < detail.listed"
          variant="text"
          size="small"
          class="tag-history-change__more"
          :loading="loadingFiles"
          @click="moreFiles"
        >
          {{ $t('tools.missing.more') }}
        </v-btn>
      </template>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import PathList, { type PathRow } from '@/components/tagging/PathList.vue'
import TagChangeRows from '@/components/tagging/TagChangeRows.vue'
import {
  describeTagError,
  describeTagRefusal,
  getTagChange,
  getTagChangeFiles,
  tagFieldLabel,
  type TagChange,
  type TagChangedFile,
  type TagChangeSummary,
} from '@/services/connect/tagging'
import { fileName } from '@/services/library/tagEditing'
import { SETTLED_MS } from './settled'
import TagHistoryHead from './TagHistoryHead.vue'

/** Files drawn at a time: an album of 200 songs with twenty new values
 * each is a page of its own. */
const FILES_PAGE = 25

/** One change of the history: what it did to which file, and taking it back.
 * Of another change it is another one (`key`). */
export default {
  name: 'TagHistoryChange',
  components: { PathList, TagChangeRows, TagHistoryHead },
  props: {
    change: { type: Object as PropType<TagChangeSummary>, required: true },
    /** It is being undone, or waits for its turn. */
    busy: { type: Boolean, default: false },
    /** Why it could not be taken back. */
    refusal: { type: String, default: '' },
  },
  emits: { undo: () => true },
  data() {
    return {
      // Which reading an answer is for: once it is written it is read again.
      reading: 0,
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
      detail: null as TagChange | null,
      detailError: '',
      files: [] as TagChangedFile[],
      loadingFiles: false,
    }
  },
  watch: {
    'change.state'(): void {
      void this.read()
    },
  },
  mounted() {
    // Not for each one the arrow keys pass by.
    this.timer = setTimeout(() => void this.read(), SETTLED_MS)
  },
  beforeUnmount() {
    clearTimeout(this.timer)
    this.reading += 1
  },
  methods: {
    fileName,
    failureOf(change: TagChange): string {
      return describeTagRefusal(change.error ?? '', change.detail ?? '', this.$t)
    },
    skippedOf(file: TagChangedFile): string {
      if (this.detail?.what === 'paths') {
        const [why = ''] = file.skipped
        if (why === 'song') return this.$t('tools.tags.skippedPath')
        if (why === 'beside') return this.$t('tools.tags.skippedBeside')
        if (why === 'swap') return this.$t('tools.tags.skippedSwap')
        return describeTagRefusal(why, '', this.$t)
      }
      // A save lists why a file was left out, an undo which values were.
      if (this.detail?.kind === 'save') {
        const [why = '', detail = ''] = file.skipped
        return describeTagRefusal(why, detail, this.$t)
      }
      if (file.skipped.includes('song')) return this.$t('tools.tags.skippedSong')
      const names = file.skipped.map((name) => tagFieldLabel(name, this.$t))
      return this.$t('tools.tags.skipped', { fields: names.join(', ') })
    },
    async read(): Promise<void> {
      clearTimeout(this.timer)
      this.detail = null
      this.detailError = ''
      this.files = []
      this.loadingFiles = false
      const reading = ++this.reading
      try {
        const detail = await getTagChange(this.change.id)
        if (reading !== this.reading) return
        this.detail = detail
        // Moved files have a list of their own, which fetches them.
        if (detail.what !== 'paths' && detail.listed) await this.moreFiles()
      } catch (error) {
        if (reading === this.reading) this.detailError = describeTagError(error, this.$t)
      }
    },
    async moreFiles(): Promise<void> {
      const { reading } = this
      this.loadingFiles = true
      try {
        const files = await getTagChangeFiles(this.change.id, this.files.length, FILES_PAGE)
        if (reading === this.reading) this.files.push(...files)
      } catch (error) {
        if (reading === this.reading) this.detailError = describeTagError(error, this.$t)
      } finally {
        if (reading === this.reading) this.loadingFiles = false
      }
    },
    pathsOf(id: string) {
      return async (offset: number, limit: number): Promise<PathRow[]> =>
        (await getTagChangeFiles(id, offset, limit)).map((file) => ({
          from: file.path,
          to: file.toPath,
          note: file.skipped.length ? this.skippedOf(file) : '',
        }))
    },
  },
}
</script>

<style scoped>
.tag-history-change {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-history-change__undo {
  align-self: flex-start;
}

.tag-history-change__files {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-history-change__file {
  display: flex;
  flex-direction: column;
}

.tag-history-change__path {
  margin-bottom: 6px;
  overflow-wrap: anywhere;
}

.tag-history-change__more {
  align-self: center;
}
</style>
