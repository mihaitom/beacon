<template>
  <v-dialog :model-value="!!question" max-width="420" @update:model-value="answer(false)">
    <v-card>
      <v-card-title class="ask-dialog__title">{{ shown.title }}</v-card-title>
      <v-card-text>
        <p v-for="(line, index) in shown.lines" :key="index" class="ask-dialog__line">
          {{ line }}
        </p>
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

/** A yes or no asked in the middle of something:
 * `if (!(await this.$refs.ask.ask({ ... }))) return`. */
export default {
  name: 'AskDialog',
  data() {
    return {
      question: null as Question | null,
      // Kept while the dialog fades out, which would otherwise empty it.
      shown: { title: '', lines: [], confirm: '', cancel: '' } as Question,
      resolve: null as ((yes: boolean) => void) | null,
    }
  },
  beforeUnmount() {
    this.resolve?.(false)
  },
  methods: {
    ask(question: Question): Promise<boolean> {
      this.resolve?.(false)
      this.question = this.shown = question
      return new Promise((resolve) => {
        this.resolve = resolve
      })
    },
    answer(yes: boolean): void {
      this.question = null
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
</style>
