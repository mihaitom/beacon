<template>
  <list-row
    :name="title"
    :artist="valueText(file.fields.artist)"
    :which="twin ? about : ''"
    :line="becomes"
    :state="state?.text"
    :chosen="state?.chosen"
    :tone="state?.tone"
    opens
    :current="current"
    :hears="file.id"
    :load="file.locked === 'unreadable' ? null : () => songsToHear([file], false)"
    @open="$emit('open')"
  >
    <template #cover><release-thumb :release="option?.release" /></template>
  </list-row>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { SongOption, TagFile } from '@/services/connect/tagging'
import ListRow from '@/components/tools/ListRow.vue'
import { songsToHear } from '@/services/library/listening'
import { isOpen, withRightTags, type SongChoice } from '@/services/library/songAssigning'
import { formatDuration } from '@/services/library/songFormat'
import { fileName, valueText } from '@/services/library/tagEditing'
import ReleaseThumb from './ReleaseThumb.vue'

interface State {
  text: string
  /** Somebody decided it. */
  chosen?: boolean
  tone?: 'warning' | 'success' | 'error'
}

/** One file that belongs to no album with the others, and in a line what is
 * to become of it. What else it could be is beside the list
 * (SongAssignDetail.vue). */
export default {
  name: 'SongAssignRow',
  components: { ListRow, ReleaseThumb },
  props: {
    file: { type: Object as PropType<TagFile>, required: true },
    choice: { type: Object as PropType<SongChoice>, required: true },
    /** It is the one shown beside the list. */
    current: { type: Boolean, default: false },
    /** Another file of the list has the same title and artist: without its
     * own name and length it looks like the same question twice. */
    twin: { type: Boolean, default: false },
    locked: { type: Boolean, default: false },
    written: { type: Boolean, default: false },
    failed: { type: Boolean, default: false },
  },
  emits: { open: () => true },
  methods: { songsToHear, valueText },
  computed: {
    title(): string {
      return valueText(this.file.fields.title) || fileName(this.file.path)
    },
    about(): string {
      const { duration, path } = this.file
      return [formatDuration(duration || null), fileName(path)].filter(Boolean).join(' · ')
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
      const say = (key: string, tone?: State['tone']): State => ({ text: this.$t(key), tone })
      const chosen = (key: string): State => ({ text: this.$t(key), chosen: true })
      if (this.written) return say('tagging.written', 'success')
      if (this.failed) return say('tagging.single.failed', 'error')
      if (this.choice.kind === 'one') {
        if (isOpen(this.choice)) return say('tagging.single.open', 'warning')
        return chosen(`tagging.single.${this.choice.keep === this.file.id ? 'staysThis' : 'goes'}`)
      }
      if (this.locked) return say('tagging.single.locked', 'error')
      if (this.choice.kind === 'open') return say('tagging.single.open', 'warning')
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
        return say(`tagging.single.${key}`, 'warning')
      }
      if (this.option?.there?.double) return say('tagging.single.double', 'warning')
      if (this.option?.there) return chosen('tagging.single.completes')
      return this.option ? chosen('tagging.single.chosen') : null
    },
  },
}
</script>
