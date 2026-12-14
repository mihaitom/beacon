<template>
  <!-- One scan at a time: the server reports a single status, so every
     - button waits while any of them runs. -->
  <ul class="library-scan-list">
    <li v-for="folder in folders" :key="folder.id" class="library-scan-row">
      <v-icon icon="mdi-bookshelf" size="18" class="library-scan-row__icon" />
      <span class="library-scan-row__name">{{ folder.name }}</span>
      <span v-if="scans(folder)" class="setting__status">{{ progress }}</span>
      <v-btn
        variant="text"
        size="small"
        rounded="pill"
        prepend-icon="mdi-refresh"
        :loading="scans(folder)"
        :disabled="store.scanning"
        :aria-label="$t('settings.scanLibraryNamed', { name: folder.name })"
        @click="scan(folder)"
      >
        <template #loader>
          <v-progress-circular
            :indeterminate="store.scanPercent === null"
            :model-value="store.scanPercent ?? undefined"
            size="18"
            width="2"
          />
        </template>
        {{ $t('settings.scanLibrary') }}
      </v-btn>
    </li>
  </ul>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { useLibraryStore } from '@/stores/library'
import type { MusicFolder } from '@/types/library'

/** Libraries that can be scanned one by one, see LibrarySection.vue. */
export default {
  name: 'LibraryScanList',
  props: {
    folders: { type: Array as PropType<MusicFolder[]>, required: true },
  },
  computed: {
    store() {
      return useLibraryStore()
    },
    progress(): string {
      const { scanCount, scanPercent } = this.store
      if (scanCount != null) return this.$t('settings.scanning', { count: this.$n(scanCount) })
      if (scanPercent != null) {
        return this.$t('settings.scanningPercent', { percent: scanPercent })
      }
      return this.$t('settings.scanningPlain')
    },
  },
  methods: {
    scans(folder: MusicFolder): boolean {
      return this.store.scanning && this.store.scanFolder === folder.id
    },
    async scan(folder: MusicFolder): Promise<void> {
      try {
        await this.store.startScan(folder.id)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.rescanLibrary'),
          message: this.$t('settings.scanFailed'),
        })
        console.error('[settings] Failed to start library scan:', error)
      }
    },
  },
}
</script>

<style scoped>
/* One quiet block rather than a hairline per row: within a panel that
 * already draws one between its settings, a line under every library made
 * the section a ruled sheet. */
.library-scan-list {
  list-style: none;
  margin: 0;
  padding: 4px 6px 4px 14px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.035);
}

.library-scan-row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 40px;
}

.library-scan-row__icon {
  color: rgba(var(--v-theme-on-surface), 0.55);
}

.library-scan-row__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
