<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.storageTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <p class="setting__description">{{ $t('settings.clearCacheHint') }}</p>
        <v-btn
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-broom"
          :loading="clearingCache"
          :disabled="clearingCache"
          @click="clearCache"
        >
          {{ $t('settings.clearCache') }}
        </v-btn>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useLibraryStore } from '@/stores/library'
import { clearLyricsCache } from '@/stores/lyrics'
import { clearCoverArtCache } from '@/services/connect/coverArtBatch'
import { clearRadioFaviconCache } from '@/services/connect/radioFaviconBatch'
import { usePlaylistSummariesStore } from '@/stores/playlistSummaries'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * Throwing away what Beacon keeps locally: the library, lyrics, artwork
 * and station-logo caches, all on this device alone, which is why every
 * account gets it. It never reaches the
 * backend — the Connect cache and every other device are untouched, so
 * nothing but this browser is affected (a second account sharing it loses
 * its local copy too, which only costs a refetch). Recoverable by doing the
 * thing again, which is why it asks for no confirmation.
 */
export default {
  name: 'StorageSection',
  components: { SettingScopes },
  data() {
    return {
      clearingCache: false,
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ scope: 'device' }]
    },
    libraryStore() {
      return useLibraryStore()
    },
  },
  methods: {
    async clearCache() {
      this.clearingCache = true
      try {
        await Promise.all([
          this.libraryStore.invalidateCache(),
          clearLyricsCache(),
          clearCoverArtCache(),
          usePlaylistSummariesStore().clear(),
        ])
        clearRadioFaviconCache()
      } finally {
        this.clearingCache = false
      }
      this.$emitter.emit('toast', {
        level: 'success',
        title: this.$t('settings.clearCache'),
        message: this.$t('settings.cacheCleared'),
      })
    },
  },
}
</script>
