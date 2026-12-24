<template>
  <img v-if="cover" :src="cover" alt="" class="edition-image" />
  <v-icon v-else icon="mdi-album" size="22" />
</template>

<script lang="ts">
import { editionCover } from '@/services/library/editionCovers'

/** The small cover of an edition at MusicBrainz, filling what it is in. */
export default {
  name: 'EditionImage',
  props: {
    /** Its id; nothing for an album that was not found. */
    release: { type: String, default: '' },
  },
  data() {
    return { cover: '', left: new AbortController() }
  },
  watch: {
    // Only the rows on screen exist, and one is given another album as the
    // list scrolls.
    release: {
      immediate: true,
      handler() {
        void this.load()
      },
    },
  },
  beforeUnmount() {
    this.left.abort()
  },
  methods: {
    async load(): Promise<void> {
      const { release } = this
      this.left.abort()
      this.left = new AbortController()
      const { signal } = this.left
      this.cover = ''
      if (!release) return
      try {
        const cover = await editionCover(release, signal)
        if (!signal.aborted) this.cover = cover
      } catch (error) {
        // Only there to recognise the album by.
        if (!signal.aborted) console.warn('[importing] no small cover:', error)
      }
    },
  },
}
</script>

<style scoped>
.edition-image {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
</style>
