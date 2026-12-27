<template>
  <v-btn
    :icon="playing ? 'mdi-stop' : 'mdi-headphones'"
    variant="text"
    density="comfortable"
    size="small"
    :color="playing && !onCover ? 'primary' : undefined"
    :class="{
      'text-medium-emphasis': !playing && !onCover,
      'listen-button--on-cover': onCover,
      'listen-button--playing': playing,
    }"
    :disabled="disabled || heardByGuests"
    :loading="loading"
    :title="playing ? $t('library.previewStop') : $t('library.preview')"
    :aria-label="`${playing ? $t('library.previewStop') : $t('library.preview')}: ${name}`"
    @click.prevent.stop="toggle"
  />
</template>

<script lang="ts">
import { shallowReactive, type PropType } from 'vue'
import { emitter } from '@/emitter'
import { previewHeardByGuests } from '@/services/playback/previewAvailability'
import { loadForPreview } from '@/services/playback/previewLoading'
import { usePlaybackStore } from '@/stores/playback'
import type { Song } from '@/types/library'

/** What was started last. An album's songs are only known once loaded, and its
 * row in a long list comes and goes with the scrolling. */
const started = shallowReactive({ by: '', songs: [] as string[] })

/** Plays an excerpt of one song, or of a few of many, over the queue, which
 * waits; a second click ends it. */
export default {
  name: 'ListenButton',
  props: {
    /** As the player knows it, to tell whether it is the one playing. Of an
     * album its own id will do. */
    songId: { type: [String, Array] as PropType<string | string[]>, required: true },
    name: { type: String, required: true },
    load: { type: Function as PropType<() => Promise<Song[]>>, required: true },
    disabled: { type: Boolean, default: false },
    /** Lies over the cover it is in, all of which takes the click. */
    onCover: { type: Boolean, default: false },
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
      const { preview, currentSong } = playback
      if (!preview || !currentSong) return false
      const songs = started.by === String(this.songId) ? started.songs : []
      return [this.songId, songs].flat().includes(currentSong.id)
    },
  },
  methods: {
    async toggle(): Promise<void> {
      if (this.playing) return usePlaybackStore().endPreview()
      if (this.loading) return
      this.loading = true
      // A row can be given another album meanwhile.
      const by = String(this.songId)
      try {
        const songs = await loadForPreview(this.load)
        if (!songs?.length) return
        Object.assign(started, { by, songs: songs.map(({ id }) => id) })
        const playback = usePlaybackStore()
        await (songs.length > 1 ? playback.startPreview(songs) : playback.startTracksPreview(songs))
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

<style scoped>
.listen-button--on-cover {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  border-radius: 4px;
}

.listen-button--on-cover :deep(.v-btn__content .v-icon) {
  width: 26px;
  height: 26px;
  border-radius: 50%;
  background: rgba(0, 0, 0, 0.58);
  color: #fff;
  font-size: 16px;
}

.listen-button--on-cover:hover :deep(.v-btn__content .v-icon),
.listen-button--on-cover.listen-button--playing :deep(.v-btn__content .v-icon) {
  background: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-on-primary));
}
</style>
