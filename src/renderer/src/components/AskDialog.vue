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
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="answer(false)">{{ shown.cancel }}</v-btn>
        <v-btn
          variant="text"
          :color="shown.destructive ? 'error' : 'primary'"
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
      on: true,
      resolve: null as ((yes: boolean) => void) | null,
    }
  },
  computed: {
    shown(): Question {
      return this.choice?.ask(this.on) ?? this.question
    },
  },
  beforeUnmount() {
    this.resolve?.(false)
  },
  methods: {
    ask(question: Question): Promise<boolean> {
      this.choice = null
      this.question = question
      return this.answered()
    },
    /** How the switch stood when it was confirmed, null when it was not. */
    async choose(choice: Choice): Promise<boolean | null> {
      this.choice = choice
      this.on = true
      return (await this.answered()) ? this.on : null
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

.ask-dialog__switch {
  margin-top: 12px;
}
</style>
