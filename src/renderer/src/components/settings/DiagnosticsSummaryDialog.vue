<template>
  <v-dialog
    :model-value="modelValue"
    max-width="640"
    :fullscreen="compact"
    scrollable
    @update:model-value="$emit('update:modelValue', $event)"
  >
    <v-card :class="{ 'beacon-dialog': !compact }">
      <v-card-title>{{ $t('settings.diagnosticsSummary') }}</v-card-title>

      <v-card-text>
        <p class="summary-intro text-body-medium text-medium-emphasis">
          {{ $t('settings.reportHint') }}
        </p>

        <!-- The preview is the control: each part's switch sits beside the
           - very lines it puts into the copy, so what is shared is read
           - rather than guessed from a list of names. -->
        <div class="summary-doc">
          <div class="summary-doc__line summary-doc__header">{{ header }}</div>
          <section
            v-for="part in parts"
            :key="part.value"
            class="summary-part"
            :class="{ 'summary-part--out': !part.included }"
          >
            <label class="summary-part__head">
              <v-checkbox-btn
                :model-value="part.included"
                color="primary"
                density="compact"
                @update:model-value="toggle(part.value, $event)"
              />
              <span class="summary-part__title">{{ part.title }}</span>
              <span v-if="!part.included" class="summary-part__omitted text-body-small">
                {{ $t('settings.reportLeftOut') }}
              </span>
            </label>
            <v-expand-transition>
              <div v-if="part.included" class="summary-part__lines">
                <div v-for="(line, i) in part.lines" :key="i" class="summary-doc__line">
                  {{ line }}
                </div>
              </div>
            </v-expand-transition>
          </section>
        </div>
      </v-card-text>

      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.close') }}
        </v-btn>
        <v-btn variant="text" color="primary" @click="copy">
          {{ $t(copied ? 'remoteControl.copied' : 'settings.reportCopy') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { copyToClipboard } from '@/services/clipboard'
import {
  DIAGNOSTICS_SECTIONS,
  diagnosticsReport,
  reportHeader,
  sectionLines,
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

interface SummaryPart {
  value: DiagnosticsSection
  title: string
  included: boolean
  lines: string[]
}

/**
 * The setup summary for a bug report, in parts the user ticks. Holds no
 * addresses or names whatever is ticked (services/diagnosticsReport.ts);
 * the ticking is about what the user wants to say, not about secrets.
 * connect's half is asked again on every open, so it is that moment's.
 */
export default {
  name: 'DiagnosticsSummaryDialog',
  props: {
    modelValue: { type: Boolean, default: false },
    /** Rendered inside the phone shell: fullscreen. */
    compact: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      chosen: loadChosen(),
      connect: null as ConnectDiagnostics | null,
      copied: false,
    }
  },
  computed: {
    header(): string {
      return reportHeader()
    },
    parts(): SummaryPart[] {
      const titles: Record<DiagnosticsSection, string> = {
        servers: this.$t('settings.reportServers'),
        device: this.$t('settings.reportDevice'),
        speakers: this.$t('settings.reportSpeakers'),
        playback: this.$t('settings.reportPlayback'),
        setup: this.$t('settings.reportSetup'),
      }
      return DIAGNOSTICS_SECTIONS.map((value) => ({
        value,
        title: titles[value],
        included: this.chosen.includes(value),
        lines: sectionLines(value, this.connect),
      }))
    },
  },
  watch: {
    modelValue: {
      immediate: true,
      handler(open: boolean) {
        if (!open) return
        this.copied = false
        void this.load()
      },
    },
    chosen(value: DiagnosticsSection[]) {
      this.copied = false
      try {
        localStorage.setItem(SECTIONS_KEY, JSON.stringify(value))
      } catch {
        // Private mode: the choice lasts as long as the page.
      }
    },
  },
  methods: {
    async load() {
      try {
        this.connect = await getDiagnostics()
      } catch (error) {
        // The rest of the summary still works; those lines say they are missing.
        console.error('[diagnostics] Failed to load diagnostics:', error)
      }
    },
    toggle(section: DiagnosticsSection, included: boolean | null) {
      const others = this.chosen.filter((s) => s !== section)
      this.chosen = included
        ? DIAGNOSTICS_SECTIONS.filter((s) => s === section || others.includes(s))
        : others
    },
    async copy() {
      this.copied = await copyToClipboard(diagnosticsReport(this.chosen, this.connect))
    },
  },
}
</script>

<style scoped>
.summary-intro {
  margin-bottom: 16px;
}

/* The copy as it will read once pasted: a sheet of its own on the dialog,
 * so it is plainly the thing being handed over rather than more dialog. */
.summary-doc {
  padding: 6px 0;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
  background: rgb(var(--v-theme-surface-bright));
}

/* Monospaced because it is the literal text that ends up in an issue, and
 * an issue shows it that way. */
.summary-doc__line {
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.8125rem;
  line-height: 1.6;
  overflow-wrap: anywhere;
  user-select: text;
}

.summary-doc__header {
  padding: 6px 16px 10px;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.summary-part {
  border-top: 1px solid var(--beacon-hairline);
}

.summary-part__head {
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 44px;
  padding: 0 16px 0 6px;
  cursor: pointer;
}

/* VSelectionControl stretches to the row's width by default, which pushed
 * the title to the far edge. */
.summary-part__head :deep(.v-selection-control) {
  flex: 0 0 auto;
}

.summary-part__title {
  font-weight: 600;
}

/* Pushed to the far edge, where the eye checks a row's state. */
.summary-part__omitted {
  margin-left: auto;
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

.summary-part--out .summary-part__title {
  color: rgba(var(--v-theme-on-surface), var(--v-medium-emphasis-opacity));
}

/* Indented to the title, past the checkbox, so the lines read as that
 * part's and not as the document's margin. */
.summary-part__lines {
  padding: 0 16px 12px 46px;
}
</style>
