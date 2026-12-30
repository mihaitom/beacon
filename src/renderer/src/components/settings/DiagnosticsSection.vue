<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.diagnosticsTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <p class="setting__description">{{ $t('settings.diagnosticsHint') }}</p>
        <p v-if="editsTags" class="setting__description">{{ $t('settings.diagnosticsTags') }}</p>
        <div class="diagnostics-actions">
          <v-btn
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-clipboard-text-outline"
            @click="open('summary')"
          >
            {{ $t('settings.diagnosticsSummary') }}
          </v-btn>
          <!-- Only for whoever connect lets read it - see
             - connect/routes/diagnostics.py. -->
          <v-btn
            v-if="mayReadLog"
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-text-box-search-outline"
            @click="open('log')"
          >
            {{ $t('settings.diagnosticsShowLog') }}
          </v-btn>
        </div>
      </div>
      <!-- Only for whoever connect lets change it. -->
      <div v-if="maySetLogLevel" class="setting">
        <p class="setting__description">{{ $t('settings.logLevelHint') }}</p>
        <div class="setting__scoped-row">
          <v-select
            v-model="logLevel"
            :items="logLevelOptions"
            :label="$t('settings.logLevel')"
            :loading="logLevelBusy"
            :disabled="logLevelBusy || logLevel === null"
            variant="solo-filled"
            hide-details
            @update:model-value="onLogLevelChange"
          />
          <setting-scopes :items="scopeItems" part="logLevel" />
        </div>
      </div>
    </div>
    <DiagnosticsSummaryDialog v-model="summaryOpen" :compact="compact" />
    <DiagnosticsLogDialog v-if="mayReadLog" v-model="logOpen" :compact="compact" />
  </section>
</template>

<script lang="ts">
import DiagnosticsLogDialog from './DiagnosticsLogDialog.vue'
import DiagnosticsSummaryDialog from './DiagnosticsSummaryDialog.vue'
import { useAuthStore } from '@/stores/auth'
import { isMobileWebNow } from '@/composables/useIsMobileWeb'
import { getLogLevel, setLogLevel, type LogLevel } from '@/services/connect/logLevel'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * The two halves of a bug report - the setup summary, and connect's log for
 * whoever may read it - each in a dialog of its own, since one is a short
 * form and the other a wide reader. Plus the backend's log verbosity, which
 * is installation-wide and so an administrator's.
 */
export default {
  name: 'DiagnosticsSection',
  components: { SettingScopes, DiagnosticsLogDialog, DiagnosticsSummaryDialog },
  data() {
    return {
      logLevel: null as LogLevel | null,
      logLevelBusy: false,
      summaryOpen: false,
      logOpen: false,
      compact: false,
    }
  },
  created() {
    // Skipped for an account that cannot see the control this feeds - no
    // point asking connect for something nobody here can act on.
    if (this.maySetLogLevel) void this.loadLogLevel()
  },
  computed: {
    scopeItems(): ScopeItem[] {
      // The report above the log level is for whoever asks for it.
      return this.maySetLogLevel ? [{ id: 'report' }, { id: 'logLevel', scope: 'everyone' }] : []
    },
    authStore() {
      return useAuthStore()
    },
    /** The desktop app reads its own connect's log; on a server, the media
     * server's administrators do. connect checks this itself. */
    editsTags(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    mayReadLog(): boolean {
      return this.authStore.managesInstallation
    },
    maySetLogLevel(): boolean {
      return this.authStore.capabilities.logLevelControl && this.authStore.managesInstallation
    },
    logLevelOptions() {
      return [
        { title: this.$t('settings.logLevelTrace'), value: 'TRACE' },
        { title: this.$t('settings.logLevelDebug'), value: 'DEBUG' },
        { title: this.$t('settings.logLevelInfo'), value: 'INFO' },
        { title: this.$t('settings.logLevelWarning'), value: 'WARNING' },
        { title: this.$t('settings.logLevelError'), value: 'ERROR' },
      ]
    },
  },
  methods: {
    open(dialog: 'summary' | 'log') {
      // Measured on open: the phone shell shows them fullscreen.
      this.compact = isMobileWebNow()
      if (dialog === 'summary') this.summaryOpen = true
      else this.logOpen = true
    },
    async loadLogLevel() {
      try {
        const { level } = await getLogLevel()
        this.logLevel = level
      } catch (error) {
        console.error('[settings] Failed to load log level:', error)
      }
    },
    async onLogLevelChange(value: LogLevel) {
      this.logLevelBusy = true
      try {
        await setLogLevel(value)
        this.$emitter.emit('toast', {
          level: 'success',
          title: this.$t('settings.logLevel'),
          message: this.$t('settings.logLevelChanged'),
        })
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.logLevel'),
          message: this.$t('settings.logLevelChangeFailed'),
        })
        console.error('[settings] Failed to set log level:', error)
        void this.loadLogLevel() // re-sync the dropdown with what's actually active
      } finally {
        this.logLevelBusy = false
      }
    },
  },
}
</script>

<style scoped>
.diagnostics-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
