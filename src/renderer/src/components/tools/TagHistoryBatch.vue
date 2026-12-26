<template>
  <div class="tag-history-batch">
    <div class="tag-history-batch__row">
      <button
        type="button"
        class="tag-history-batch__toggle"
        :aria-expanded="opened"
        @click="toggle"
      >
        <span class="tag-history-batch__icon">
          <v-icon icon="mdi-tag-multiple-outline" size="20" />
        </span>
        <span class="tag-history-batch__text">
          <span class="text-body-medium">{{ $t('tagging.bulk.title') }}</span>
          <span class="text-body-small text-medium-emphasis">{{ line }}</span>
        </span>
        <v-icon :icon="opened ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="20" />
      </button>
      <v-btn
        v-if="undoable"
        variant="text"
        rounded="pill"
        size="small"
        prepend-icon="mdi-undo-variant"
        :loading="undoing"
        :disabled="busy.length > 0 || running"
        @click="undoAll"
      >
        {{ $t('tagging.bulk.undo.button') }}
      </v-btn>
    </div>
    <p v-if="failure" class="text-body-small text-error tag-history-batch__note" role="alert">
      {{ failure }}
    </p>
    <template v-if="opened">
      <segmented-control
        v-if="choices.length"
        :model-value="shown"
        :options="choices"
        :label="$t('tools.tags.show.label')"
        dense
        class="tag-history-batch__shown"
        @update:model-value="show"
      />
      <p
        v-if="!changes.length && loading"
        class="text-body-small text-medium-emphasis tag-history-batch__note"
      >
        {{ $t('common.loading') }}
      </p>
      <ul v-else class="tag-history-batch__changes">
        <li v-for="one in changes" :key="one.id" class="tag-history-batch__change">
          <tag-history-change
            :change="one"
            :busy="busy"
            @undo="$emit('undo', $event)"
            @menu="(event, of) => $emit('menu', event, of)"
          />
        </li>
      </ul>
      <v-btn
        v-if="changes.length < total"
        variant="text"
        size="small"
        class="tag-history-batch__more"
        :loading="loading"
        @click="more"
      >
        {{ $t('tools.missing.more') }}
      </v-btn>
    </template>
    <ask-dialog ref="ask" />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import AskDialog from '@/components/AskDialog.vue'
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import { describeTagError, listTagChanges, type TagChangeSummary } from '@/services/connect/tagging'
import { useTagBulkStore } from '@/stores/tagBulk'
import TagHistoryChange from './TagHistoryChange.vue'

const PAGE = 50

/** What one run over many albums wrote, or took back: an entry of its own,
 * with the albums in it. */
export default {
  name: 'TagHistoryBatch',
  components: { AskDialog, SegmentedControl, TagHistoryChange },
  props: {
    change: { type: Object as PropType<TagChangeSummary>, required: true },
    /** The changes being undone, by id. */
    busy: { type: Array as PropType<string[]>, default: () => [] },
    /** Tags are being written: the run cannot be taken back beside that. */
    running: { type: Boolean, default: false },
  },
  emits: ['undo', 'menu'],
  data() {
    return {
      opened: false,
      shown: 'all' as 'all' | 'failed',
      // Which reading an answer is for.
      reading: 0,
      changes: [] as TagChangeSummary[],
      total: 0,
      loading: false,
      undoing: false,
      failure: '',
    }
  },
  computed: {
    line(): string {
      const { batch, createdAt, kind, state, undone } = this.change
      const { since, albums, failed } = batch!
      const times = new Intl.DateTimeFormat(this.$i18n.locale, { timeStyle: 'short' })
      const parts = [
        times.formatRange(since * 1000, createdAt * 1000),
        this.$t('tools.tags.albums', { n: this.$n(albums) }, albums),
      ]
      if (kind === 'undo') parts.push(this.$t('tools.tags.wasUndo'))
      if (failed) parts.push(this.$t('tools.tags.failures', { n: this.$n(failed) }, failed))
      if (state === 'running') parts.push(this.$t('tools.tags.state.running'))
      if (undone) parts.push(this.$t('tools.tags.undone'))
      return parts.join(' · ')
    },
    /** None where all of them failed, or none did. */
    choices(): SegmentedOption[] {
      const { albums, failed } = this.change.batch!
      if (!albums || !failed) return []
      return [
        { value: 'all', title: this.$t('tools.tags.show.all') },
        { value: 'failed', title: this.$t('tools.tags.show.failed', { n: this.$n(failed) }) },
      ]
    },
    /** Only the library's present run can be taken back as a whole. */
    undoable(): boolean {
      const { run } = useTagBulkStore()
      return this.change.kind === 'save' && run?.id === this.change.batch!.run && run.undoable > 0
    },
  },
  watch: {
    /** The history was read again, so something changed. */
    change(): void {
      if (this.opened) void this.read(0, Math.min(Math.max(this.changes.length, PAGE), 100))
    },
  },
  beforeUnmount() {
    this.reading += 1
  },
  methods: {
    async toggle(): Promise<void> {
      this.opened = !this.opened
      this.failure = ''
      this.changes = []
      if (this.opened) await this.read(0, PAGE)
      else this.reading += 1
    },
    show(which: string): Promise<void> {
      this.shown = which === 'failed' ? 'failed' : 'all'
      this.changes = []
      this.total = 0
      return this.read(0, PAGE)
    },
    more(): Promise<void> {
      return this.read(this.changes.length, PAGE)
    },
    async read(offset: number, limit: number): Promise<void> {
      const reading = ++this.reading
      this.loading = true
      try {
        const { batch, kind } = this.change
        const failed = this.shown === 'failed' && this.choices.length > 0
        const page = await listTagChanges({ batch: batch!.run, kind, failed, offset, limit })
        if (reading !== this.reading) return
        const before = this.changes.slice(0, offset)
        const known = new Set(before.map(({ id }) => id))
        this.changes = [...before, ...page.changes.filter(({ id }) => !known.has(id))]
        this.total = page.total
        this.failure = ''
      } catch (error) {
        if (reading === this.reading) this.failure = describeTagError(error, this.$t)
      } finally {
        if (reading === this.reading) this.loading = false
      }
    },
    async undoAll(): Promise<void> {
      const n = useTagBulkStore().run?.undoable ?? 0
      const agreed = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: this.$t('tagging.bulk.undo.title', { n: this.$n(n) }, n),
        lines: [this.$t('tagging.bulk.undo.text')],
        confirm: this.$t('common.undo'),
        cancel: this.$t('common.cancel'),
      })
      if (!agreed) return
      this.undoing = true
      this.failure = ''
      try {
        await useTagBulkStore().undo()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.undoing = false
      }
    },
  },
}
</script>

<style scoped>
.tag-history-batch__row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding-right: 14px;
}

.tag-history-batch__toggle {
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

.tag-history-batch__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.tag-history-batch__icon {
  display: grid;
  flex: none;
  place-items: center;
  width: 42px;
  height: 42px;
  border-radius: 6px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgb(var(--v-theme-primary));
}

.tag-history-batch__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.tag-history-batch__text {
  flex: 1;
}

.tag-history-batch__shown {
  width: fit-content;
  margin: 0 14px 10px 42px;
}

.tag-history-batch__note {
  padding: 0 14px 12px;
}

.tag-history-batch__changes {
  list-style: none;
  margin: 0;
  padding-left: 28px;
}

.tag-history-batch__change {
  border-top: 1px solid var(--beacon-hairline);
}

.tag-history-batch__more {
  display: flex;
  margin: 4px auto 8px;
}
</style>
