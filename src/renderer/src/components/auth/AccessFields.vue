<template>
  <v-select
    :model-value="kind"
    :items="kinds"
    :aria-label="$t('auth.access')"
    variant="solo-filled"
    hide-details
    class="access-field"
    @update:model-value="$emit('update:kind', $event)"
  />
  <template v-if="kind === 'basic'">
    <v-text-field
      :model-value="fields.username"
      :label="$t('auth.accessUsername')"
      variant="solo-filled"
      clearable
      hide-details
      class="access-field"
      id="access-username"
      name="access-username"
      autocapitalize="off"
      autocorrect="off"
      spellcheck="false"
      autocomplete="off"
      @update:model-value="set('username', $event)"
    />
    <v-text-field
      :model-value="fields.password"
      :label="$t('auth.accessPassword')"
      type="password"
      variant="solo-filled"
      clearable
      hide-details
      class="access-field"
      id="access-password"
      name="access-password"
      autocomplete="off"
      @update:model-value="set('password', $event)"
    />
  </template>
  <template v-else-if="kind === 'cloudflare'">
    <v-text-field
      :model-value="fields.clientId"
      label="CF-Access-Client-Id"
      variant="solo-filled"
      clearable
      hide-details
      class="access-field"
      id="access-client-id"
      name="access-client-id"
      autocapitalize="off"
      autocorrect="off"
      spellcheck="false"
      autocomplete="off"
      @update:model-value="set('clientId', $event)"
    />
    <v-text-field
      :model-value="fields.clientSecret"
      label="CF-Access-Client-Secret"
      type="password"
      variant="solo-filled"
      clearable
      hide-details
      class="access-field"
      id="access-client-secret"
      name="access-client-secret"
      autocomplete="off"
      @update:model-value="set('clientSecret', $event)"
    />
  </template>
  <v-textarea
    v-else-if="kind === 'headers'"
    :model-value="fields.headers"
    :label="$t('auth.accessHeaders')"
    placeholder="X-Access-Token: ..."
    variant="solo-filled"
    rows="2"
    hide-details
    auto-grow
    class="access-field"
    id="access-headers"
    name="access-headers"
    autocapitalize="off"
    autocorrect="off"
    spellcheck="false"
    autocomplete="off"
    @update:model-value="set('headers', $event)"
  />
  <p v-if="hint" class="text-body-small text-medium-emphasis">{{ hint }}</p>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { AccessFields, AccessKind } from '@/services/loginAccess'

/** A way past a login page in front of a media server, for the login page
 * and for linking a further server (see services/loginAccess.ts). */
export default {
  name: 'AccessFields',
  props: {
    kind: { type: String as PropType<AccessKind>, required: true },
    fields: { type: Object as PropType<AccessFields>, required: true },
    kinds: { type: Array as PropType<{ title: string; value: AccessKind }[]>, required: true },
    hint: { type: String, default: '' },
  },
  emits: ['update:kind', 'update:fields'],
  methods: {
    set(name: keyof AccessFields, value: string | null): void {
      this.$emit('update:fields', { ...this.fields, [name]: value })
    },
  },
}
</script>

<style scoped>
.access-field {
  margin-bottom: 12px;
}
</style>
