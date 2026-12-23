<template>
  <v-checkbox
    v-if="field === 'compilation'"
    :model-value="values.length > 0"
    :indeterminate="various && !edited"
    :label="name"
    :disabled="disabled"
    class="tag-field"
    :class="{ 'tag-field--changed': changed }"
    color="primary"
    density="compact"
    hide-details
    @update:model-value="$emit('edit', $event ? ['1'] : [])"
  />
  <component
    :is="control"
    v-else
    v-bind="controlProps"
    :label="inRow ? undefined : name"
    :aria-label="name"
    :single-line="inRow"
    :flat="inRow"
    :placeholder="placeholder"
    :persistent-placeholder="!!placeholder"
    :disabled="disabled"
    :messages="
      before === null ? '' : $t('tagging.before', { value: before || $t('tagging.empty') })
    "
    class="tag-field"
    :class="{ 'tag-field--changed': changed, 'tag-field--in-row': inRow }"
    :error-messages="problem ? $t(`tagging.problem.${problem}`) : ''"
    variant="solo-filled"
    :density="inRow ? 'compact' : 'comfortable'"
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
        :aria-label="`${$t('tagging.reset')}: ${name}`"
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
        :aria-label="`${$t('tagging.removeFromAll')}: ${name}`"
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
    /** Stands in a row of the info dialog, which has the label already. */
    inRow: { type: Boolean, default: false },
    /** Other than the field's usual name. */
    label: { type: String, default: '' },
    /** What the file has, shown below the field; null shows nothing. */
    before: { type: String as PropType<string | null>, default: null },
  },
  emits: {
    edit: (values: string[] | null) => values === null || Array.isArray(values),
  },
  computed: {
    several(): boolean {
      return holdsSeveral(this.field)
    },
    /** Typed here, or brought along by what was typed elsewhere. */
    changed(): boolean {
      return this.edited || this.before !== null
    },
    name(): string {
      return this.label || this.$t(`tagging.fields.${this.field}`)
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
      return this.field === 'comment'
        ? { ...text, autoGrow: true, rows: this.inRow ? 1 : 2, maxRows: 6 }
        : text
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

<style scoped>
.tag-field--changed :deep(.v-field) {
  box-shadow: inset 3px 0 rgb(var(--v-theme-primary));
}

/* As high as the line of text it takes the place of, and set like it.
 * Vuetify sets these on the elements themselves, by density and variant. */
.tag-field--in-row :deep(.v-field) {
  --v-input-control-height: 32px;
  --v-field-padding-start: 10px;
  --v-field-padding-end: 10px;
  font-size: 0.8125rem;
}

.tag-field--in-row :deep(.v-field__input) {
  min-height: 32px;
  padding-block: 4px;
}

/* The view's own chips (InfoRows.vue), with a cross. */
.tag-field--in-row :deep(.v-chip) {
  color: rgb(var(--v-theme-primary));
}

.tag-field--in-row :deep(.v-input__details) {
  padding-inline: 10px;
}
</style>
