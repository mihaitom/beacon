<template>
  <!-- Says that what plays is a preview rather than the queue, and offers
   - to play the album or playlist from the song it has reached - one the
   - library holds. A preview from the iTunes Store comes with the credit
   - and the link to the song Apple asks for. -->
  <div v-if="preview" class="preview-status">
    <span class="eyebrow-label preview-status__label"
      >{{ $t('player.preview', { index: preview.index + 1, count: preview.picks.length })
      }}<template v-if="storeUrl"> · {{ $t('player.courtesyOfItunes') }}</template></span
    >
    <v-btn
      v-if="storeUrl"
      :href="storeUrl"
      target="_blank"
      rel="noopener"
      size="x-small"
      variant="tonal"
      rounded="pill"
      @click.stop
    >
      {{ $t('player.getOnItunes') }}
    </v-btn>
    <v-btn
      v-if="preview.whole && playbackStore.currentSongInLibrary"
      size="x-small"
      variant="tonal"
      rounded="pill"
      color="primary"
      @click.stop="playbackStore.playFromPreview()"
    >
      {{ $t('player.playFromHere') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import { itunesStoreUrl } from '@/services/playback/preview'

export default {
  name: 'PreviewStatus',
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    preview() {
      return this.playbackStore.preview
    },
    storeUrl(): string | null {
      return itunesStoreUrl(this.playbackStore.currentSong)
    },
  },
}
</script>

<style scoped>
.preview-status {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  white-space: nowrap;
}

.preview-status__label {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
