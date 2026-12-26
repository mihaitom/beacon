<template>
  <span v-if="length" class="length-compared">
    <span class="text-body-medium">{{ formatDuration(length) }}</span>
    <span v-if="gap !== null" class="text-body-small" :class="tone">{{ said }}</span>
  </span>
</template>

<script lang="ts">
import { formatDuration } from '@/services/library/songFormat'

/** Seconds between two pressings of the same cut. */
const SAME = 3
/** connect takes no song for the file's beyond that (tag_match.py). */
const ANOTHER = 7

/** How long a song is, against the file it is held to. */
export default {
  name: 'LengthCompared',
  props: {
    /** In seconds, 0 where nobody knows. */
    length: { type: Number, required: true },
    file: { type: Number, required: true },
  },
  computed: {
    gap(): number | null {
      return this.file > 0 ? Math.round(this.length) - Math.round(this.file) : null
    },
    said(): string {
      const gap = this.gap ?? 0
      if (Math.abs(gap) <= SAME) return this.$t('tagging.single.length.fits')
      const by = formatDuration(Math.abs(gap))
      return this.$t(`tagging.single.length.${gap > 0 ? 'longer' : 'shorter'}`, { by })
    },
    tone(): string {
      const off = Math.abs(this.gap ?? 0)
      if (off <= SAME) return 'text-success'
      return off > ANOTHER ? 'text-warning' : 'text-medium-emphasis'
    },
  },
  methods: { formatDuration },
}
</script>

<style scoped>
.length-compared {
  display: flex;
  flex: none;
  flex-direction: column;
  align-items: flex-end;
  font-variant-numeric: tabular-nums;
}
</style>
