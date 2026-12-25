<template>
  <!-- Says that what plays is a preview rather than the queue, and offers
   - to play the album or playlist from the song it has reached, or just
   - that song where there is neither - one the library holds. A preview from the iTunes Store comes with the credit
   - and the link to the song Apple asks for. -->
  <div v-if="preview" class="preview-status">
    <span class="eyebrow-label preview-status__label">{{
      $t('player.preview', { index: preview.index + 1, count: preview.picks.length })
    }}</span>
    <a
      v-if="storeUrl"
      :href="storeUrl"
      target="_blank"
      rel="noopener"
      class="preview-status__store text-body-small text-medium-emphasis"
      :title="$t('player.getOnItunes')"
      @click.stop
    >
      <img :src="storeIcon" alt="" class="preview-status__store-icon" />
      <span class="preview-status__store-text">{{ $t('player.courtesyOfItunes') }}</span>
      <v-icon icon="mdi-open-in-new" size="12" />
    </a>
    <v-btn
      v-if="playbackStore.currentSongInLibrary"
      size="x-small"
      variant="tonal"
      rounded="pill"
      color="primary"
      @click.stop="playbackStore.playFromPreview()"
    >
      {{ $t(preview.whole ? 'player.playFromHere' : 'player.playWholeSong') }}
    </v-btn>
  </div>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import { EXTERNAL_LINK_META } from '@/components/library/externalArtistLinks'
import { itunesStoreUrl } from '@/services/playback/preview'

export default {
  name: 'PreviewStatus',
  computed: {
    storeIcon: () => EXTERNAL_LINK_META.apple_music.icon,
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
  flex-shrink: 0;
}

/* The credit is the link: one quiet line beside the label, so the title
 * below stays what is read first. */
.preview-status__store {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
  text-decoration: none;
}

.preview-status__store:hover .preview-status__store-text {
  text-decoration: underline;
}

.preview-status__store-icon {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
}

.preview-status__store-text {
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
