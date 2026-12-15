<template>
  <v-dialog
    :model-value="modelValue"
    max-width="580"
    scrollable
    :persistent="running"
    @update:model-value="close"
  >
    <v-card class="beacon-dialog move-in">
      <div class="move-in__head">
        <!-- Where it comes from and where it goes, before any word. -->
        <div class="move-in__route" aria-hidden="true">
          <span class="move-in__end">
            <component :is="serverIcon" v-if="serverIcon" />
          </span>
          <span class="move-in__path" :class="{ 'move-in__path--moving': running }" />
          <span class="move-in__end move-in__end--library">
            <v-icon icon="mdi-lighthouse-on" color="primary" size="22" class="beacon-glow" />
          </span>
        </div>
        <div class="eyebrow-label">{{ $t('settings.moveIn.eyebrow') }}</div>
        <h2 class="move-in__title">
          {{ $t('settings.moveIn.title', { name: server?.name ?? '' }) }}
        </h2>
      </div>

      <v-card-text class="move-in__body">
        <!-- Before the check: what it takes, and the password it may need. -->
        <template v-if="job.state === 'idle' || job.state === 'failed'">
          <p class="text-body-medium">
            {{ $t('settings.moveIn.intro', { name: server?.name ?? '' }) }}
          </p>
          <ul class="move-in__takes">
            <li v-for="take in takes" :key="take.key" class="move-in__take">
              <v-icon :icon="take.icon" size="18" />
              <span class="text-body-small">{{ $t(`settings.moveIn.takes.${take.key}`) }}</span>
            </li>
          </ul>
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
          <p class="text-body-small text-medium-emphasis">
            {{ $t('settings.moveIn.checkFirst') }}
          </p>
          <v-alert v-if="error" type="error" variant="tonal" density="compact" :text="error" />
        </template>

        <!-- Running: the steps, the current one turning. -->
        <ol v-else-if="running" class="move-in__steps beacon-panel">
          <li
            v-for="step in steps"
            :key="step.key"
            class="move-in__step"
            :class="`move-in__step--${step.status}`"
          >
            <span class="move-in__step-mark">
              <v-progress-circular
                v-if="step.status === 'active'"
                indeterminate
                size="18"
                width="2"
                color="primary"
              />
              <v-icon v-else-if="step.status === 'done'" icon="mdi-check" size="16" />
            </span>
            <span class="text-body-medium">{{ $t(`settings.moveIn.steps.${step.key}`) }}</span>
          </li>
        </ol>

        <template v-else-if="report">
          <div v-if="job.state === 'done'" class="move-in__done">
            <v-icon icon="mdi-check-circle" color="success" size="28" />
            <div>
              <div class="text-body-large move-in__done-title">
                {{ $t('settings.moveIn.done') }}
              </div>
              <div class="text-body-small text-medium-emphasis">
                {{ $t('settings.moveIn.doneHint', { name: server?.name ?? '' }) }}
              </div>
            </div>
          </div>

          <p v-if="job.state === 'checked'" class="text-body-medium">{{ summary }}</p>
          <move-in-list
            v-if="hasNew"
            :choice="job.state === 'checked' ? choice : null"
            :report="report"
            @update:choice="choice = $event"
          />
          <v-alert
            v-for="note in notes"
            :key="note.text"
            :type="note.type"
            variant="tonal"
            density="compact"
            :text="note.text"
          />

          <section v-if="missingCount" class="move-in__section">
            <div class="panel-title">
              {{ $t('settings.moveIn.missingTitle', { count: $n(missingCount) }) }}
            </div>
            <p class="text-body-small text-medium-emphasis">
              {{ $t('settings.moveIn.missingHint', { name: server?.name ?? '' }) }}
            </p>
            <ul class="beacon-panel beacon-panel--flush move-in__list">
              <li v-for="(item, i) in missingShown" :key="i" class="move-in__row">
                <v-icon :icon="kindIcons[item.kind]" size="16" class="move-in__row-icon" />
                <div class="move-in__row-text">
                  <span class="text-body-medium move-in__missing-title">{{ item.title }}</span>
                  <span
                    v-if="item.artist || item.album"
                    class="text-body-small text-medium-emphasis move-in__missing-sub"
                  >
                    {{ [item.artist, item.album].filter(Boolean).join(' · ') }}
                  </span>
                </div>
              </li>
            </ul>
            <div v-if="hiddenMissing" class="move-in__more">
              <v-btn variant="text" size="small" @click="showAllMissing = true">
                {{ $t('settings.moveIn.showAll', { count: $n(hiddenMissing) }) }}
              </v-btn>
            </div>
            <p v-if="showAllMissing && report.missingMore" class="text-body-small">
              {{ $t('settings.moveIn.missingMore', { count: $n(report.missingMore) }) }}
            </p>
          </section>
        </template>
      </v-card-text>

      <v-card-actions class="move-in__actions">
        <v-spacer />
        <v-btn variant="text" :disabled="running" @click="close(false)">
          {{ job.state === 'done' ? $t('common.close') : $t('common.cancel') }}
        </v-btn>
        <v-btn
          v-if="job.state === 'idle' || job.state === 'failed'"
          variant="text"
          color="primary"
          :disabled="!server"
          :loading="starting"
          @click="check"
        >
          {{ $t('settings.moveIn.check') }}
        </v-btn>
        <v-btn
          v-else-if="job.state === 'checked'"
          variant="text"
          color="primary"
          :disabled="!canConfirm"
          :loading="starting"
          @click="confirm"
        >
          {{ $t(`settings.moveIn.${report?.again ? 'confirmAgain' : 'confirm'}`) }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { Component, PropType } from 'vue'
import MoveInList from './MoveInList.vue'
import { serverIcon } from '@/components/auth/serverIcon'
import type { LinkedServer } from '@/services/connect/linkedServers'
import { syncWithAccount } from '@/services/accountScopedStores'
import { useLibraryStore } from '@/stores/library'
import { useLinkedServersStore } from '@/stores/linkedServers'
import {
  moveInState,
  ownLibraryErrorKey,
  startMoveIn,
  startMoveInCheck,
  type MoveInChoice,
  type MoveInJob,
  type MoveInReport,
} from '@/services/connect/ownLibrary'

const POLL_MS = 1000
const RUNNING: MoveInJob['state'][] = ['reading', 'matching', 'moving']
const IDLE: MoveInJob = { state: 'idle', server: '', report: null, failure: '' }
// How many of what was not found show before "show all": enough to see
// what kind of songs they are.
const MISSING_SHOWN = 6

const EVERYTHING: Omit<MoveInChoice, 'playlists'> = {
  favourites: true,
  ratings: true,
  plays: true,
  bookmarks: true,
  queue: true,
  radioStations: true,
  settings: true,
  castRules: true,
}

const TAKES = [
  { key: 'favourites', icon: 'mdi-heart-outline' },
  { key: 'ratings', icon: 'mdi-star-outline' },
  { key: 'plays', icon: 'mdi-counter' },
  { key: 'history', icon: 'mdi-history' },
  { key: 'playlists', icon: 'mdi-playlist-music' },
  { key: 'bookmarks', icon: 'mdi-bookmark-outline' },
  { key: 'queue', icon: 'mdi-playlist-play' },
]

const KIND_ICONS: Record<MoveInReport['missing'][number]['kind'], string> = {
  song: 'mdi-music-note',
  album: 'mdi-album',
  artist: 'mdi-account-music',
}

type StepStatus = 'done' | 'active' | 'waiting'

/** Moving the account's favourites, ratings, plays and playlists from a
 * linked server into Beacon's own library (connect's /own-library/move-in):
 * checked first, so the account can choose from what is new there, then
 * done on confirmation. Again at any time, for what is new since. */
export default {
  name: 'MoveInDialog',
  components: { MoveInList },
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
      showAllMissing: false,
      choice: { ...EVERYTHING, playlists: [] } as MoveInChoice,
      takes: TAKES,
      kindIcons: KIND_ICONS,
    }
  },
  computed: {
    running(): boolean {
      return RUNNING.includes(this.job.state)
    },
    isNavidrome(): boolean {
      return this.server?.software === 'navidrome'
    },
    serverIcon(): Component | null {
      return this.server ? serverIcon(this.server.server_type) : null
    },
    report(): MoveInReport | null {
      return this.job.report
    },
    steps(): { key: string; status: StepStatus }[] {
      if (this.job.state === 'moving') return [{ key: 'move', status: 'active' }]
      const reading = this.job.state === 'reading'
      return [
        { key: 'read', status: reading ? 'active' : 'done' },
        { key: 'match', status: reading ? 'waiting' : 'active' },
      ]
    },
    /** Whether there is anything to choose from: the list's own rows. */
    hasNew(): boolean {
      const r = this.report
      if (!r) return false
      const b = r.beacon
      return (
        r.favourites + r.ratings + r.plays + r.playlists.length > 0 ||
        r.bookmarks + r.queue + r.radioStations > 0 ||
        (!!b && (b.castRules || b.plays + b.settings + b.lyrics + b.presets > 0))
      )
    },
    canConfirm(): boolean {
      // Confirming sets where plays count from, even with nothing to take.
      if (this.report?.playsFromNow) return true
      if (!this.hasNew) return false
      return Object.values(this.choice).some((part) => (Array.isArray(part) ? part.length : part))
    },
    summary(): string {
      const name = this.server?.name ?? ''
      if (!this.hasNew) return this.$t('settings.moveIn.nothingNew', { name })
      return this.$t(`settings.moveIn.${this.report?.again ? 'chooseAgain' : 'choose'}`, { name })
    },
    notes(): { type: 'info' | 'warning'; text: string }[] {
      const r = this.report
      if (!r) return []
      const name = this.server?.name ?? ''
      const note = (key: string, type: 'info' | 'warning' = 'info') => ({
        type,
        text: this.$t(`settings.moveIn.${key}`, { name, url: this.server?.url ?? '' }),
      })
      const notes = []
      if (r.playsFromNow) notes.push(note('playsFromNow'))
      if (r.queueKept) notes.push(note('queueKept'))
      // Why the stats stay empty: it failed, or there is none under this
      // address, which is how a server reached two ways looks.
      if (!r.beacon) notes.push(note('historyFailed', 'warning'))
      else if (!r.beacon.history && !r.again) notes.push(note('historyNone'))
      return notes
    },
    missingCount(): number {
      const r = this.report
      return r ? r.missing.length + r.missingMore : 0
    },
    missingShown(): MoveInReport['missing'] {
      const missing = this.report?.missing ?? []
      return this.showAllMissing ? missing : missing.slice(0, MISSING_SHOWN)
    },
    hiddenMissing(): number {
      return (this.report?.missing.length ?? 0) - this.missingShown.length
    },
  },
  watch: {
    // A fresh check starts with everything ticked.
    'job.state': {
      handler(state: MoveInJob['state']) {
        if (state !== 'checked') return
        const playlists = (this.report?.playlists ?? []).map((list) => list.ref)
        this.choice = { ...EVERYTHING, playlists }
      },
      // Before the list is drawn.
      flush: 'sync',
    },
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
      this.showAllMissing = false
      try {
        const job = await moveInState()
        if (this.server && job.server === this.server.key && job.state !== 'failed') {
          this.job = job
          if (this.running) this.poll()
          // Finished while the dialog was closed: nobody fetched anything.
          else if (job.state === 'done') this.reloadLibrary()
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
      await this.start(() => startMoveIn(this.server!.key, this.choice))
    },
    async start(begin: () => Promise<MoveInJob>) {
      if (this.starting) return
      this.starting = true
      this.error = ''
      this.showAllMissing = false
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
        const was = this.job.state
        try {
          this.job = await moveInState()
        } catch (error) {
          console.error('[settings] Asking how far moving in is failed:', error)
        }
        if (was === 'moving' && this.job.state === 'done') this.reloadLibrary()
        if (this.job.state === 'failed') this.failed(this.job.failure, null)
        else if (this.running && this.modelValue) this.poll()
      }, POLL_MS)
    },
    /** The app's copy of the library still has the plays, favourites and
     * playlists from before: Home's most played, the hearts and the
     * playlist list read from it. Fetched again in the background, as the
     * manual rescan does. The settings and lyrics timing that came along
     * are taken up the same way. */
    reloadLibrary() {
      const library = useLibraryStore()
      Promise.all([
        library.refreshLibrary(),
        library.fetchPlaylists(true),
        library.fetchStarred(),
        library.fetchRadioStations(),
        // Marked as moved from, which the Stats page asks for.
        useLinkedServersStore().load(),
        syncWithAccount(),
      ]).catch((error) => console.error('[settings] Reloading after moving in failed:', error))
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
  },
}
</script>

<style scoped>
.move-in.v-card {
  border-radius: 16px;
}

.move-in__head {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: 24px 24px 8px;
}

.move-in__route {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
}

.move-in__end {
  display: grid;
  place-items: center;
  flex: none;
  width: 44px;
  height: 44px;
  border-radius: 50%;
  font-size: 22px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.move-in__end--library {
  background: rgba(var(--v-theme-primary), 0.12);
}

/* The way between the two: a dotted line, travelling while it works. */
.move-in__path {
  flex: 0 1 72px;
  height: 2px;
  background-image: linear-gradient(90deg, rgba(var(--v-theme-primary), 0.7) 50%, transparent 50%);
  background-size: 8px 2px;
  /* Vuetify's reset turns repeating off for every element. */
  background-repeat: repeat-x;
}

.move-in__path--moving {
  animation: move-in-travel 0.6s linear infinite;
}

@keyframes move-in-travel {
  to {
    background-position: 8px 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .move-in__path--moving {
    animation: none;
  }
}

.move-in__title {
  margin: 0;
  font-size: 1.25rem;
  font-weight: 600;
  line-height: 1.3;
}

.move-in__body {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 12px 24px 8px;
}

/* The body scrolls as a whole (.beacon-dialog); a part squeezed to fit
   would overlap the next. */
.move-in__body > * {
  flex-shrink: 0;
}

.move-in__takes {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.move-in__take {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 10px;
  border-radius: 8px;
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.move-in__take .v-icon {
  color: rgb(var(--v-theme-primary));
}

.move-in__steps {
  display: flex;
  flex-direction: column;
  gap: 14px;
  margin: 0;
  list-style: none;
}

.move-in__step {
  display: flex;
  align-items: center;
  gap: 12px;
  transition: opacity 0.15s;
}

.move-in__step--waiting {
  opacity: 0.45;
}

.move-in__step-mark {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border-radius: 50%;
  border: 1px solid var(--beacon-hairline);
}

.move-in__step--done .move-in__step-mark {
  border-color: transparent;
  color: rgb(var(--v-theme-on-primary));
  background: rgb(var(--v-theme-primary));
}

.move-in__done {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 14px 16px;
  border-radius: 12px;
  background: rgba(var(--v-theme-success), 0.1);
}

.move-in__done-title {
  font-weight: 600;
}

.move-in__section {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.move-in__list {
  margin: 0;
  list-style: none;
}

.move-in__row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 14px;
}

.move-in__row + .move-in__row {
  border-top: 1px solid var(--beacon-hairline);
}

.move-in__row-icon {
  flex: none;
  opacity: 0.6;
}

.move-in__row-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.move-in__missing-title,
.move-in__missing-sub {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.move-in__more {
  display: flex;
  justify-content: center;
}

.move-in__actions {
  padding: 8px 24px 20px;
}
</style>
