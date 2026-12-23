<template>
  <div class="setting library-path">
    <h3 v-if="named" class="text-body-large">{{ library.name }}</h3>
    <v-text-field
      ref="field"
      v-model="pattern"
      :label="$t('settings.paths.pattern')"
      :error-messages="problem"
      variant="solo-filled"
      autocomplete="off"
      autocapitalize="off"
      spellcheck="false"
      maxlength="500"
      hide-details="auto"
      class="library-path__field"
      @keyup.enter="save"
    >
      <template #append-inner>
        <v-menu location="bottom end">
          <template #activator="{ props: menu }">
            <v-btn
              v-bind="menu"
              icon="mdi-chevron-down"
              variant="text"
              size="small"
              :aria-label="$t('settings.paths.templates')"
              :title="$t('settings.paths.templates')"
            />
          </template>
          <v-list density="compact">
            <v-list-subheader>{{ $t('settings.paths.templates') }}</v-list-subheader>
            <v-list-item
              v-for="template in PATTERN_TEMPLATES"
              :key="template"
              :active="template === pattern"
              @click="pattern = template"
            >
              <span class="library-path__code">{{ template }}</span>
            </v-list-item>
          </v-list>
        </v-menu>
      </template>
    </v-text-field>

    <div class="library-path__names" role="group" :aria-label="$t('settings.paths.insert')">
      <v-chip
        v-for="name in PATTERN_NAMES"
        :key="name"
        size="small"
        variant="tonal"
        :title="`{${name}}`"
        @click="insert(name)"
      >
        {{ $t(`settings.paths.names.${name}`) }}
      </v-chip>
    </div>

    <div v-if="examples.length" class="library-path__examples" aria-live="polite">
      <span class="eyebrow-label">{{ $t('settings.paths.example') }}</span>
      <span v-for="example in examples" :key="example" class="text-body-medium library-path__code">
        {{ example }}
      </span>
    </div>

    <div class="library-path__actions">
      <v-btn
        v-if="changed"
        color="primary"
        variant="flat"
        rounded="pill"
        :loading="saving"
        :disabled="!!problem || !pattern.trim()"
        @click="save"
      >
        {{ $t('common.save') }}
      </v-btn>
      <v-btn v-if="changed" variant="text" rounded="pill" :disabled="saving" @click="reset">
        {{ $t('common.cancel') }}
      </v-btn>
      <v-btn
        v-else
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-folder-edit-outline"
        @click="rename"
      >
        {{ $t('settings.paths.rename') }}
      </v-btn>
    </div>
  </div>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  PATTERN_NAMES,
  PATTERN_TEMPLATES,
  pathExamples,
  patternProblem,
} from '@/services/connect/filePaths'
import { updateLibrary, type OwnLibrary } from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'

/** How long typing rests before the examples are asked for. */
const EXAMPLE_DELAY_MS = 250

/** How one library's files are named, with what that makes of a few of its
 * songs, and renaming what is named otherwise (RenameDialog.vue). */
export default {
  name: 'LibraryPathSetting',
  props: {
    library: { type: Object as PropType<OwnLibrary>, required: true },
    /** Say which library it is: there are several. */
    named: { type: Boolean, default: false },
  },
  emits: {
    saved: (library: OwnLibrary) => !!library,
  },
  data() {
    return {
      PATTERN_NAMES,
      PATTERN_TEMPLATES,
      pattern: this.library.pattern ?? '',
      examples: [] as string[],
      problem: '',
      saving: false,
      timer: null as ReturnType<typeof setTimeout> | null,
      // Only the answer to what was typed last is shown.
      asked: 0,
    }
  },
  computed: {
    changed(): boolean {
      return this.pattern.trim() !== this.library.pattern
    },
  },
  watch: {
    pattern() {
      if (this.timer !== null) clearTimeout(this.timer)
      this.timer = setTimeout(() => void this.show(), EXAMPLE_DELAY_MS)
    },
    'library.pattern'() {
      this.reset()
    },
  },
  created() {
    void this.show()
  },
  beforeUnmount() {
    if (this.timer !== null) clearTimeout(this.timer)
  },
  methods: {
    async show(): Promise<void> {
      const asked = ++this.asked
      if (!this.pattern.trim()) {
        this.examples = []
        this.problem = this.$t('settings.paths.problem.empty')
        return
      }
      try {
        const examples = await pathExamples(this.library.id, this.pattern.trim())
        if (asked !== this.asked) return
        this.examples = examples
        this.problem = ''
      } catch (error) {
        if (asked !== this.asked) return
        // The last examples stay: half a word typed is no reason to jump.
        this.problem = this.problemOf(error)
      }
    },
    problemOf(error: unknown): string {
      const wrong = patternProblem(error)
      return wrong
        ? this.$t(`settings.paths.problem.${wrong.key}`, { about: wrong.about })
        : describeTagError(error, this.$t)
    },
    /** Where the cursor is, or at the end. */
    async insert(name: string): Promise<void> {
      const input = (this.$refs.field as { $el: HTMLElement }).$el.querySelector('input')
      const from = input?.selectionStart ?? this.pattern.length
      const to = input?.selectionEnd ?? from
      const text = `{${name}}`
      this.pattern = this.pattern.slice(0, from) + text + this.pattern.slice(to)
      await this.$nextTick()
      input?.focus()
      input?.setSelectionRange(from + text.length, from + text.length)
    },
    reset(): void {
      this.pattern = this.library.pattern ?? ''
    },
    async save(): Promise<void> {
      if (!this.changed || this.saving || !this.pattern.trim()) return
      this.saving = true
      try {
        this.$emit('saved', await updateLibrary(this.library.id, { pattern: this.pattern.trim() }))
      } catch (error) {
        this.problem = this.problemOf(error)
      } finally {
        this.saving = false
      }
    },
    rename(): void {
      this.$emitter.emit('renameFiles', { library: this.library.id, name: this.library.name })
    },
  },
}
</script>

<style scoped>
.library-path {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.library-path__field :deep(input),
.library-path__code {
  font-family: ui-monospace, 'Cascadia Mono', 'Segoe UI Mono', Menlo, monospace;
  font-size: 0.8125rem;
}

.library-path__names,
.library-path__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.library-path__examples {
  display: flex;
  flex-direction: column;
  gap: 4px;
  overflow-wrap: anywhere;
}
</style>
