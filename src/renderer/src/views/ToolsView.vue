<template>
  <div v-if="allowed" class="tools-page">
    <div class="tools-view">
      <header class="tools-view__head">
        <h1 class="page-title tools-view__title">{{ $t('tools.title') }}</h1>
        <div class="tools-view__bar">
          <v-tabs v-model="tool" color="primary" show-arrows class="tools-tabs">
            <v-tab v-for="entry in tools" :key="entry.value" :value="entry.value">
              <v-icon :icon="entry.icon" size="20" class="tools-tabs__icon" />
              <span>{{ $t(entry.label) }}</span>
              <!-- What waits on the tool: worth a visit without opening it. -->
              <span v-if="entry.count" class="tools-tabs__count">{{ number(entry.count) }}</span>
            </v-tab>
          </v-tabs>
          <v-btn
            icon="mdi-help-circle-outline"
            variant="text"
            density="comfortable"
            :title="$t('help.title')"
            @click="$emitter.emit('openHelp', helpPage)"
          />
        </div>
      </header>
      <!-- An overview rather than controls beside their output. -->
      <div v-show="tool === 'tags'" class="tools-view__pane">
        <tag-overview-section :active="tool === 'tags'" @count="counts.tags = $event" />
      </div>
      <div v-if="importing" v-show="tool === 'import'" class="tools-view__pane">
        <import-section />
      </div>
      <div v-show="tool !== 'tags' && tool !== 'import'" class="tools-view__columns">
        <div class="tools-view__menus">
          <!-- Every tool stays mounted, as Settings' tabs do: each loads its
           - own state when created, and a running search or measurement
           - keeps reporting while another tool is open. -->
          <measure-section v-show="tool === 'measure'" output-to="#tools-output-measure" />
          <duplicates-section
            v-show="tool === 'duplicates'"
            output-to="#tools-output-duplicates"
            @count="counts.duplicates = $event"
          />
          <missing-section
            v-show="tool === 'missing'"
            output-to="#tools-output-missing"
            @count="counts.missing = $event"
          />
          <deleted-section
            v-show="tool === 'deleted'"
            output-to="#tools-output-deleted"
            @count="counts.deleted = $event"
          />
        </div>
        <div class="tools-view__output">
          <div
            v-show="tool === 'measure'"
            id="tools-output-measure"
            class="tools-view__tool-output"
          />
          <div
            v-show="tool === 'duplicates'"
            id="tools-output-duplicates"
            class="tools-view__tool-output"
          />
          <div
            v-show="tool === 'missing'"
            id="tools-output-missing"
            class="tools-view__tool-output"
          />
          <div
            v-show="tool === 'deleted'"
            id="tools-output-deleted"
            class="tools-view__tool-output"
          />
        </div>
      </div>
    </div>
  </div>
  <v-container v-else fluid>
    <h1 class="page-title tools-view__title">{{ $t('tools.title') }}</h1>
    <empty-state
      icon="mdi-tools"
      :title="$t('tools.notAllowed')"
      :text="$t('tools.notAllowedText')"
    />
  </v-container>
</template>

<script lang="ts">
import EmptyState from '@/components/EmptyState.vue'
import DeletedSection from '@/components/tools/DeletedSection.vue'
import DuplicatesSection from '@/components/tools/DuplicatesSection.vue'
import ImportSection from '@/components/tools/ImportSection.vue'
import MeasureSection from '@/components/tools/MeasureSection.vue'
import MissingSection from '@/components/tools/MissingSection.vue'
import TagOverviewSection from '@/components/tools/TagOverviewSection.vue'
import { formatNumber } from '@/services/library/statsFormat'
import { useAuthStore } from '@/stores/auth'
import { useImportingStore } from '@/stores/importing'

const TOOLS = [
  { value: 'tags', label: 'tools.tabs.tags', icon: 'mdi-tag-multiple-outline' },
  { value: 'import', label: 'tools.tabs.import', icon: 'mdi-folder-download-outline' },
  { value: 'measure', label: 'tools.tabs.measure', icon: 'mdi-sine-wave' },
  { value: 'duplicates', label: 'tools.tabs.duplicates', icon: 'mdi-content-duplicate' },
  { value: 'missing', label: 'tools.tabs.missing', icon: 'mdi-file-question-outline' },
  { value: 'deleted', label: 'tools.tabs.deleted', icon: 'mdi-delete-clock-outline' },
] as const

type Tool = (typeof TOOLS)[number]['value']

/** Help pages of their own; the others share one. */
const HELP: Partial<Record<Tool, string>> = { tags: 'faq/tagging', import: 'faq/importing' }

/** What an administrator of Beacon's own library does to the music itself:
 * measuring, finding duplicates, forgetting songs whose files are gone,
 * putting back deleted ones, tidying up tags and renaming files
 * (docs/plans/own-library.md). One tool at a time, picked in the tabs over
 * the whole page. Tags & files is an overview, and so is what waits in the
 * import folder, where there is one; the others have their controls
 * on the left and what they show on the right, so a long list scrolls
 * without taking the controls along. The tool is part of the address
 * (`/tools/missing`), as Settings' tab is. */
export default {
  name: 'ToolsView',
  components: {
    DeletedSection,
    DuplicatesSection,
    EmptyState,
    ImportSection,
    MeasureSection,
    MissingSection,
    TagOverviewSection,
  },
  data() {
    return {
      counts: { tags: 0, duplicates: 0, missing: 0, deleted: 0 } as Record<string, number>,
    }
  },
  computed: {
    allowed(): boolean {
      return useAuthStore().administersOwnLibrary
    },
    tools() {
      const counts: Record<string, number> = { ...this.counts, import: useImportingStore().ready }
      return TOOLS.filter(({ value }) => value !== 'import' || this.importing).map((entry) => ({
        ...entry,
        count: counts[entry.value] ?? 0,
      }))
    },
    /** Whether there is an import folder. Until that is known only an
     * address that asks for it shows its tab, rather than another tool
     * first. */
    importing(): boolean {
      const { folder } = useImportingStore()
      return folder ? folder.state !== 'off' : this.$route.params.tool === 'import'
    },
    helpPage(): string {
      return HELP[this.tool] ?? 'faq/tools'
    },
    tool: {
      get(): Tool {
        const asked = this.$route.params.tool
        return this.tools.some((entry) => entry.value === asked) ? (asked as Tool) : 'tags'
      },
      set(value: Tool) {
        void this.$router.replace({ name: 'tools', params: { tool: value } })
      },
    },
  },
  watch: {
    allowed: {
      immediate: true,
      handler(allowed: boolean, before?: boolean) {
        if (allowed) useImportingStore().watch()
        else if (before) useImportingStore().unwatch()
      },
    },
  },
  beforeUnmount() {
    if (this.allowed) useImportingStore().unwatch()
  },
  methods: {
    number(n: number): string {
      return formatNumber(n, this.$i18n.locale)
    },
  },
}
</script>

<style scoped>
/* Measured on the page, not the window: the sidebar and the queue take
 * their share first (see Settings tabs in docs/styleguide.md). */
.tools-page {
  container-type: inline-size;
}

.tools-view {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr);
  height: calc(100dvh - var(--v-layout-top, 0px) - var(--v-layout-bottom, 0px));
}

.tools-view__head {
  padding: 16px 24px 0;
  border-bottom: 1px solid var(--beacon-hairline);
}

.tools-view__bar {
  display: flex;
  align-items: center;
  gap: 8px;
}

.tools-tabs {
  flex: 1;
  min-width: 0;
}

.tools-view__columns {
  display: grid;
  /* Wider with the page, so a wide screen gives the tools room too
   * rather than all of it to the list beside them. */
  grid-template-columns: minmax(360px, clamp(520px, 28cqi, 680px)) minmax(0, 1fr);
  min-height: 0;
}

.tools-view__pane,
.tools-view__menus,
.tools-view__output {
  /* v-virtual-scroll measures how far down its list begins from here. */
  position: relative;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 24px 24px 32px;
}

.tools-view__menus {
  border-right: 1px solid var(--beacon-hairline);
}

.tools-view__title {
  margin-bottom: 16px;
}

/* Settings' tab bar, so the two pages read as one family: the app's body
 * weight and case rather than Material's tracked capitals. */
.tools-tabs :deep(.v-tab) {
  text-transform: none;
  letter-spacing: 0;
  font-weight: 600;
  font-size: 0.95rem;
}

.tools-tabs__icon {
  margin-inline-end: 8px;
}

.tools-tabs__count {
  margin-inline-start: 8px;
  padding: 0 7px;
  border-radius: 999px;
  background: rgba(var(--v-theme-on-surface), 0.08);
  font-size: 0.8rem;
  font-variant-numeric: tabular-nums;
}

/* Too narrow for two columns: one, the tool's output under its controls. */
@container (max-width: 879px) {
  .tools-view,
  .tools-view__columns {
    display: block;
    height: auto;
  }

  .tools-view {
    padding: 16px 16px 32px;
  }

  .tools-view__head {
    margin-bottom: 16px;
    padding: 0;
  }

  .tools-view__pane,
  .tools-view__menus,
  .tools-view__output {
    position: static;
    overflow: visible;
    padding: 0;
    border: 0;
  }

  .tools-view__tool-output:not(:empty) {
    margin-top: 16px;
  }
}
</style>
