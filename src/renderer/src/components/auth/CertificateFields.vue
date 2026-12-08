<template>
  <v-file-input
    :model-value="files"
    :label="$t('auth.certificatePick')"
    accept=".p12,.pfx,.pem,.crt,.cer,.key"
    multiple
    variant="solo-filled"
    prepend-icon=""
    hide-details
    class="certificate-field"
    name="certificate"
    @update:model-value="$emit('update:files', [$event ?? []].flat())"
  />
  <v-text-field
    v-if="files.length"
    :model-value="password"
    :label="$t('auth.certificatePassword')"
    type="password"
    variant="solo-filled"
    clearable
    hide-details
    class="certificate-field"
    name="certificate-password"
    autocomplete="off"
    @update:model-value="$emit('update:password', $event)"
  />
</template>

<script lang="ts">
import type { PropType } from 'vue'

/** A client certificate to sign in with, see AccessFields.vue. */
export default {
  name: 'CertificateFields',
  props: {
    files: { type: Array as PropType<File[]>, required: true },
    password: { type: String as PropType<string | null>, default: '' },
  },
  emits: ['update:files', 'update:password'],
}
</script>

<style scoped>
.certificate-field {
  margin-bottom: 12px;
}
</style>
