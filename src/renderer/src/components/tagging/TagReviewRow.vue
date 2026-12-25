<template>
  <div class="tag-review-row" @contextmenu.prevent="$emit('menu', $event, file)">
    <div class="tag-review-row__main" :class="{ 'tag-review-row__main--out': leftOut }">
      <span class="text-body-small text-medium-emphasis tag-review-row__file" :title="file.path">
        <v-checkbox-btn
          v-if="optional"
          :model-value="!leftOut"
          :disabled="file.locked === 'unreadable'"
          :aria-label="$t('importing.bench.include', { title })"
          color="primary"
          density="compact"
          class="tag-review-row__tick"
          @update:model-value="$emit('take', !!$event)"
        />
        <listen-button
          :song-id="listeningId(file, waiting)"
          :name="title"
          :load="() => songsToHear([file], waiting)"
          :disabled="file.locked === 'unreadable'"
        />
        <span class="tag-review-row__name">{{ name }}</span>
      </span>
      <span class="text-body-medium tag-review-row__title">
        <tag-change v-if="titleChange" :change="titleChange" />
        <template v-else>{{ title }}</template>
      </span>
      <v-icon
        v-if="written"
        icon="mdi-check-circle"
        size="20"
        color="success"
        class="tag-review-row__state"
        :aria-label="$t('tagging.written')"
      />
      <button
        v-else-if="!locked && !leftOut && changes.length"
        type="button"
        class="text-body-small text-medium-emphasis tag-review-row__toggle"
        :aria-expanded="open"
        :aria-label="`${$t('tagging.whatChanges')}: ${title}`"
        @click="open = !open"
      >
        {{ $t('tagging.fieldCount', { n: $n(changes.length) }, changes.length) }}
        <v-icon :icon="open ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="16" />
      </button>
      <span
        v-else-if="!locked && !leftOut"
        class="text-body-small text-medium-emphasis tag-review-row__toggle"
      >
        {{ $t('tagging.unchanged') }}
      </span>
    </div>
    <slot name="about" />
    <p v-if="locked" class="text-body-small text-error">
      {{ $t(`tagging.locked.${file.locked}`) }}
    </p>
    <tag-change-rows
      v-else-if="open && changes.length"
      :changes="changes"
      class="tag-review-row__changes"
    />
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagFile, TagValueChange } from '@/services/connect/tagging'
import { fileName, valueText } from '@/services/library/tagEditing'
import { listeningId, songsToHear } from '@/services/library/listening'
import ListenButton from './ListenButton.vue'
import TagChange from './TagChange.vue'
import TagChangeRows from './TagChangeRows.vue'

const NO_CHANGES: TagValueChange[] = []

/** One file under review, and what changes in it. */
export default {
  name: 'TagReviewRow',
  components: { ListenButton, TagChange, TagChangeRows },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => NO_CHANGES },
    locked: { type: Boolean, default: false },
    /** Its new values are in the file. */
    written: { type: Boolean, default: false },
    startOpen: { type: Boolean, default: false },
    /** Nothing is done to it; `optional` offers the choice. */
    leftOut: { type: Boolean, default: false },
    optional: { type: Boolean, default: false },
    /** It waits in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  emits: ['take', 'menu'],
  data() {
    return { open: this.startOpen }
  },
  computed: {
    name(): string {
      return fileName(this.file.path)
    },
    title(): string {
      return valueText(this.file.fields.title) || this.name
    },
    titleChange(): TagValueChange | undefined {
      return this.changes.find(({ name }) => name === 'title')
    },
  },
  methods: { listeningId, songsToHear },
}
</script>

<style scoped>
.tag-review-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 6px 16px;
}

.tag-review-row {
  border-bottom: 1px solid var(--beacon-hairline);
}

.tag-review-row__main {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr) minmax(7rem, auto);
  align-items: center;
  gap: 14px;
  min-height: 36px;
}

/* Its tick stays as clear as the others. */
.tag-review-row__main--out > :not(.tag-review-row__file),
.tag-review-row__main--out .tag-review-row__name {
  opacity: 0.45;
}

.tag-review-row__file {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}

.tag-review-row__tick {
  flex: none;
}

.tag-review-row__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-review-row__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.tag-review-row__title {
  font-weight: 600;
  min-width: 0;
}

.tag-review-row__state {
  justify-self: end;
}

.tag-review-row__toggle {
  appearance: none;
  justify-self: end;
  padding: 2px 4px;
  border: 0;
  border-radius: 4px;
  background: none;
  font: inherit;
  font-size: 0.75rem;
  white-space: nowrap;
}

button.tag-review-row__toggle {
  cursor: pointer;
}

.tag-review-row__changes {
  padding: 4px 0 10px;
}

@container (max-width: 620px) {
  .tag-review-row__main {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .tag-review-row__file {
    grid-column: 1 / -1;
  }
}
</style>
