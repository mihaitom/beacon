<template>
  <li class="tag-review-row">
    <div class="tag-review-row__main">
      <div class="tag-review-row__side">
        <span class="text-body-medium tag-review-row__name">{{ title }}</span>
        <span class="text-body-small text-medium-emphasis tag-review-row__name">
          {{ [name, duration].filter(Boolean).join(' · ') }}
        </span>
      </div>
      <template v-if="paired">
        <v-icon icon="mdi-arrow-right" size="16" class="tag-review-row__arrow" />
        <button
          type="button"
          class="tag-review-row__track"
          aria-haspopup="listbox"
          :disabled="busy"
          :aria-label="$t('tagging.pair.choose', { title })"
          @click="$emit('choose', file.id, $event.currentTarget as HTMLElement)"
        >
          <span class="tag-review-row__side">
            <span
              class="text-body-medium tag-review-row__name"
              :class="{ 'text-medium-emphasis': !track }"
            >
              {{ track ? track.title : $t('tagging.pair.none') }}
            </span>
            <span v-if="track" class="text-body-small text-medium-emphasis">{{ trackLine }}</span>
          </span>
          <v-icon icon="mdi-unfold-more-horizontal" size="18" />
        </button>
      </template>
    </div>
    <p v-if="doubts" class="text-body-small text-warning tag-review-row__doubt">
      <v-icon icon="mdi-alert-outline" size="16" />
      {{ doubts }}
    </p>
    <p v-if="locked" class="text-body-small text-error">
      {{ $t(`tagging.locked.${file.locked}`) }}
    </p>
    <template v-else>
      <button
        v-if="changes.length"
        type="button"
        class="text-body-small text-medium-emphasis tag-review-row__toggle"
        :aria-expanded="open"
        @click="open = !open"
      >
        <v-icon :icon="open ? 'mdi-chevron-down' : 'mdi-chevron-right'" size="16" />
        {{ summary }}
      </button>
      <p v-else class="text-body-small text-medium-emphasis">{{ $t('tagging.noChanges') }}</p>
      <tag-change-rows v-if="open" :changes="changes" class="tag-review-row__changes" />
    </template>
  </li>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { ReleaseTrack, TagFile, TagValueChange, TrackPair } from '@/services/connect/tagging'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, groupOf, valueText } from '@/services/library/tagEditing'
import TagChangeRows from './TagChangeRows.vue'

const NO_CHANGES: TagValueChange[] = []

/** One file under review: which track it is, and what that changes. */
export default {
  name: 'TagReviewRow',
  components: { TagChangeRows },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => NO_CHANGES },
    /** Matched with a release, so the file is one of its tracks or none. */
    paired: { type: Boolean, default: false },
    pair: { type: Object as PropType<TrackPair>, default: undefined },
    track: { type: Object as PropType<ReleaseTrack>, default: undefined },
    locked: { type: Boolean, default: false },
    busy: { type: Boolean, default: false },
    startOpen: { type: Boolean, default: false },
  },
  emits: ['choose'],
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
    duration(): string {
      return formatDuration(this.file.duration) ?? ''
    },
    trackLine(): string {
      const { track } = this
      if (!track) return ''
      const number = `${track.disc}-${track.number || track.position}`
      return [number, formatDuration(track.length)].filter(Boolean).join(' · ')
    },
    /** Why the pair is worth a look, in words. */
    doubts(): string {
      if (!this.pair || this.pair.confidence !== 'check') return ''
      const notes = this.pair.notes.map((note) => this.$t(`tagging.pair.notes.${note}`))
      return notes.join(' · ') || this.$t('tagging.pair.check')
    },
    /** The names of what changes, an artist's four fields as one. */
    summary(): string {
      const groups = [...new Set(this.changes.map(({ name }) => groupOf(name)))]
      return groups.map((key) => this.$t(`tagging.fields.${key}`)).join(', ')
    },
  },
}
</script>

<style scoped>
.tag-review-row {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 18px;
}

.tag-review-row + .tag-review-row {
  border-top: 1px solid var(--beacon-hairline);
}

.tag-review-row__main {
  display: flex;
  align-items: center;
  gap: 12px;
}

.tag-review-row__side {
  display: flex;
  flex: 1 1 0;
  flex-direction: column;
  min-width: 0;
}

.tag-review-row__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tag-review-row__arrow {
  flex: none;
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.tag-review-row__track {
  appearance: none;
  display: flex;
  flex: 1 1 0;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 4px 10px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.tag-review-row__track:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.tag-review-row__track:focus-visible,
.tag-review-row__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.tag-review-row__doubt {
  display: flex;
  align-items: center;
  gap: 6px;
}

.tag-review-row__toggle {
  appearance: none;
  align-self: flex-start;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: none;
  text-align: left;
  cursor: pointer;
}

.tag-review-row__changes {
  padding: 4px 0 6px 22px;
}

@media (max-width: 600px) {
  .tag-review-row__main {
    flex-direction: column;
    align-items: stretch;
  }

  .tag-review-row__arrow {
    display: none;
  }

  .tag-review-row__side {
    flex: none;
  }
}
</style>
