<template>
  <v-dialog v-model="open" max-width="440">
    <v-card>
      <v-card-title>{{ title }}</v-card-title>
      <v-card-text class="take-in__body">
        <p class="text-body-medium">{{ $t('library.takeIn.intro', { server: serverName }) }}</p>
        <p v-if="loadError" class="text-error">{{ loadError }}</p>
        <p v-else-if="libraries === null" class="text-medium-emphasis">
          {{ $t('common.loading') }}
        </p>
        <p v-else-if="!libraries.length" class="text-error">
          {{ $t('library.takeIn.noWritable') }}
        </p>
        <template v-else>
          <v-select
            v-if="libraries.length > 1"
            v-model="library"
            :items="libraries"
            item-title="name"
            item-value="id"
            :label="$t('library.takeIn.into')"
            density="comfortable"
            hide-details
          />
          <p v-if="checking" class="text-medium-emphasis">{{ $t('library.takeIn.checking') }}</p>
          <template v-else-if="check">
            <p>{{ $t('library.takeIn.songs', { n: number(check.songs) }, check.songs) }}</p>
            <p v-if="check.there" class="text-medium-emphasis">
              {{ $t('library.takeIn.there', { n: number(check.there) }, check.there) }}
            </p>
            <p v-if="check.queued" class="text-medium-emphasis">
              {{ $t('library.takeIn.queued', { n: number(check.queued) }, check.queued) }}
            </p>
            <p v-if="fetched" class="text-medium-emphasis">
              {{ $t('library.takeIn.size', { size: bytes(check.bytes), free: bytes(check.free) }) }}
            </p>
            <p v-if="!check.writable" class="text-error">
              {{ $t('library.takeIn.refused.read_only') }}
            </p>
            <p v-else-if="!check.fits" class="text-error">
              {{ $t('library.takeIn.refused.no_space') }}
            </p>
            <p v-else-if="!fetched" class="text-medium-emphasis">
              {{ $t('library.takeIn.allThere') }}
            </p>
          </template>
        </template>
        <p v-if="failure" class="text-error">{{ failure }}</p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" :disabled="starting" @click="open = false">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn
          color="primary"
          variant="text"
          :disabled="!canStart"
          :loading="starting"
          @click="confirm"
        >
          {{ $t('library.takeIn.confirm') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { emitter } from '@/emitter'
import { listMeasureLibraries, ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import {
  checkTakeIn,
  startTakeIn,
  type TakeInCheck,
  type TakeInTarget,
} from '@/services/connect/takeIn'
import { formatBytes, formatNumber } from '@/services/library/statsFormat'
import { useAuthStore } from '@/stores/auth'
import { useLinkedServersStore } from '@/stores/linkedServers'
import { SOURCES_RETRY_MS, useTakeInStore } from '@/stores/takeIn'
import type { AppEvents } from '@/types/events'

type Request = AppEvents['takeIn']

/** Refusals the dialog words itself; anything else is shown as it came. */
const REFUSALS = [
  'downloads_not_allowed',
  'unknown_server',
  'nothing_found',
  'server_unreadable',
  'too_many_songs',
  'read_only',
  'no_space',
  'unavailable',
  'not_of_this_server',
] as const

/**
 * Taking a linked server's artists, albums or songs into Beacon's own
 * library as files (docs/plans/own-library.md, "Taking music in from other
 * servers"), asked for by the `takeIn` event from their menus. Says how many
 * songs there are, how many the library has already and whether the rest
 * fits before anything is queued; the library then fetches them in the
 * background, and the tools page shows how far it got.
 *
 * Mounted once in App.vue, it also asks which linked servers hand out their
 * files, so the menus know where to offer it.
 */
export default {
  name: 'TakeInDialog',
  data() {
    return {
      open: false,
      request: null as Request | null,
      libraries: null as { id: number; name: string }[] | null,
      library: null as number | null,
      check: null as TakeInCheck | null,
      checking: false,
      loadError: '',
      failure: '',
      starting: false,
      listener: null as ((request: Request) => void) | null,
      refresh: null as ReturnType<typeof setInterval> | null,
    }
  },
  computed: {
    serverName(): string {
      return this.request ? useLinkedServersStore().nameOf(this.request.server) : ''
    },
    title(): string {
      return this.request?.name
        ? this.$t('library.takeIn.titleNamed', { name: this.request.name })
        : this.$t('library.takeIn.title')
    },
    /** Songs the library does not have yet, which are fetched. */
    fetched(): number {
      return this.check ? this.check.songs - this.check.there - this.check.queued : 0
    },
    canStart(): boolean {
      return !!this.check && this.check.writable && this.check.fits && this.fetched > 0
    },
    /** What decides which linked servers are asked about. */
    sourcesKey(): string {
      const servers = useLinkedServersStore().servers.map((s) => s.key)
      return `${useAuthStore().administersOwnLibrary}|${servers.join(',')}`
    },
  },
  watch: {
    sourcesKey: {
      handler() {
        void useTakeInStore().load()
      },
      immediate: true,
    },
    library(id: number | null) {
      if (id !== null) void this.runCheck()
    },
  },
  mounted() {
    this.listener = (request: Request) => void this.ask(request)
    emitter.on('takeIn', this.listener)
    // Asks again only once the last answer is old (stores/takeIn.ts).
    this.refresh = setInterval(() => void useTakeInStore().load(), SOURCES_RETRY_MS)
  },
  beforeUnmount() {
    if (this.listener) emitter.off('takeIn', this.listener)
    if (this.refresh) clearInterval(this.refresh)
  },
  methods: {
    number(value: number): string {
      return formatNumber(value, this.$i18n.locale)
    },
    bytes(value: number): string {
      return formatBytes(value, this.$i18n.locale)
    },
    target(): TakeInTarget | null {
      if (!this.request) return null
      const { server, artists, albums, songs } = this.request
      return { server, artists, albums, songs }
    },
    refusal(error: unknown, fallback: string): string {
      const key = ownLibraryErrorKey(error)
      return (REFUSALS as readonly (string | null)[]).includes(key)
        ? this.$t(`library.takeIn.refused.${key}`)
        : this.$t(fallback, { error: String(error) })
    },
    async ask(request: Request): Promise<void> {
      this.request = request
      this.libraries = null
      this.library = null
      this.check = null
      this.loadError = ''
      this.failure = ''
      this.open = true
      try {
        const libraries = (await listMeasureLibraries()).filter((l) => l.writable)
        this.libraries = libraries.map(({ id, name }) => ({ id, name }))
        this.library = libraries[0]?.id ?? null
      } catch (error) {
        this.loadError = this.$t('library.takeIn.loadFailed', { error: String(error) })
      }
    },
    async runCheck(): Promise<void> {
      const target = this.target()
      const library = this.library
      if (!target || library === null) return
      this.check = null
      this.failure = ''
      this.checking = true
      try {
        const check = await checkTakeIn(target, library)
        // Another library picked meanwhile: its own check answers.
        if (this.library === library) this.check = check
      } catch (error) {
        if (this.library === library)
          this.failure = this.refusal(error, 'library.takeIn.checkFailed')
      } finally {
        if (this.library === library) this.checking = false
      }
    },
    async confirm(): Promise<void> {
      const target = this.target()
      if (!target || this.library === null || !this.canStart) return
      this.starting = true
      this.failure = ''
      try {
        const done = await startTakeIn(target, this.library)
        const n = done.songs - done.there - done.queued
        this.open = false
        // Followed to its scan from here on, wherever the person goes.
        void useTakeInStore().loadStatus()
        emitter.emit('toast', {
          level: 'success',
          title: this.$t('library.takeIn.started', { n: this.number(n) }, n),
          message: this.$t('library.takeIn.startedHint'),
        })
      } catch (error) {
        this.failure = this.refusal(error, 'library.takeIn.failed')
      } finally {
        this.starting = false
      }
    },
  },
}
</script>

<style scoped>
.take-in__body {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
</style>
