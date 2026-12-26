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
        <p v-if="waits" role="status">
          {{ waits }}<br />
          <span class="text-medium-emphasis">{{ $t('turns.hint') }}</span>
        </p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="deleting && !waits" @click="open = false">
          {{ $t(waits ? 'common.close' : 'common.cancel') }}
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
import { waitingFor } from '@/components/waitingWords'
import {
  deleteSongs,
  ownLibraryErrorKey,
  previewDelete,
  type DeletePreview,
  type DeleteTarget,
} from '@/services/connect/ownLibrary'
import { isOutcomeUnknown } from '@/services/connect/patiently'
import { emitter } from '@/emitter'
import { useLibraryStore } from '@/stores/library'
import { isCalledOff, newTurn, useTurnsStore } from '@/stores/turns'

type Request = DeleteTarget & { name?: string }

/** Refusals the dialog words itself; anything else is shown as it came. */
const REFUSALS = ['read_only', 'nothing', 'move_failed', 'list_changed'] as const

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
      /** The deletion this is about, see newTurn(): it can wait on behind a
       * dialog closed, or opened again for another. */
      turn: 0,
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
    /** What the deletion waits for, '' when it does not. */
    waits(): string {
      return this.deleting ? waitingFor(this.turn, this) : ''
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
      this.turn = newTurn()
      this.deleting = false
      this.preview = null
      this.loadError = ''
      this.failure = ''
      this.open = true
      await this.look(request)
    },
    async look(request: Request): Promise<void> {
      const { turn } = this
      try {
        const preview = await previewDelete({ songs: request.songs, albums: request.albums })
        if (turn === this.turn) this.preview = preview
      } catch (error) {
        if (turn !== this.turn) return
        this.loadError = this.$t('library.delete.loadFailed', { error: String(error) })
      }
    },
    async confirm(): Promise<void> {
      const { request, preview } = this
      if (!request || !preview || !this.canDelete) return
      const { songs, albums } = request
      // Another for each try: one called off can be asked for again.
      const turn = (this.turn = newTurn())
      const still = (): boolean => this.open && this.turn === turn
      const name =
        request.name ?? this.$t('library.delete.songs', { n: preview.songs }, preview.songs)
      this.deleting = true
      this.failure = ''
      try {
        const done = await useTurnsStore().take(
          name,
          (at) => deleteSongs({ songs, albums, state: preview.state }, at),
          { key: turn },
        )
        if (still()) this.open = false
        emitter.emit('toast', {
          level: 'success',
          title: this.$t('library.delete.done', { n: done.songs }, done.songs),
          message: this.$t('library.delete.doneHint'),
        })
        // Out of the tables showing them at once, and out of the store's
        // lists; an album left empty is gone from the library already,
        // the rest of its counts follow at the scan a minute later.
        emitter.emit('songsDeleted', { songs: songs ?? [], albums: albums ?? [] })
        void useLibraryStore().reloadAfterScan()
      } catch (error) {
        if (isCalledOff(error)) return
        if (still() && ownLibraryErrorKey(error) === 'list_changed') {
          this.preview = null
          await this.look(request)
          const n = (this.preview as DeletePreview | null)?.songs
          if (still() && n) this.failure = this.$t('library.delete.changed', { n }, n)
          return
        }
        const failure = this.failureOf(error)
        if (still()) this.failure = failure
        else emitter.emit('toast', ['error', name, failure])
      } finally {
        if (this.turn === turn) this.deleting = false
      }
    },
    failureOf(error: unknown): string {
      if (isOutcomeUnknown(error)) return this.$t('turns.noAnswer')
      const key = ownLibraryErrorKey(error)
      return (REFUSALS as readonly (string | null)[]).includes(key)
        ? this.$t(`library.delete.refused.${key}`)
        : this.$t('library.delete.failed', { error: String(error) })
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
