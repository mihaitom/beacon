<template>
  <div class="beacon-panel tag-hardlinks">
    <v-switch
      :model-value="modelValue"
      :label="$t('tagging.hardlinks', { n: $n(count) }, count)"
      color="primary"
      density="compact"
      hide-details
      @update:model-value="$emit('update:modelValue', !!$event)"
    />
    <p class="text-body-small text-medium-emphasis">{{ $t('tagging.hardlinksHint') }}</p>
  </div>
</template>

<script lang="ts">
/** Allows writing files that exist under a second name as well. */
export default {
  name: 'TagHardlinks',
  props: {
    modelValue: { type: Boolean, required: true },
    /** How many files it is about. */
    count: { type: Number, required: true },
  },
  emits: ['update:modelValue'],
}
</script>
