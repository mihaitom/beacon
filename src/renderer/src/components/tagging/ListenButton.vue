<template>
  <v-btn
    :icon="playing ? 'mdi-stop' : 'mdi-headphones'"
    variant="text"
    density="comfortable"
    size="small"
    :color="playing ? 'primary' : undefined"
    :class="{ 'text-medium-emphasis': !playing }"
    :disabled="disabled || heardByGuests"
    :loading="loading"
    :title="playing ? $t('library.previewStop') : $t('library.preview')"
    :aria-label="`${playing ? $t('library.previewStop') : $t('library.preview')}: ${name}`"
    @click.prevent.stop="toggle"
  />
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { emitter } from '@/emitter'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import { loadForPreview } from '@/services/playback/previewLoading'
import { usePlaybackStore } from '@/stores/playback'
import type { Song } from '@/types/library'

/** Plays an excerpt of one song over the queue, which waits; a second click
 * ends it. */
export default {
  name: 'ListenButton',
  props: {
    /** As the player knows it, to tell whether it is the one playing. */
    songId: { type: String, required: true },
    name: { type: String, required: true },
    load: { type: Function as PropType<() => Promise<Song[]>>, required: true },
    disabled: { type: Boolean, default: false },
  },
  data() {
    return { loading: false }
  },
  computed: {
    heardByGuests(): boolean {
      return previewHeardByGuests()
    },
    playing(): boolean {
      const playback = usePlaybackStore()
      return !!playback.preview && playback.currentSong?.id === this.songId
    },
  },
  methods: {
    async toggle(): Promise<void> {
      if (this.playing) return usePlaybackStore().endPreview()
      if (this.loading) return
      this.loading = true
      try {
        const songs = await loadForPreview(this.load)
        if (songs?.length) await usePlaybackStore().startTracksPreview(songs)
      } catch (error) {
        console.error('[listen] The song could not be loaded:', error)
        emitter.emit('toast', {
          level: 'error',
          title: this.name,
          message: this.$t('library.songsUnavailable'),
        })
      } finally {
        this.loading = false
      }
    },
  },
}
</script>
