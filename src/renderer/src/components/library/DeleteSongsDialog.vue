<template>
  <v-dialog v-model="open" max-width="420">
    <v-card>
      <v-card-title>{{ title }}</v-card-title>
      <v-card-text class="delete-songs__body">
        <p v-if="loadError" class="text-error">{{ loadError }}</p>
        <p v-else-if="!preview" class="text-medium-emphasis">{{ $t('common.loading') }}</p>
        <template v-else-if="preview.songs === 0">
          <p>{{ $t('library.delete.nothing') }}</p>
        </template>
        <template v-else>
          <p>{{ $t('library.delete.text', { days: preview.keptDays }) }}</p>
          <p v-if="held">{{ $t('library.delete.held', { what: held }) }}</p>
          <p v-if="preview.readOnly.length" class="text-error">
            {{ $t('library.delete.readOnly', { libraries: preview.readOnly.join(', ') }) }}
          </p>
        </template>
        <p v-if="failure" class="text-error">{{ failure }}</p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="deleting" @click="open = false">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn
          color="error"
          variant="flat"
          :disabled="!canDelete"
          :loading="deleting"
          @click="confirm"
        >
          {{ $t('library.delete.confirm') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { describeHeld } from '@/components/tools/held'
import {
  deleteSongs,
  ownLibraryErrorKey,
  previewDelete,
  type DeletePreview,
  type DeleteTarget,
} from '@/services/connect/ownLibrary'
import { emitter } from '@/emitter'
import { useLibraryStore } from '@/stores/library'

type Request = DeleteTarget & { name?: string }

/** Refusals the dialog words itself; anything else is shown as it came. */
const REFUSALS = ['busy', 'read_only', 'nothing', 'move_failed'] as const

/**
 * Deleting songs and albums of Beacon's own library
 * (docs/plans/own-library.md, "Deleting songs"), asked for by the
 * `deleteSongs` event from a song row, a song's or an album's menu. It
 * says how many songs and what hangs on them before anything moves; the
 * files go into the library's trash and can be put back from the tools
 * page for 30 days.
 */
export default {
  name: 'DeleteSongsDialog',
  data() {
    return {
      open: false,
      request: null as Request | null,
      preview: null as DeletePreview | null,
      loadError: '',
      failure: '',
      deleting: false,
      listener: null as ((request: Request) => void) | null,
    }
  },
  computed: {
    title(): string {
      const n = this.preview?.songs ?? 0
      return this.request?.name
        ? this.$t('library.delete.titleNamed', { name: this.request.name })
        : this.$t('library.delete.title', { n }, n)
    },
    held(): string {
      return this.preview ? describeHeld(this.preview.held, this.$t) : ''
    },
    canDelete(): boolean {
      return !!this.preview && this.preview.songs > 0 && !this.preview.readOnly.length
    },
  },
  mounted() {
    this.listener = (request: Request) => void this.ask(request)
    emitter.on('deleteSongs', this.listener)
  },
  beforeUnmount() {
    if (this.listener) emitter.off('deleteSongs', this.listener)
  },
  methods: {
    async ask(request: Request): Promise<void> {
      this.request = request
      this.preview = null
      this.loadError = ''
      this.failure = ''
      this.open = true
      try {
        this.preview = await previewDelete({ songs: request.songs, albums: request.albums })
      } catch (error) {
        this.loadError = this.$t('library.delete.loadFailed', { error: String(error) })
      }
    },
    async confirm(): Promise<void> {
      if (!this.request || !this.canDelete) return
      this.deleting = true
      this.failure = ''
      try {
        const done = await deleteSongs({ songs: this.request.songs, albums: this.request.albums })
        this.open = false
        emitter.emit('toast', {
          level: 'success',
          title: this.$t('library.delete.done', { n: done.songs }, done.songs),
          message: this.$t('library.delete.doneHint'),
        })
        // Out of the tables showing them at once, and out of the store's
        // lists; an album left empty is gone from the library already,
        // the rest of its counts follow at the scan a minute later.
        emitter.emit('songsDeleted', {
          songs: this.request.songs ?? [],
          albums: this.request.albums ?? [],
        })
        void useLibraryStore().reloadAfterScan()
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        this.failure = (REFUSALS as readonly (string | null)[]).includes(key)
          ? this.$t(`library.delete.refused.${key}`)
          : this.$t('library.delete.failed', { error: String(error) })
      } finally {
        this.deleting = false
      }
    },
  },
}
</script>

<style scoped>
.delete-songs__body {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
</style>
