<template>
  <v-dialog
    :model-value="modelValue"
    max-width="520"
    scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card class="stats-import beacon-dialog">
      <v-card-title class="stats-import__title">{{ $t('stats.importTitle') }}</v-card-title>
      <v-card-text class="stats-import__body">
        <p class="text-body-medium text-medium-emphasis">{{ intro }}</p>

        <v-alert v-if="failure" type="error" variant="tonal" density="compact">
          {{ failure }}
        </v-alert>

        <div v-if="running" class="beacon-panel stats-import__running">
          <v-progress-circular indeterminate size="20" width="2" color="primary" />
          <span class="text-body-medium">{{ runningText }}</span>
        </div>

        <div v-else class="beacon-panel beacon-panel--flush">
          <div v-for="option in options" :key="option.source" class="stats-import__row">
            <v-icon icon="mdi-account-music-outline" class="stats-import__icon" />
            <span class="stats-import__text">
              <span>{{ sourceName(option.source) }}</span>
              <span class="text-body-small text-medium-emphasis">
                {{ optionHint(option) }}
              </span>
            </span>
            <v-btn
              variant="tonal"
              color="primary"
              rounded="pill"
              size="small"
              :disabled="uploading"
              @click="$emit('start-import', option)"
            >
              {{ $t('stats.importFetch') }}
            </v-btn>
          </div>

          <div v-if="canUpload" class="stats-import__row">
            <v-icon icon="mdi-folder-zip-outline" class="stats-import__icon" />
            <span class="stats-import__text">
              <span>{{ $t('stats.importExportName') }}</span>
              <span class="text-body-small text-medium-emphasis">
                {{ $t('stats.importExportHint') }}
                <a
                  href="https://listenbrainz.org/settings/export/"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="stats-import__link"
                  >{{ $t('stats.exportOpen') }}<v-icon icon="mdi-open-in-new" size="12"
                /></a>
              </span>
            </span>
            <v-btn
              variant="tonal"
              color="primary"
              rounded="pill"
              size="small"
              :loading="uploading"
              @click="pickExport"
            >
              {{ $t('stats.importPickZip') }}
            </v-btn>
            <input
              ref="exportFile"
              type="file"
              accept=".zip,application/zip"
              class="stats-import__file"
              @change="onExportPicked"
            />
          </div>
        </div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.close') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { PlayHistoryImportStatus } from '@/services/connect/playHistory'
import type { ImportOption, ImportSource } from '@/services/library/playHistoryImport'

const SOURCE_NAMES: Record<ImportSource, string> = {
  lastfm: 'Last.fm',
  listenbrainz: 'ListenBrainz',
}

/** Where the listening history comes from besides Beacon's own plays: a
 * profile fetched by name, or a ListenBrainz export uploaded. */
export default {
  name: 'StatsImportDialog',
  props: {
    modelValue: { type: Boolean, default: false },
    importStatus: {
      type: Object as PropType<PlayHistoryImportStatus | null>,
      default: null,
    },
    options: { type: Array as PropType<ImportOption[]>, default: () => [] },
    canUpload: { type: Boolean, default: false },
    /** An export on its way to connect, before the import itself starts. */
    uploading: { type: Boolean, default: false },
  },
  emits: ['update:modelValue', 'start-import', 'upload-export'],
  computed: {
    running(): boolean {
      return this.importStatus?.status === 'running'
    },
    intro(): string {
      return this.importStatus?.status === 'done'
        ? this.$t('stats.importIntroDone', { source: this.sourceName(this.importStatus.source) })
        : this.$t('stats.importIntro')
    },
    failure(): string {
      const status = this.importStatus
      if (status?.status !== 'failed') return ''
      if (status.error === 'not_an_export') return this.$t('stats.exportWrong')
      if (status.error === 'pro_required') return this.$t('lastfm.proRequired')
      const source = this.sourceName(status.source)
      return status.error === 'not_found'
        ? this.$t('stats.importNotFound', { source })
        : this.$t('stats.importFailed', { source })
    },
    runningText(): string {
      return this.$t('stats.importRunning', {
        source: this.sourceName(this.importStatus?.source),
        n: (this.importStatus?.fetched ?? 0).toLocaleString(this.$i18n.locale),
      })
    },
  },
  methods: {
    sourceName(source: ImportSource | undefined): string {
      return source ? SOURCE_NAMES[source] : ''
    },
    optionHint(option: ImportOption): string {
      // Last.fm is read whole; ListenBrainz asks for its export instead.
      return option.source === 'lastfm'
        ? this.$t('stats.importLastfmHint', { name: option.username })
        : this.$t('stats.importListenbrainzHint', { name: option.username })
    },
    pickExport(): void {
      ;(this.$refs.exportFile as HTMLInputElement).click()
    },
    onExportPicked(event: Event): void {
      const input = event.target as HTMLInputElement
      const [file] = input.files ?? []
      // Cleared, so the same file can be picked again after a failure.
      input.value = ''
      if (file) this.$emit('upload-export', file)
    },
  },
}
</script>

<style scoped>
.stats-import.v-card {
  border-radius: 16px;
}

.stats-import__title {
  padding-top: 20px;
  white-space: normal;
}

.stats-import__body {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding-top: 4px;
}

.stats-import__running {
  display: flex;
  align-items: center;
  gap: 12px;
}

/* DeviceKeyDialog's rows: words on the left, the action on the right. */
.stats-import__row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 14px 12px 16px;
}

.stats-import__row + .stats-import__row {
  border-top: 1px solid var(--beacon-hairline);
}

.stats-import__icon {
  flex: none;
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.stats-import__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.stats-import__link {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  color: rgb(var(--v-theme-primary));
  text-decoration: none;
}

.stats-import__link:hover {
  text-decoration: underline;
}

.stats-import__file {
  display: none;
}
</style>
