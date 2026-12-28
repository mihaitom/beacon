<template>
  <div class="bulk-cover">
    <span class="bulk-cover__picture">
      <img v-if="cover" :src="cover.thumbnail" :alt="$t('tagging.bulk.newCover')" />
      <v-progress-circular v-else-if="loading" indeterminate size="24" width="2" />
      <v-icon v-else icon="mdi-image-off-outline" size="28" />
    </span>
    <div class="bulk-cover__about text-body-small text-medium-emphasis" role="status">
      <template v-if="cover">
        <span class="bulk-cover__title">{{ $t('tagging.bulk.newCover') }}</span>
        <span>{{ $t('tagging.cover.source', { source: COVER_SOURCES[cover.source] }) }}</span>
        <span v-if="cover.source !== 'archive'" class="text-warning">
          {{ $t('tagging.bulk.coverByName') }}
        </span>
      </template>
      <span v-else>
        {{ $t(`tagging.cover.${loading ? 'loading' : failed ? 'failed' : 'none'}`) }}
      </span>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { BulkRelease } from '@/services/connect/tagBulk'
import { COVER_SOURCES, fetchCoverPreview, type CoverPreview } from '@/services/connect/tagging'

/** The cover an album would get. The search only finds out that there is one,
 * so it is fetched for the album looked at. Keyed by the release. */
export default {
  name: 'BulkCover',
  props: { release: { type: Object as PropType<BulkRelease>, required: true } },
  data() {
    return {
      COVER_SOURCES,
      cover: null as CoverPreview | null,
      loading: true,
      failed: false,
      left: new AbortController(),
    }
  },
  async created() {
    const { signal } = this.left
    try {
      this.cover = await fetchCoverPreview(this.release, signal)
    } catch (error) {
      if (signal.aborted) return
      console.warn('[tagging] no preview of the cover:', error)
      this.failed = true
    } finally {
      this.loading = false
    }
  },
  beforeUnmount() {
    this.left.abort()
  },
}
</script>

<style scoped>
.bulk-cover {
  display: flex;
  align-items: center;
  gap: 16px;
  margin-top: 8px;
}

.bulk-cover__picture {
  display: grid;
  flex: none;
  place-items: center;
  width: 120px;
  height: 120px;
  overflow: hidden;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.bulk-cover__picture img {
  width: 100%;
  height: 100%;
  object-fit: contain;
}

.bulk-cover__about {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.bulk-cover__title {
  font-weight: 600;
}
</style>
