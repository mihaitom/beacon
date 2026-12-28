<template>
  <div class="tag-history-batch">
    <template v-if="inside">
      <v-btn
        variant="text"
        rounded="pill"
        size="small"
        prepend-icon="mdi-arrow-left"
        class="tag-history-batch__back"
        @click="$emit('look', null)"
      >
        {{ $t('tagging.bulk.title') }}
      </v-btn>
      <tag-history-change
        :key="inside.id"
        :change="inside"
        :busy="busy.includes(inside.id)"
        :refusal="refusals[inside.id]"
        @undo="$emit('undo', inside)"
      />
    </template>
    <!-- Kept, to come back to the same place in a long list. -->
    <div v-show="!inside" class="tag-history-batch__run">
      <tag-history-head :change="change" :refusal="refusals[change.id]" />
      <v-btn
        v-if="undoable"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-undo-variant"
        class="tag-history-batch__undo"
        :loading="busy.includes(change.id)"
        :disabled="busy.length > 0 || running"
        @click="$emit('undo-all')"
      >
        {{ $t('tagging.bulk.undo.button') }}
      </v-btn>
      <segmented-control
        v-if="choices.length"
        :model-value="shown"
        :options="choices"
        :label="$t('tools.tags.show.label')"
        dense
        class="tag-history-batch__shown"
        @update:model-value="show"
      />
      <p v-if="failure" class="text-body-small text-error" role="alert">{{ failure }}</p>
      <p v-if="!changes.length && loading" class="text-body-small text-medium-emphasis">
        {{ $t('common.loading') }}
      </p>
      <div v-if="changes.length" ref="albums" class="beacon-panel beacon-panel--flush">
        <tag-history-row
          v-for="one in changes"
          :key="one.id"
          :data-change="one.id"
          :change="one"
          :refusal="refusals[one.id]"
          @open="$emit('look', one)"
          @contextmenu="$emit('menu', $event, one)"
        />
      </div>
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
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import SegmentedControl, { type SegmentedOption } from '@/components/SegmentedControl.vue'
import { describeTagError, listTagChanges, type TagChangeSummary } from '@/services/connect/tagging'
import { useTagBulkStore } from '@/stores/tagBulk'
import { SETTLED_MS } from './settled'
import TagHistoryChange from './TagHistoryChange.vue'
import TagHistoryHead from './TagHistoryHead.vue'
import TagHistoryRow from './TagHistoryRow.vue'

const PAGE = 50

/** What one run over many albums wrote, or took back, with the albums in it.
 * One that is clicked takes the place of the run. Of another run it is another
 * one (`key`). */
export default {
  name: 'TagHistoryBatch',
  components: { SegmentedControl, TagHistoryChange, TagHistoryHead, TagHistoryRow },
  props: {
    change: { type: Object as PropType<TagChangeSummary>, required: true },
    /** The changes being undone, by id. */
    busy: { type: Array as PropType<string[]>, default: () => [] },
    /** Tags are being written: the run cannot be taken back beside that. */
    running: { type: Boolean, default: false },
    /** Why changes could not be taken back, by id. */
    refusals: { type: Object as PropType<Record<string, string>>, default: () => ({}) },
    /** The album that is looked at. */
    inside: { type: Object as PropType<TagChangeSummary | null>, default: null },
  },
  emits: {
    undo: (change: TagChangeSummary) => !!change,
    'undo-all': () => true,
    look: (change: TagChangeSummary | null) => change !== undefined,
    menu: (event: MouseEvent, change: TagChangeSummary) => !!event && !!change,
  },
  data() {
    return {
      shown: 'all' as 'all' | 'failed',
      // Which reading an answer is for.
      reading: 0,
      changes: [] as TagChangeSummary[],
      total: 0,
      loading: true,
      failure: '',
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  computed: {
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
      void this.read(0, Math.min(Math.max(this.changes.length, PAGE), 100))
    },
    async inside(now: TagChangeSummary | null, before: TagChangeSummary | null): Promise<void> {
      if (now || !before) return
      // Once the list around has scrolled to the top of the details.
      await new Promise((drawn) => requestAnimationFrame(() => requestAnimationFrame(drawn)))
      const albums = this.$refs.albums as HTMLElement | undefined
      const row = albums?.querySelector<HTMLElement>(
        `[data-change="${CSS.escape(before.id)}"] [data-list-row]`,
      )
      row?.focus({ preventScroll: true })
      row?.scrollIntoView?.({ block: 'center' })
    },
  },
  mounted() {
    // Not for each one the arrow keys pass by.
    this.timer = setTimeout(() => void this.read(0, PAGE), SETTLED_MS)
  },
  beforeUnmount() {
    clearTimeout(this.timer)
    this.reading += 1
  },
  methods: {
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
      clearTimeout(this.timer)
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
        const inside = page.changes.find(({ id }) => id === this.inside?.id)
        if (inside) this.$emit('look', inside)
        this.failure = ''
      } catch (error) {
        if (reading === this.reading) this.failure = describeTagError(error, this.$t)
      } finally {
        if (reading === this.reading) this.loading = false
      }
    },
  },
}
</script>

<style scoped>
.tag-history-batch,
.tag-history-batch__run {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.tag-history-batch__back {
  align-self: flex-start;
  margin: -6px 0 -8px -8px;
}

/* ListAndDetail has a way back of its own there, which leads here first. */
@container (max-width: 760px) {
  .tag-history-batch__back {
    display: none;
  }
}

.tag-history-batch__undo {
  align-self: flex-start;
}

.tag-history-batch__shown {
  width: fit-content;
}

.tag-history-batch__shown :deep(.segmented__option) {
  white-space: nowrap;
}

.tag-history-batch__more {
  align-self: center;
}
</style>
