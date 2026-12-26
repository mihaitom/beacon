<template>
  <span v-intersect.once="onSight" class="release-thumb">
    <img v-if="cover" :src="cover" alt="" class="release-thumb__image" />
    <v-icon v-else :icon="release ? 'mdi-album' : 'mdi-help'" size="22" />
  </span>
</template>

<script lang="ts">
import { editionCover } from '@/services/library/editionCovers'

/** A release's small cover, to recognise the album by. */
export default {
  name: 'ReleaseThumb',
  props: {
    /** Its id at MusicBrainz, '' while none is chosen. */
    release: { type: String, default: '' },
  },
  data() {
    return {
      cover: '',
      left: null as AbortController | null,
      /** A list can have hundreds, and the archive is slow. */
      seen: typeof IntersectionObserver === 'undefined',
    }
  },
  computed: {
    wanted(): string {
      return this.seen ? this.release : ''
    },
  },
  watch: {
    wanted: {
      immediate: true,
      async handler(release: string) {
        this.left?.abort()
        this.cover = ''
        if (!release) return
        const left = (this.left = new AbortController())
        try {
          const cover = await editionCover(release, left.signal)
          if (!left.signal.aborted) this.cover = cover
        } catch (error) {
          if (!left.signal.aborted) console.warn('[tagging] no small cover:', error)
        }
      },
    },
  },
  beforeUnmount() {
    this.left?.abort()
  },
  methods: {
    onSight(seen: boolean): void {
      if (seen) this.seen = true
    },
  },
}
</script>

<style scoped>
.release-thumb {
  position: relative;
  display: grid;
  flex: none;
  place-items: center;
  width: 48px;
  height: 48px;
  overflow: hidden;
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgba(var(--v-theme-on-surface), 0.35);
}

.release-thumb__image {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
}
</style>
