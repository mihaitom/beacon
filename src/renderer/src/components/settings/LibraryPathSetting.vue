<template>
  <div class="setting library-path">
    <h3 v-if="named" class="text-body-large">{{ libraries[0]!.name }}</h3>
    <v-radio-group
      v-model="choice"
      hide-details
      class="library-path__choices"
      :aria-label="$t('settings.paths.templates')"
    >
      <v-radio
        v-for="template in PATTERN_TEMPLATES"
        :key="template.key"
        :value="template.key"
        class="library-path__choice"
      >
        <template #label>
          <span class="library-path__label">
            <span class="text-body-medium">{{
              $t(`settings.paths.template.${template.key}`)
            }}</span>
            <path-trail
              v-for="example in examplesOf(template)"
              :key="example"
              :path="example"
              class="text-body-small"
            />
          </span>
        </template>
      </v-radio>
      <v-radio value="custom" class="library-path__choice">
        <template #label>
          <span class="text-body-medium">{{ $t('settings.paths.template.custom') }}</span>
        </template>
      </v-radio>
    </v-radio-group>

    <div v-if="custom" class="library-path__custom">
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
      />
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
      <p class="setting__hint">{{ $t('settings.paths.syntax', SYNTAX) }}</p>
      <div v-if="examples.length" class="library-path__examples" aria-live="polite">
        <span class="eyebrow-label">{{ $t('settings.paths.example') }}</span>
        <path-trail
          v-for="example in examples"
          :key="example"
          :path="example"
          class="text-body-medium"
        />
      </div>
    </div>
    <p v-else-if="problem" class="text-body-small text-error" role="alert">{{ problem }}</p>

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
      <v-btn v-if="changed" variant="text" rounded="pill" :disabled="saving" @click="cancel">
        {{ $t('common.cancel') }}
      </v-btn>
      <v-btn
        v-else
        class="library-path__rename"
        variant="text"
        size="small"
        append-icon="mdi-arrow-right"
        :to="{ name: 'tools', params: { tool: 'tags' } }"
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
import PathTrail from './PathTrail.vue'

/** Handed to the text rather than written in it: vue-i18n reads braces and
 * bars in a message as its own. */
const SYNTAX = { optional: '[ ({year})]', first: '{albumartist|artist}' }

type Template = (typeof PATTERN_TEMPLATES)[number]

const templateOf = (pattern: string): Template | undefined =>
  PATTERN_TEMPLATES.find((template) => template.pattern === pattern)

/** How long typing rests before the examples are asked for. */
const EXAMPLE_DELAY_MS = 250

/** Songs shown as examples, and libraries asked for them. */
const EXAMPLES = 3

/** How the files of a library, or of several alike, are named, with what
 * that makes of a few of their songs. Files named otherwise are renamed on the Tools page. */
export default {
  name: 'LibraryPathSetting',
  components: { PathTrail },
  props: {
    libraries: { type: Array as PropType<OwnLibrary[]>, required: true },
    /** Say which library it is: there are several. */
    named: { type: Boolean, default: false },
  },
  emits: {
    /** One of them; several come one by one. */
    saved: (library: OwnLibrary) => !!library,
    cancel: () => true,
  },
  data() {
    const pattern = this.libraries[0]?.pattern ?? ''
    return {
      SYNTAX,
      PATTERN_NAMES,
      PATTERN_TEMPLATES,
      pattern,
      /** The pattern is typed rather than one of the templates. */
      custom: !templateOf(pattern),
      /** What each template makes of the library's songs, by its key. */
      templateExamples: {} as Record<string, string[]>,
      examples: [] as string[],
      problem: '',
      saving: false,
      timer: null as ReturnType<typeof setTimeout> | null,
      // Only the answer to what was typed last is shown.
      asked: 0,
    }
  },
  computed: {
    choice: {
      get(): string {
        return (this.custom ? undefined : templateOf(this.pattern)?.key) ?? 'custom'
      },
      set(key: string) {
        const template = PATTERN_TEMPLATES.find((one) => one.key === key)
        this.custom = !template
        // A path of one's own starts from what was chosen before.
        if (template) this.pattern = template.pattern
      },
    },
    /** Those that name their files otherwise until now. */
    outdated(): OwnLibrary[] {
      return this.libraries.filter(({ pattern }) => pattern !== this.pattern.trim())
    },
    changed(): boolean {
      return this.outdated.length > 0
    },
  },
  watch: {
    pattern() {
      if (this.timer !== null) clearTimeout(this.timer)
      this.timer = setTimeout(() => void this.show(), EXAMPLE_DELAY_MS)
    },
    // Not while saving: the first of several is there before the others.
    'libraries.0.pattern'() {
      if (!this.saving) this.reset()
    },
  },
  created() {
    void this.show()
    void this.showTemplates()
  },
  beforeUnmount() {
    if (this.timer !== null) clearTimeout(this.timer)
  },
  methods: {
    async examplesFor(pattern: string): Promise<string[]> {
      // One without songs only has a made-up example.
      const filled = this.libraries.filter(({ songs }) => songs)
      const some = (filled.length ? filled : this.libraries.slice(0, 1)).slice(0, EXAMPLES)
      const found = await Promise.all(some.map(({ id }) => pathExamples(id, pattern)))
      return [...new Set(found.flat())].slice(0, EXAMPLES)
    },
    async showTemplates(): Promise<void> {
      await Promise.all(
        PATTERN_TEMPLATES.map(async ({ key, pattern }) => {
          try {
            this.templateExamples[key] = await this.examplesFor(pattern)
          } catch {
            // Its name says enough, and show() tells what is wrong.
          }
        }),
      )
    },
    /** One each to compare, all of them for the one chosen. */
    examplesOf({ key }: Template): string[] {
      const examples = this.templateExamples[key] ?? []
      return this.choice === key ? examples : examples.slice(0, 1)
    },
    async show(): Promise<void> {
      const asked = ++this.asked
      if (!this.pattern.trim()) {
        this.examples = []
        this.problem = this.$t('settings.paths.problem.empty')
        return
      }
      try {
        const examples = await this.examplesFor(this.pattern.trim())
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
      this.pattern = this.libraries[0]?.pattern ?? ''
      this.custom = !templateOf(this.pattern)
    },
    cancel(): void {
      this.reset()
      this.$emit('cancel')
    },
    async save(): Promise<void> {
      if (!this.changed || this.saving || !this.pattern.trim()) return
      this.saving = true
      try {
        const pattern = this.pattern.trim()
        for (const { id } of this.outdated) {
          this.$emit('saved', await updateLibrary(id, { pattern }))
        }
      } catch (error) {
        this.problem = this.problemOf(error)
      } finally {
        this.saving = false
      }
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

.library-path__field :deep(input) {
  font-family: ui-monospace, 'Cascadia Mono', 'Segoe UI Mono', Menlo, monospace;
  font-size: 0.8125rem;
}

.library-path__choice {
  align-items: flex-start;
}

.library-path__choice :deep(.v-label) {
  /* In line with the button, which is taller than one line of text. */
  padding-block: 10px;
  opacity: 1;
}

.library-path__label,
.library-path__custom {
  display: flex;
  flex-direction: column;
}

.library-path__label {
  gap: 2px;
}

.library-path__custom {
  gap: 12px;
}

.library-path__names,
.library-path__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

/* Its text, not its padding, in line with what is above. */
.library-path__rename {
  margin-inline-start: -10px;
}

.library-path__examples {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
</style>
