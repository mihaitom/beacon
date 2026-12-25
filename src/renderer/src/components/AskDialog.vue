<template>
  <v-dialog :model-value="open" max-width="420" @update:model-value="answer(false)">
    <v-card>
      <v-card-title class="ask-dialog__title">{{ shown.title }}</v-card-title>
      <v-card-text>
        <p v-for="(line, index) in shown.lines" :key="index" class="ask-dialog__line">
          {{ line }}
        </p>
        <v-switch
          v-if="choice"
          v-model="on"
          :label="choice.label"
          color="primary"
          density="compact"
          hide-details
          class="ask-dialog__switch"
        />
        <div v-if="selection" class="beacon-panel beacon-panel--flush ask-dialog__options">
          <label v-for="option in selection.options" :key="option.value" class="ask-dialog__option">
            <span class="text-body-medium ask-dialog__name">{{ option.label }}</span>
            <span v-if="option.count" class="text-body-small text-medium-emphasis">
              {{ option.count }}
            </span>
            <v-checkbox-btn v-model="picked" :value="option.value" color="primary" />
          </label>
        </div>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="answer(false)">{{ shown.cancel }}</v-btn>
        <v-btn
          variant="text"
          :color="shown.destructive ? 'error' : 'primary'"
          :disabled="!!selection && !picked.length"
          @click="answer(true)"
        >
          {{ shown.confirm }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
export interface Question {
  title: string
  lines: string[]
  confirm: string
  cancel: string
  /** Confirming loses something. */
  destructive?: boolean
}

/** A question with a switch in it, which can change what is asked. */
export interface Choice {
  label: string
  ask: (on: boolean) => Question
}

/** A question about several things, each of which can be left out. */
export interface Selection {
  options: { value: string; label: string; count?: string }[]
  ask: (picked: string[]) => Question
}

/** A yes or no asked in the middle of something:
 * `if (!(await this.$refs.ask.ask({ ... }))) return`. */
export default {
  name: 'AskDialog',
  data() {
    return {
      open: false,
      // Both kept while the dialog fades out, which would otherwise empty it.
      question: { title: '', lines: [], confirm: '', cancel: '' } as Question,
      choice: null as Choice | null,
      selection: null as Selection | null,
      on: true,
      picked: [] as string[],
      resolve: null as ((yes: boolean) => void) | null,
    }
  },
  computed: {
    shown(): Question {
      return this.choice?.ask(this.on) ?? this.selection?.ask(this.picked) ?? this.question
    },
  },
  beforeUnmount() {
    this.resolve?.(false)
  },
  methods: {
    ask(question: Question): Promise<boolean> {
      this.choice = null
      this.selection = null
      this.question = question
      return this.answered()
    },
    /** How the switch stood when it was confirmed, null when it was not. */
    async choose(choice: Choice): Promise<boolean | null> {
      this.selection = null
      this.choice = choice
      this.on = true
      return (await this.answered()) ? this.on : null
    },
    /** What was still picked when it was confirmed, null when it was not. All
     * of it is to begin with. */
    async pick(selection: Selection): Promise<string[] | null> {
      this.choice = null
      this.selection = selection
      this.picked = selection.options.map(({ value }) => value)
      return (await this.answered()) ? this.picked : null
    },
    answered(): Promise<boolean> {
      this.resolve?.(false)
      this.open = true
      return new Promise((resolve) => {
        this.resolve = resolve
      })
    },
    answer(yes: boolean): void {
      this.open = false
      this.resolve?.(yes)
      this.resolve = null
    },
  },
}
</script>

<style scoped>
/* An album's name is in there, and as long as it wants to be. */
.ask-dialog__title {
  white-space: normal;
}

.ask-dialog__line + .ask-dialog__line {
  margin-top: 8px;
}

.ask-dialog__switch,
.ask-dialog__options {
  margin-top: 12px;
}

.ask-dialog__option {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 4px 8px 4px 16px;
  cursor: pointer;
}

.ask-dialog__option + .ask-dialog__option {
  border-top: 1px solid var(--beacon-hairline);
}

.ask-dialog__name {
  flex: 1;
}

.ask-dialog__option .v-checkbox-btn {
  flex: none;
}
</style>
