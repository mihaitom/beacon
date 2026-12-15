<template>
  <section class="take-in">
    <h2 class="section-title">{{ $t('tools.takeIn.title') }}</h2>
    <p class="text-body-medium text-medium-emphasis take-in__intro">
      {{ $t('tools.takeIn.intro') }}
    </p>

    <div class="beacon-panel take-in__panel">
      <p v-if="loadError" class="text-body-small text-error">{{ loadError }}</p>
      <template v-else-if="status">
        <p v-if="!status.available" class="text-body-medium">
          {{ $t('tools.takeIn.unavailable') }}
        </p>
        <p v-else-if="!total" class="text-body-medium">{{ $t('tools.takeIn.none') }}</p>
        <template v-else>
          <p v-if="waiting" class="text-body-medium">
            {{ $t('tools.takeIn.waiting', { n: number(waiting) }, waiting) }}
          </p>
          <p v-if="status.current" class="text-body-small take-in__ellipsis">
            {{
              $t('tools.takeIn.current', {
                song: songOf(status.current),
                server: status.current.serverName,
              })
            }}
          </p>
          <p class="text-body-small text-medium-emphasis">{{ summary }}</p>
        </template>
      </template>
      <p v-if="result" class="text-body-small text-medium-emphasis">{{ result }}</p>
      <div class="take-in__actions">
        <v-btn
          v-if="finished"
          variant="text"
          rounded="pill"
          prepend-icon="mdi-broom"
          :disabled="busy"
          @click="clear"
        >
          {{ $t('tools.takeIn.clear') }}
        </v-btn>
        <v-btn
          v-if="waiting"
          variant="text"
          rounded="pill"
          prepend-icon="mdi-stop"
          :disabled="busy"
          @click="stop"
        >
          {{ $t('tools.takeIn.stop') }}
        </v-btn>
      </div>
    </div>

    <!-- What failed, then what came: beside the controls when the page has
       - room (ToolsView.vue), as in MissingSection.vue. -->
    <Teleport :to="outputTo || 'body'" :disabled="!outputTo" defer>
      <div v-if="status && (status.failed.length || status.recent.length)" class="take-in__output">
        <template v-if="status.failed.length">
          <h3 class="eyebrow-label panel-title">{{ $t('tools.takeIn.failedTitle') }}</h3>
          <ul class="beacon-panel take-in__list">
            <li v-for="item in status.failed" :key="item.id" class="take-in__row">
              <span class="text-body-medium take-in__ellipsis">{{ songOf(item) }}</span>
              <span class="text-body-small text-medium-emphasis">
                {{ item.serverName }} · {{ why(item) }}
              </span>
            </li>
          </ul>
        </template>
        <template v-if="status.recent.length">
          <h3 class="eyebrow-label panel-title">{{ $t('tools.takeIn.recentTitle') }}</h3>
          <ul class="beacon-panel take-in__list">
            <li v-for="item in status.recent" :key="item.id" class="take-in__row">
              <span class="text-body-medium take-in__ellipsis">{{ songOf(item) }}</span>
              <span class="text-body-small text-medium-emphasis take-in__ellipsis">
                {{
                  item.state === 'there'
                    ? $t('tools.takeIn.wasThere', { path: item.path })
                    : $t('tools.takeIn.wentTo', { library: item.library, path: item.path })
                }}
              </span>
            </li>
          </ul>
        </template>
      </div>
    </Teleport>
  </section>
</template>

<script lang="ts">
import { emitter } from '@/emitter'
import {
  clearTakeIn,
  getTakeInStatus,
  stopTakeIn,
  takeInRunning,
  type TakeInItem,
  type TakeInStatus,
  type TakeInWhy,
} from '@/services/connect/takeIn'
import { formatNumber } from '@/services/library/statsFormat'
import { useLibraryStore } from '@/stores/library'

/** How often the state is asked while songs are coming. */
const POLL_MS = 2000

/** The reasons the section words; anything else is shown as it came. */
const WHYS = [
  'read_only',
  'no_space',
  'unknown_format',
  'refused',
  'not_found',
  'server',
  'incomplete',
  'unreadable',
  'length',
  'too_large',
  'stalled',
  'write',
] as const satisfies readonly TakeInWhy[]

/**
 * Songs taken in from linked servers as files (docs/plans/own-library.md,
 * "Taking music in from other servers"): what is still waiting, the song
 * coming now, and what came, was there already or failed. The library works
 * through the queue on its own; stopping drops what is still waiting.
 */
export default {
  name: 'TakeInSection',
  props: {
    /** Where the lists go; left out, they stay here. */
    outputTo: { type: String, default: null },
  },
  emits: ['count'],
  data() {
    return {
      status: null as TakeInStatus | null,
      loadError: '',
      result: '',
      busy: false,
      timer: null as ReturnType<typeof setTimeout> | null,
    }
  },
  computed: {
    running(): boolean {
      return takeInRunning(this.status)
    },
    waiting(): number {
      const counts = this.status?.counts ?? {}
      return (counts.waiting ?? 0) + (counts.writing ?? 0)
    },
    total(): number {
      return Object.values(this.status?.counts ?? {}).reduce((sum, n) => sum + (n ?? 0), 0)
    },
    finished(): boolean {
      return this.total > this.waiting
    },
    summary(): string {
      const counts = this.status?.counts ?? {}
      return [
        this.$t('tools.takeIn.done', { n: this.number(counts.done ?? 0) }, counts.done ?? 0),
        this.$t('tools.takeIn.there', { n: this.number(counts.there ?? 0) }, counts.there ?? 0),
        this.$t('tools.takeIn.failed', { n: this.number(counts.failed ?? 0) }, counts.failed ?? 0),
        ...(counts.stopped
          ? [this.$t('tools.takeIn.stopped', { n: this.number(counts.stopped) }, counts.stopped)]
          : []),
      ].join(' · ')
    },
  },
  watch: {
    waiting(now: number) {
      this.$emit('count', now)
    },
    running(now: boolean, before: boolean) {
      if (before && !now) void this.followScan()
    },
  },
  mounted() {
    void this.load()
    emitter.on('takeInStarted', this.load)
  },
  beforeUnmount() {
    emitter.off('takeInStarted', this.load)
    if (this.timer) clearTimeout(this.timer)
  },
  methods: {
    number(value: number): string {
      return formatNumber(value, this.$i18n.locale)
    },
    songOf(item: TakeInItem): string {
      return item.song.artist ? `${item.song.title} - ${item.song.artist}` : item.song.title
    },
    why(item: TakeInItem): string {
      return (WHYS as readonly (string | undefined)[]).includes(item.detail)
        ? this.$t(`tools.takeIn.why.${item.detail}`)
        : (item.detail ?? '')
    },
    /** The last songs arrived and their scan was started: the app's lists
     * follow once it is through, as after any scan. */
    async followScan(): Promise<void> {
      const library = useLibraryStore()
      await library.resumeScanIfRunning()
      // Through already: what it read is there to fetch.
      if (!library.scanning) await library.reloadAfterScan()
    },
    async load(): Promise<void> {
      if (this.timer) clearTimeout(this.timer)
      this.timer = null
      try {
        this.status = await getTakeInStatus()
        this.loadError = ''
      } catch (error) {
        this.loadError = this.$t('tools.takeIn.loadFailed', { error: String(error) })
      }
      if (this.running) this.timer = setTimeout(() => void this.load(), POLL_MS)
    },
    async act(action: () => Promise<TakeInStatus>): Promise<void> {
      this.busy = true
      this.result = ''
      try {
        this.status = await action()
      } catch (error) {
        this.result = this.$t('tools.takeIn.actionFailed', { error: String(error) })
      } finally {
        this.busy = false
      }
    },
    stop(): Promise<void> {
      return this.act(stopTakeIn)
    },
    clear(): Promise<void> {
      return this.act(clearTakeIn)
    },
  },
}
</script>

<style scoped>
.take-in__intro {
  margin-bottom: 16px;
}

.take-in__panel {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

/* Under the controls when it was not sent beside them. */
.take-in__panel + .take-in__output {
  margin-top: 16px;
}

.take-in__output {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.take-in__actions {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}

.take-in__list {
  list-style: none;
  margin: 0;
}

.take-in__row {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 8px 0;
}

.take-in__row + .take-in__row {
  border-top: 1px solid var(--beacon-hairline);
}

.take-in__ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
