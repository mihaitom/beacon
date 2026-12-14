<template>
  <v-dialog
    :model-value="modelValue"
    max-width="560"
    scrollable
    :persistent="running"
    @update:model-value="close"
  >
    <v-card class="beacon-dialog move-in">
      <v-card-title class="move-in__title">
        {{ $t('settings.moveIn.title', { name: server?.name ?? '' }) }}
      </v-card-title>
      <v-card-text class="move-in__body">
        <template v-if="job.state === 'idle' || job.state === 'failed'">
          <p class="text-body-medium">{{ $t('settings.moveIn.what') }}</p>
          <v-text-field
            v-if="isNavidrome"
            v-model="password"
            type="password"
            autocomplete="current-password"
            :label="$t('settings.moveIn.password')"
            :hint="$t('settings.moveIn.passwordHint')"
            persistent-hint
            variant="solo-filled"
            @keyup.enter="check"
          />
          <p v-if="error" class="move-in__error text-body-medium">{{ error }}</p>
        </template>

        <div v-else-if="running" class="move-in__running">
          <v-progress-linear indeterminate color="primary" rounded />
          <p class="text-body-medium text-medium-emphasis">
            {{ $t(`settings.moveIn.${job.state}`) }}
          </p>
        </div>

        <template v-else-if="report">
          <p v-if="job.state === 'done'" class="text-body-medium">
            {{ $t('settings.moveIn.done') }}
          </p>
          <ul class="move-in__counts text-body-medium">
            <li v-for="line in countLines" :key="line">{{ line }}</li>
          </ul>
          <v-alert
            v-if="report.smartAsSongs.length"
            type="info"
            variant="tonal"
            density="compact"
            :text="$t('settings.moveIn.smartAsSongs', { names: report.smartAsSongs.join(', ') })"
          />
          <v-alert
            v-if="job.state === 'checked'"
            type="warning"
            variant="tonal"
            density="compact"
            :text="replacedText"
          />
          <div v-if="report.missing.length" class="move-in__missing">
            <div class="panel-title">{{ $t('settings.moveIn.missingTitle') }}</div>
            <ul class="move-in__missing-list text-body-small">
              <li v-for="(item, i) in report.missing" :key="i">{{ missingLine(item) }}</li>
            </ul>
            <p v-if="report.missingMore" class="text-body-small text-medium-emphasis">
              {{ $t('settings.moveIn.missingMore', { count: $n(report.missingMore) }) }}
            </p>
          </div>
        </template>
      </v-card-text>
      <v-card-actions class="move-in__actions">
        <v-spacer />
        <v-btn variant="text" :disabled="running" @click="close(false)">
          {{ job.state === 'done' ? $t('common.close') : $t('common.cancel') }}
        </v-btn>
        <v-btn
          v-if="job.state === 'idle' || job.state === 'failed'"
          color="primary"
          :disabled="!server"
          :loading="starting"
          @click="check"
        >
          {{ $t('settings.moveIn.check') }}
        </v-btn>
        <v-btn
          v-else-if="job.state === 'checked'"
          color="error"
          :loading="starting"
          @click="confirm"
        >
          {{ $t('settings.moveIn.confirm') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { LinkedServer } from '@/services/connect/linkedServers'
import {
  moveInState,
  ownLibraryErrorKey,
  startMoveIn,
  startMoveInCheck,
  type MoveInJob,
  type MoveInReport,
} from '@/services/connect/ownLibrary'

const POLL_MS = 1000
const RUNNING: MoveInJob['state'][] = ['reading', 'matching', 'moving']
const IDLE: MoveInJob = { state: 'idle', server: '', report: null, failure: '' }

/** Moving the account's favourites, ratings, plays and playlists from a
 * linked server into Beacon's own library (connect's /own-library/move-in):
 * checked first, so the question can say what is found and what is
 * replaced, then done on confirmation. */
export default {
  name: 'MoveInDialog',
  props: {
    modelValue: { type: Boolean, required: true },
    server: { type: Object as PropType<LinkedServer | null>, default: null },
  },
  emits: {
    'update:modelValue': (open: boolean) => typeof open === 'boolean',
  },
  data() {
    return {
      job: { ...IDLE } as MoveInJob,
      password: '',
      error: '',
      timer: null as ReturnType<typeof setTimeout> | null,
      // Between the click and connect's answer: a second click would only
      // be refused as already running.
      starting: false,
    }
  },
  computed: {
    running(): boolean {
      return RUNNING.includes(this.job.state)
    },
    isNavidrome(): boolean {
      return this.server?.software === 'navidrome'
    },
    report(): MoveInReport | null {
      return this.job.report
    },
    countLines(): string[] {
      const r = this.report
      if (!r) return []
      const n = (value: number) => this.$n(value)
      const lines = [
        this.$t('settings.moveIn.songs', { found: n(r.songs.matched), sent: n(r.songs.sent) }),
      ]
      if (r.albums.sent) {
        lines.push(
          this.$t('settings.moveIn.albums', { found: n(r.albums.matched), sent: n(r.albums.sent) }),
        )
      }
      if (r.artists.sent) {
        lines.push(
          this.$t('settings.moveIn.artists', {
            found: n(r.artists.matched),
            sent: n(r.artists.sent),
          }),
        )
      }
      if (r.playlists) lines.push(this.$t('settings.moveIn.playlists', { count: n(r.playlists) }))
      if (r.bookmarks.sent) {
        lines.push(this.$t('settings.moveIn.bookmarks', { count: n(r.bookmarks.matched) }))
      }
      if (r.queueSongs.sent) {
        lines.push(this.$t('settings.moveIn.queue', { count: n(r.queueSongs.matched) }))
      }
      if (r.radioStations) {
        lines.push(this.$t('settings.moveIn.radioStations', { count: n(r.radioStations) }))
      }
      return lines
    },
    replacedText(): string {
      const held = this.report?.replaced
      if (!held) return ''
      const parts = (
        [
          ['favourites', held.favourites],
          ['ratings', held.ratings],
          ['played', held.played],
          ['playlistsHeld', held.playlists],
          ['bookmarksHeld', held.bookmarks],
          ['queueHeld', held.queue],
        ] as const
      )
        .filter(([, count]) => count > 0)
        .map(([key, count]) => this.$t(`settings.moveIn.${key}`, { count: this.$n(count) }))
      return parts.length
        ? this.$t('settings.moveIn.replaces', { what: parts.join(', ') })
        : this.$t('settings.moveIn.replacesNothing')
    },
  },
  watch: {
    modelValue: {
      handler(open: boolean) {
        if (open) void this.resume()
        else this.stopPolling()
      },
      immediate: true,
    },
  },
  beforeUnmount() {
    this.stopPolling()
  },
  methods: {
    /** A check or move this session started earlier, for this server, is
     * shown where it is; anything else starts over. */
    async resume() {
      this.job = { ...IDLE }
      this.password = ''
      this.error = ''
      try {
        const job = await moveInState()
        if (this.server && job.server === this.server.key && job.state !== 'failed') {
          this.job = job
          if (this.running) this.poll()
        }
      } catch (error) {
        console.error('[settings] Asking how far moving in is failed:', error)
      }
    },
    close(open: boolean) {
      if (this.running && !open) return
      this.$emit('update:modelValue', open)
    },
    async check() {
      if (!this.server) return
      await this.start(() => startMoveInCheck(this.server!.key, this.password))
    },
    async confirm() {
      if (!this.server) return
      await this.start(() => startMoveIn(this.server!.key))
    },
    async start(begin: () => Promise<MoveInJob>) {
      if (this.starting) return
      this.starting = true
      this.error = ''
      try {
        this.job = await begin()
        this.poll()
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        // Already under way (another window of this session): follow it.
        if (key !== 'move_in_running' || !(await this.follow())) this.failed(key, error)
      } finally {
        this.starting = false
      }
    },
    /** Takes up the session's running job when it is this server's. */
    async follow(): Promise<boolean> {
      try {
        const job = await moveInState()
        if (job.server !== this.server?.key || !RUNNING.includes(job.state)) return false
        this.job = job
        this.poll()
        return true
      } catch {
        return false
      }
    },
    poll() {
      this.stopPolling()
      this.timer = setTimeout(async () => {
        this.timer = null
        try {
          this.job = await moveInState()
        } catch (error) {
          console.error('[settings] Asking how far moving in is failed:', error)
        }
        if (this.job.state === 'failed') this.failed(this.job.failure, null)
        else if (this.running && this.modelValue) this.poll()
      }, POLL_MS)
    },
    stopPolling() {
      if (this.timer !== null) clearTimeout(this.timer)
      this.timer = null
    },
    failed(key: string | null, error: unknown) {
      const known: Record<string, string> = {
        move_in_unreadable: 'settings.moveIn.errors.unreadable',
        navidrome_password_rejected: 'settings.moveIn.errors.passwordRejected',
        move_in_not_linked: 'settings.moveIn.errors.notLinked',
        move_in_running: 'settings.moveIn.errors.running',
        move_in_check_again: 'settings.moveIn.errors.checkAgain',
      }
      this.job = { ...this.job, state: 'failed' }
      this.error = this.$t(known[key ?? ''] ?? 'settings.moveIn.errors.failed')
      if (!key || !known[key]) console.error('[settings] Moving in failed:', key, error)
    },
    missingLine(item: MoveInReport['missing'][number]): string {
      return [item.title, item.artist, item.album].filter(Boolean).join(' · ')
    },
  },
}
</script>

<style scoped>
.move-in.v-card {
  border-radius: 16px;
}

.move-in__title {
  padding-top: 20px;
}

.move-in__body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-top: 12px;
}

.move-in__running {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding-block: 12px;
}

.move-in__counts,
.move-in__missing-list {
  margin: 0;
  padding-left: 20px;
}

.move-in__missing {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.move-in__error {
  color: rgb(var(--v-theme-error));
}

.move-in__actions {
  padding: 8px 24px 20px;
}
</style>
