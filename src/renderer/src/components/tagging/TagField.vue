<template>
  <v-checkbox
    v-if="field === 'compilation'"
    :model-value="values.length > 0"
    :indeterminate="various && !edited"
    :label="label"
    :disabled="disabled"
    color="primary"
    density="compact"
    hide-details
    @update:model-value="$emit('edit', $event ? ['1'] : [])"
  />
  <component
    :is="control"
    v-else
    v-bind="controlProps"
    :label="label"
    :placeholder="placeholder"
    :persistent-placeholder="!!placeholder"
    :disabled="disabled"
    :error-messages="problem ? $t(`tagging.problem.${problem}`) : ''"
    variant="solo-filled"
    density="comfortable"
    hide-details="auto"
    @update:model-value="onInput"
  >
    <template v-if="edited || various" #append-inner>
      <v-btn
        v-if="edited"
        icon="mdi-undo-variant"
        variant="text"
        size="x-small"
        :title="$t('tagging.reset')"
        :aria-label="`${$t('tagging.reset')}: ${label}`"
        @click.stop="$emit('edit', null)"
      />
      <!-- Emptying a field that differs only means nothing was typed, so
         - taking the value out of every song needs a button of its own. -->
      <v-btn
        v-else
        icon="mdi-close"
        variant="text"
        size="x-small"
        :disabled="disabled"
        :title="$t('tagging.removeFromAll')"
        :aria-label="`${$t('tagging.removeFromAll')}: ${label}`"
        @click.stop="$emit('edit', [])"
      />
    </template>
  </component>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { VCombobox, VTextarea, VTextField } from 'vuetify/components'
import { fieldProblem, holdsSeveral, valueText } from '@/services/library/tagEditing'

/** One tag field: chips where it holds several values, text otherwise.
 * What it shows is the owner's; it reports every edit, and null for taking
 * one back. */
export default {
  name: 'TagField',
  props: {
    field: { type: String, required: true },
    values: { type: Array as PropType<string[]>, default: () => [] },
    /** The files differ, so there is no one value to show. */
    various: { type: Boolean, default: false },
    edited: { type: Boolean, default: false },
    disabled: { type: Boolean, default: false },
  },
  emits: {
    edit: (values: string[] | null) => values === null || Array.isArray(values),
  },
  computed: {
    several(): boolean {
      return holdsSeveral(this.field)
    },
    label(): string {
      return this.$t(`tagging.fields.${this.field}`)
    },
    problem() {
      return this.edited ? fieldProblem(this.field, this.values) : ''
    },
    placeholder(): string | undefined {
      if (!this.various) return undefined
      return this.$t(this.edited ? 'tagging.removed' : 'tagging.various')
    },
    control() {
      if (this.several) return VCombobox
      return this.field === 'comment' ? VTextarea : VTextField
    },
    controlProps(): Record<string, unknown> {
      if (this.several) {
        return {
          modelValue: this.values,
          multiple: true,
          chips: true,
          closableChips: true,
          // Taggers write "Rock; Pop", so that is what gets pasted.
          delimiters: [';'],
          hideNoData: true,
          menuIcon: '',
        }
      }
      const text = { modelValue: valueText(this.values) }
      return this.field === 'comment' ? { ...text, autoGrow: true, rows: 2, maxRows: 6 } : text
    },
  },
  methods: {
    onInput(value: unknown): void {
      const values = this.several
        ? ((value as string[] | null) ?? [])
        : value
          ? [String(value)]
          : []
      // Back to nothing typed, not "remove it from every song".
      this.$emit('edit', this.various && !values.length ? null : values)
    },
  },
}
</script>
