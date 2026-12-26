<template>
  <button
    type="button"
    class="song-assign"
    :class="{ 'song-assign--current': current }"
    :aria-current="current || undefined"
  >
    <release-thumb :release="option?.release" />
    <span class="song-assign__names">
      <span class="text-body-medium song-assign__cut song-assign__title" :title="title">
        {{ title }}
      </span>
      <span class="text-body-small text-medium-emphasis song-assign__cut" :title="becomes">
        {{ becomes }}
      </span>
    </span>
    <span v-if="state" class="text-body-small song-assign__state" :class="state.colour">
      <v-icon v-if="state.icon" :icon="state.icon" size="16" />
      {{ state.text }}
    </span>
  </button>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SongOption, TagFile } from '@/services/connect/tagging'
import { isOpen, withRightTags, type SongChoice } from '@/services/library/songAssigning'
import { fileName, valueText } from '@/services/library/tagEditing'
import ReleaseThumb from './ReleaseThumb.vue'

interface State {
  text: string
  colour: string
  icon?: string
}

/** One file that belongs to no album with the others, and in a line what is
 * to become of it. What else it could be is beside the list
 * (SongAssignDetail.vue). */
export default {
  name: 'SongAssignRow',
  components: { ReleaseThumb },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    choice: { type: Object as PropType<SongChoice>, required: true },
    /** It is the one shown beside the list. */
    current: { type: Boolean, default: false },
    locked: { type: Boolean, default: false },
    written: { type: Boolean, default: false },
    failed: { type: Boolean, default: false },
  },
  computed: {
    title(): string {
      return valueText(this.file.fields.title) || fileName(this.file.path)
    },
    option(): SongOption | undefined {
      const { choice } = this
      return choice.kind === 'song' || choice.kind === 'one' ? choice.option : undefined
    },
    becomes(): string {
      const { option, choice } = this
      if (option) return `${option.artist} - ${option.title} · ${option.album}`
      const files =
        choice.kind === 'there' ? choice.there.files : choice.kind === 'one' ? choice.files : []
      const right = withRightTags(files)
      if (right) return `${right.artist} - ${right.title} · ${right.album}`
      if (files.length) return fileName(this.file.path)
      return choice.kind === 'open'
        ? fileName(this.file.path)
        : choice.kind === 'keep' || choice.kind === 'clear'
          ? this.$t(`tagging.single.${choice.kind}`)
          : ''
    },
    state(): State | null {
      const say = (key: string, colour: string, icon?: string): State => ({
        text: this.$t(key),
        colour,
        icon,
      })
      if (this.written) return say('tagging.written', 'text-success', 'mdi-check-circle')
      if (this.failed) return say('tagging.single.failed', 'text-error', 'mdi-alert-circle-outline')
      if (this.choice.kind === 'one') {
        if (isOpen(this.choice)) return say('tagging.single.open', 'text-warning')
        return this.choice.keep === this.file.id
          ? say('tagging.single.staysThis', 'text-primary', 'mdi-check')
          : say('tagging.single.goes', 'text-primary', 'mdi-delete-outline')
      }
      if (this.locked) return say('tagging.single.locked', 'text-error', 'mdi-lock-outline')
      if (this.choice.kind === 'open') return say('tagging.single.open', 'text-warning')
      if (this.choice.kind === 'there') {
        const { files } = this.choice.there
        const mine = files.find(({ id }) => id === this.file.id)
        const key = !withRightTags(files)
          ? 'thereWrong'
          : mine?.worse
            ? 'thereBetter'
            : files.some(({ worse }) => worse)
              ? 'thereWorse'
              : 'thereSame'
        return say(`tagging.single.${key}`, 'text-warning')
      }
      if (this.option?.there?.double) return say('tagging.single.double', 'text-warning')
      if (this.option?.there) return say('tagging.single.completes', 'text-primary')
      return this.option ? say('tagging.single.chosen', 'text-primary', 'mdi-check') : null
    },
  },
}
</script>

<style scoped>
.song-assign {
  appearance: none;
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  min-width: 0;
  padding: 8px 14px;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: background 0.15s ease;
}

.song-assign:hover {
  background: var(--beacon-hover);
}

.song-assign:focus-visible {
  outline: 2px solid rgb(var(--v-theme-primary));
  outline-offset: -2px;
}

.song-assign--current {
  background: rgba(var(--v-theme-primary), 0.1);
  box-shadow: inset 3px 0 rgb(var(--v-theme-primary));
}

.song-assign__names {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.song-assign__title {
  font-weight: 600;
}

.song-assign__cut {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.song-assign__state {
  display: flex;
  flex: none;
  align-items: center;
  gap: 4px;
}
</style>
