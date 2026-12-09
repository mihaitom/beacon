<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.diagnosticsTitle') }}</h2>
    <div class="beacon-panel">
      <div class="setting">
        <p class="setting__description">{{ $t('settings.reportHint') }}</p>
        <!-- Nothing here is private, but what goes into a public issue is
           - still the user's call, part by part. -->
        <div class="diagnostics-sections">
          <v-checkbox
            v-for="section in sectionItems"
            :key="section.value"
            v-model="chosen"
            :value="section.value"
            :label="section.title"
            density="compact"
            hide-details
          />
        </div>
        <pre class="diagnostics-report text-body-small">{{ report }}</pre>
        <v-btn
          variant="tonal"
          rounded="pill"
          :prepend-icon="copied ? 'mdi-check' : 'mdi-content-copy'"
          @click="copyReport"
        >
          {{ $t(copied ? 'remoteControl.copied' : 'settings.reportCopy') }}
        </v-btn>
      </div>
      <!-- Only for an account the server lets change it. -->
      <div v-if="authStore.capabilities.logLevelControl" class="setting">
        <p class="setting__description">{{ $t('settings.logLevelHint') }}</p>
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
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { copyToClipboard } from '@/services/clipboard'
import {
  DIAGNOSTICS_SECTIONS,
  diagnosticsReport,
  type DiagnosticsSection,
} from '@/services/diagnosticsReport'
import { getDiagnostics, type ConnectDiagnostics } from '@/services/connect/diagnostics'

/** This device's choice of what to share; everything until it makes one. */
const SECTIONS_KEY = 'beacon.diagnosticsSections'

function loadChosen(): DiagnosticsSection[] {
  try {
    const stored = JSON.parse(localStorage.getItem(SECTIONS_KEY) ?? 'null')
    if (Array.isArray(stored)) {
      return DIAGNOSTICS_SECTIONS.filter((section) => stored.includes(section))
    }
  } catch {
    // Unreadable: fall back to everything.
  }
  return [...DIAGNOSTICS_SECTIONS]
}
import { getLogLevel, setLogLevel, type LogLevel } from '@/services/connect/logLevel'

/**
 * What a bug report needs to know about the setup, in parts the user picks,
 * and the backend's log
 * verbosity. That one is installation-wide and answers to the media server's
 * own admin flag (capabilities.logLevelControl).
 */
export default {
  name: 'DiagnosticsSection',
  data() {
    return {
      logLevel: null as LogLevel | null,
      logLevelBusy: false,
      copied: false,
      chosen: loadChosen(),
      connect: null as ConnectDiagnostics | null,
    }
  },
  watch: {
    chosen(value: DiagnosticsSection[]) {
      try {
        localStorage.setItem(SECTIONS_KEY, JSON.stringify(value))
      } catch {
        // Private mode: the choice lasts as long as the page.
      }
    },
  },
  created() {
    void this.loadConnectDiagnostics()
    // Skipped for an account that cannot see the control this feeds
    // (capabilities.logLevelControl) - no point asking connect for
    // something nobody here can act on.
    if (this.authStore.capabilities.logLevelControl) void this.loadLogLevel()
  },
  computed: {
    authStore() {
      return useAuthStore()
    },
    report(): string {
      return diagnosticsReport(this.chosen, this.connect)
    },
    sectionItems(): { value: DiagnosticsSection; title: string }[] {
      const titles: Record<DiagnosticsSection, string> = {
        servers: this.$t('settings.reportServers'),
        device: this.$t('settings.reportDevice'),
        speakers: this.$t('settings.reportSpeakers'),
        playback: this.$t('settings.reportPlayback'),
        setup: this.$t('settings.reportSetup'),
      }
      return DIAGNOSTICS_SECTIONS.map((value) => ({ value, title: titles[value] }))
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
    async loadConnectDiagnostics() {
      try {
        this.connect = await getDiagnostics()
      } catch (error) {
        // The rest of the summary still works; those lines say they are missing.
        console.error('[settings] Failed to load diagnostics:', error)
      }
    },
    async copyReport() {
      this.copied = await copyToClipboard(this.report)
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
.diagnostics-sections {
  display: flex;
  flex-wrap: wrap;
  column-gap: 16px;
  margin-bottom: 8px;
}

.diagnostics-report {
  margin: 0 0 12px;
  font-family: inherit;
  white-space: pre-wrap;
  user-select: text;
}
</style>
