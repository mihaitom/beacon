<template>
  <div class="tag-history-change" @contextmenu="$emit('menu', $event, change)">
    <div class="tag-history-change__row">
      <button
        type="button"
        class="tag-history-change__toggle"
        :aria-expanded="opened"
        @click="toggle"
      >
        <cover-art
          v-if="change.coverArt"
          :cover-art-id="change.coverArt"
          :size="42"
          class="tag-history-change__cover"
        />
        <span v-else class="tag-history-change__icon">
          <v-icon
            :icon="change.what === 'paths' ? 'mdi-folder-edit-outline' : 'mdi-tag-outline'"
            size="20"
          />
        </span>
        <span class="tag-history-change__text">
          <span class="text-body-medium tag-history-change__name">{{ change.name }}</span>
          <span class="text-body-small text-medium-emphasis">{{ lineOf(change) }}</span>
        </span>
      </button>
      <v-btn
        v-if="change.undoable && !change.undone"
        variant="text"
        rounded="pill"
        size="small"
        :prepend-icon="change.kind === 'undo' ? 'mdi-redo-variant' : 'mdi-undo-variant'"
        :loading="busy.includes(change.id)"
        @click="$emit('undo', change)"
      >
        {{ $t(change.kind === 'undo' ? 'tools.tags.redo' : 'common.undo') }}
      </v-btn>
    </div>

    <div v-if="opened" class="tag-history-change__files">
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
import CoverArt from '@/components/library/CoverArt.vue'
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

/** Files drawn at a time: an album of 200 songs with twenty new values
 * each is a page of its own. */
const FILES_PAGE = 25

/** One change of the history, and once opened what it did to which file. */
export default {
  name: 'TagHistoryChange',
  components: { CoverArt, PathList, TagChangeRows },
  props: {
    change: { type: Object as PropType<TagChangeSummary>, required: true },
    /** The changes being undone, by id. More than one: they wait in line. */
    busy: { type: Array as PropType<string[]>, default: () => [] },
  },
  emits: ['undo', 'menu'],
  data() {
    return {
      opened: false,
      // Which opening an answer is for: it can be closed and opened again.
      opening: 0,
      detail: null as TagChange | null,
      detailError: '',
      files: [] as TagChangedFile[],
      loadingFiles: false,
    }
  },
  beforeUnmount() {
    this.opening += 1
  },
  methods: {
    fileName,
    lineOf(change: TagChangeSummary): string {
      const when = new Date(change.createdAt * 1000).toLocaleTimeString(this.$i18n.locale, {
        timeStyle: 'short',
      })
      const files = change.what === 'paths' ? 'tools.tags.renamed' : 'tools.tags.files'
      const parts = [when]
      // "0 files" would look as if there had been none to write.
      if (change.total || change.state === 'done') {
        parts.push(this.$t(files, { n: this.$n(change.total) }, change.total))
      }
      if (change.kind === 'undo') parts.push(this.$t('tools.tags.wasUndo'))
      if (change.state !== 'done') parts.push(this.$t(`tools.tags.state.${change.state}`))
      if (change.undone) parts.push(this.$t('tools.tags.undone'))
      return parts.join(' · ')
    },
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
    async toggle(): Promise<void> {
      this.detail = null
      this.detailError = ''
      this.files = []
      this.loadingFiles = false
      const opening = ++this.opening
      this.opened = !this.opened
      if (!this.opened) return
      try {
        const detail = await getTagChange(this.change.id)
        if (opening !== this.opening) return
        this.detail = detail
        // Moved files have a list of their own, which fetches them.
        if (detail.what !== 'paths' && detail.listed) await this.moreFiles()
      } catch (error) {
        if (opening === this.opening) this.detailError = describeTagError(error, this.$t)
      }
    },
    async moreFiles(): Promise<void> {
      const { opening } = this
      this.loadingFiles = true
      try {
        const files = await getTagChangeFiles(this.change.id, this.files.length, FILES_PAGE)
        if (opening === this.opening) this.files.push(...files)
      } catch (error) {
        if (opening === this.opening) this.detailError = describeTagError(error, this.$t)
      } finally {
        if (opening === this.opening) this.loadingFiles = false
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
.tag-history-change__row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-right: 14px;
}

.tag-history-change__toggle {
  appearance: none;
  display: flex;
  flex: 1;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 10px 14px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.tag-history-change__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.tag-history-change__cover {
  flex: none;
}

.tag-history-change__icon {
  display: grid;
  flex: none;
  place-items: center;
  width: 42px;
  height: 42px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgb(var(--v-theme-primary));
}

.tag-history-change__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.tag-history-change__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-history-change__files {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 4px 16px 16px;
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
