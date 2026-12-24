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
      <component
        :is="paired ? 'button' : 'span'"
        v-bind="
          paired
            ? {
                type: 'button',
                disabled: busy,
                'aria-haspopup': 'listbox',
                'aria-label': $t('tagging.pair.choose', { title }),
              }
            : {}
        "
        class="text-body-medium tag-review-row__track"
        :class="{ 'tag-review-row__track--none': paired && !track }"
        @click="paired && $emit('choose', file.id, $event.currentTarget as HTMLElement)"
      >
        <span v-if="paired" class="text-medium-emphasis tag-review-row__number">{{ number }}</span>
        <span class="tag-review-row__title">
          <template v-if="paired && !track">{{
            givenTo ? $t('tagging.pair.given', { file: givenTo }) : $t('tagging.pair.none')
          }}</template>
          <tag-change v-else-if="titleChange" :change="titleChange" />
          <template v-else>{{ title }}</template>
          <!-- The title stays as it is, so it would not show which track the
             - file was taken for. -->
          <span
            v-if="otherTrack"
            class="text-body-small text-medium-emphasis tag-review-row__other"
          >
            {{ $t('tagging.pair.track', { title: otherTrack }) }}
          </span>
        </span>
        <v-icon
          v-if="paired"
          icon="mdi-unfold-more-horizontal"
          size="16"
          class="tag-review-row__hint"
        />
      </component>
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
    <p
      v-if="doubts && !leftOut"
      class="text-body-small tag-review-row__doubt"
      :class="pair?.confidence === 'check' ? 'text-warning' : 'text-medium-emphasis'"
    >
      <v-icon icon="mdi-alert-outline" size="16" />
      {{ doubts }}
    </p>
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
import type { ReleaseTrack, TagFile, TagValueChange, TrackPair } from '@/services/connect/tagging'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, sameValues, valueText } from '@/services/library/tagEditing'
import { listeningId, songsToHear } from '@/services/library/listening'
import ListenButton from './ListenButton.vue'
import TagChange from './TagChange.vue'
import TagChangeRows from './TagChangeRows.vue'

const NO_CHANGES: TagValueChange[] = []

/** One file under review: which track it is, and what that changes. */
export default {
  name: 'TagReviewRow',
  components: { ListenButton, TagChange, TagChangeRows },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    changes: { type: Array as PropType<TagValueChange[]>, default: () => NO_CHANGES },
    /** Matched with a release, so the file is one of its tracks or none. */
    paired: { type: Boolean, default: false },
    pair: { type: Object as PropType<TrackPair>, default: undefined },
    track: { type: Object as PropType<ReleaseTrack>, default: undefined },
    /** The file that has the track this one would be. */
    givenTo: { type: String, default: '' },
    /** How many the release has: with one, its number says nothing. */
    discs: { type: Number, default: 1 },
    locked: { type: Boolean, default: false },
    busy: { type: Boolean, default: false },
    /** Its new values are in the file. */
    written: { type: Boolean, default: false },
    startOpen: { type: Boolean, default: false },
    /** Nothing is done to it; `optional` offers the choice. */
    leftOut: { type: Boolean, default: false },
    optional: { type: Boolean, default: false },
    /** It waits in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  emits: ['choose', 'take', 'menu'],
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
    number(): string {
      const { track } = this
      if (!track) return ''
      const number = track.number || String(track.position)
      return this.discs > 1 ? `${track.disc}-${number}` : number
    },
    titleChange(): TagValueChange | undefined {
      return this.changes.find(({ name }) => name === 'title')
    },
    /** The track's title, where the row shows another one. */
    otherTrack(): string {
      if (!this.track) return ''
      const shown = this.titleChange?.after ?? this.file.fields.title
      return sameValues('title', shown, [this.track.title]) ? '' : this.track.title
    },
    /** What does not agree, in words, also where the pair is certain. */
    doubts(): string {
      if (!this.pair?.track) return ''
      const notes = this.pair.notes.map((note) => {
        const words = this.$t(`tagging.pair.notes.${note}`)
        if (note !== 'length' || !this.track?.length) return words
        return `${words} (${formatDuration(this.file.duration)} / ${formatDuration(this.track.length)})`
      })
      if (notes.length) return notes.join(' · ')
      return this.pair.confidence === 'check' ? this.$t('tagging.pair.check') : ''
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

.tag-review-row__track {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  padding: 5px 10px;
  border: 0;
  border-radius: 8px;
  background: none;
  color: inherit;
  font: inherit;
  font-size: 0.9rem;
  text-align: left;
}

button.tag-review-row__track {
  cursor: pointer;
  transition: background 0.15s ease;
}

button.tag-review-row__track:hover:not(:disabled) {
  background: var(--beacon-hover);
}

.tag-review-row__track:focus-visible,
.tag-review-row__toggle:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: 1px;
}

.tag-review-row__track--none {
  color: rgb(var(--v-theme-warning));
}

.tag-review-row__number {
  flex: none;
  min-width: 1.8em;
  font-variant-numeric: tabular-nums;
}

.tag-review-row__title {
  font-weight: 600;
  min-width: 0;
}

.tag-review-row__other {
  display: block;
  font-weight: 400;
}

/* Says that the song can be another one; loud only when pointed at. */
.tag-review-row__hint {
  opacity: 0.35;
}

button.tag-review-row__track:hover .tag-review-row__hint {
  opacity: 1;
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

.tag-review-row__doubt {
  display: flex;
  align-items: center;
  gap: 6px;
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
