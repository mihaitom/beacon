<template>
  <li
    class="tag-song-row"
    :class="{ 'tag-song-row--locked': disabled, 'tag-song-row--artist': artist }"
    @contextmenu="onMenu"
  >
    <input
      v-for="field in fields"
      :key="field"
      :value="text(field)"
      :inputmode="isNumber(field) ? 'numeric' : undefined"
      :disabled="disabled"
      :aria-label="`${$t(`tagging.fields.${field}`)}: ${name}`"
      :aria-invalid="invalid(field)"
      :title="invalid(field) ? $t('tagging.problem.number') : undefined"
      class="tag-song-row__input"
      :class="{
        'tag-song-row__input--number': isNumber(field),
        'tag-song-row__input--edited': edits && field in edits,
        'tag-song-row__input--invalid': invalid(field),
      }"
      spellcheck="false"
      autocomplete="off"
      @input="onInput(field, $event)"
    />
    <listen-button
      :song-id="listeningId(file, waiting)"
      :name="name"
      :load="() => songsToHear([file], waiting)"
      :disabled="file.locked === 'unreadable'"
    />
    <span class="text-body-small text-medium-emphasis tag-song-row__file">
      {{ name }}
      <template v-if="file.locked"> · {{ $t(`tagging.locked.${file.locked}`) }}</template>
    </span>
  </li>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { TagFields, TagFile } from '@/services/connect/tagging'
import { listeningId, songsToHear } from '@/services/library/listening'
import ListenButton from './ListenButton.vue'
import { fieldProblem, fileName, valueText } from '@/services/library/tagEditing'

const NUMBERS = ['disc', 'track']

/** One song of the album form. Plain inputs in a component of its own: an
 * album of 200 songs is 600 of them, which as Vuetify fields take seconds
 * to open, and typing in one must not draw the others again. */
export default {
  name: 'TagSongRow',
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    edits: { type: Object as PropType<TagFields>, default: undefined },
    disabled: { type: Boolean, default: false },
    /** Its artist can be edited too. */
    artist: { type: Boolean, default: false },
    /** It waits in the import folder. */
    waiting: { type: Boolean, default: false },
  },
  components: { ListenButton },
  emits: {
    menu: (event: MouseEvent, file: TagFile) => !!event && !!file,
    edit: (id: string, field: string, values: string[]) =>
      typeof id === 'string' && typeof field === 'string' && Array.isArray(values),
  },
  computed: {
    fields(): string[] {
      return [...NUMBERS, 'title', ...(this.artist ? ['artist'] : [])]
    },
    name(): string {
      return fileName(this.file.path)
    },
  },
  methods: {
    listeningId,
    songsToHear,
    isNumber(field: string): boolean {
      return NUMBERS.includes(field)
    },
    /** A field keeps the menu to paste and copy with. */
    onMenu(event: MouseEvent): void {
      if ((event.target as HTMLElement).closest('input')) return
      event.preventDefault()
      this.$emit('menu', event, this.file)
    },
    text(field: string): string {
      return valueText(this.edits?.[field] ?? this.file.fields[field])
    },
    invalid(field: string): boolean {
      return !!this.edits?.[field] && fieldProblem(field, this.edits[field]) !== ''
    },
    onInput(field: string, event: Event): void {
      const { value } = event.target as HTMLInputElement
      this.$emit('edit', this.file.id, field, value ? [value] : [])
    },
  },
}
</script>

<style scoped>
.tag-song-row {
  display: grid;
  grid-template-columns: 3.25rem 3.25rem minmax(0, 1fr) auto;
  align-items: center;
  gap: 4px 8px;
  padding: 10px 14px;
}

.tag-song-row--artist {
  grid-template-columns: 3.25rem 3.25rem minmax(0, 3fr) minmax(0, 2fr) auto;
}

.tag-song-row + .tag-song-row {
  border-top: 1px solid var(--beacon-hairline);
}

.tag-song-row__input {
  min-width: 0;
  padding: 5px 10px;
  /* The look of the app's fields (solo-filled); the edge is for the states. */
  border: 1px solid transparent;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.07);
  color: inherit;
  font: inherit;
  /* Below 16px a phone browser zooms in on it. */
  font-size: 1rem;
  transition: border-color 0.15s ease;
}

.tag-song-row__input:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -1px;
}

.tag-song-row__input--number {
  text-align: right;
  font-variant-numeric: tabular-nums;
}

.tag-song-row__input--edited {
  border-color: rgb(var(--v-theme-primary));
}

.tag-song-row__input--invalid {
  border-color: rgb(var(--v-theme-error));
}

.tag-song-row--locked .tag-song-row__input {
  opacity: 0.5;
}

.tag-song-row__file {
  grid-column: 3;
  overflow-wrap: anywhere;
}
</style>
