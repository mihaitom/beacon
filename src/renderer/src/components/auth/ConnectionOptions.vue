<template>
  <!-- One row per option, saying what it is for or what is set. Only the one
   - being filled in takes up room. -->
  <v-expansion-panels
    :model-value="open"
    variant="accordion"
    elevation="0"
    class="connection-options"
    @update:model-value="$emit('update:open', $event)"
  >
    <v-expansion-panel
      v-for="option in options"
      :key="option.name"
      :value="option.name"
      :readonly="option.unavailable"
    >
      <v-expansion-panel-title
        :hide-actions="option.unavailable"
        class="connection-option"
        :class="{ 'connection-option--unavailable': option.unavailable }"
      >
        <v-icon
          :icon="option.icon"
          :color="option.value ? 'primary' : undefined"
          size="20"
          class="connection-option__icon"
        />
        <span class="connection-option__text">
          <span class="text-body-medium">{{ option.title }}</span>
          <span
            class="text-body-small connection-option__state"
            :class="{ 'connection-option__state--set': option.value }"
          >
            {{ option.value || option.purpose }}
          </span>
        </span>
      </v-expansion-panel-title>
      <v-expansion-panel-text v-if="!option.unavailable">
        <slot v-if="option.name === 'internal'" name="internal" />
        <access-fields
          v-else-if="option.name === 'access'"
          :kind="kind"
          :fields="fields"
          :kinds="kinds"
          :hint="accessHint"
          @update:kind="$emit('update:kind', $event)"
          @update:fields="$emit('update:fields', $event)"
        />
        <template v-else>
          <certificate-fields
            :files="files"
            :password="certificatePassword"
            @update:files="$emit('update:files', $event)"
            @update:password="$emit('update:certificatePassword', $event)"
          />
          <p class="text-body-small text-medium-emphasis">{{ $t('auth.certificateHint') }}</p>
        </template>
      </v-expansion-panel-text>
    </v-expansion-panel>
  </v-expansion-panels>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import type { AccessFields as Fields, AccessKind } from '@/services/loginAccess'
import AccessFields from './AccessFields.vue'
import CertificateFields from './CertificateFields.vue'
import {
  accessKindOptions,
  type ConnectionOption,
  type ConnectionOptionName,
} from './connectionOptions'

/** What a login can need besides the account: the rows under Advanced. */
export default {
  name: 'ConnectionOptions',
  components: { AccessFields, CertificateFields },
  props: {
    options: { type: Array as PropType<ConnectionOption[]>, required: true },
    open: { type: String as PropType<ConnectionOptionName>, default: undefined },
    kind: { type: String as PropType<AccessKind>, required: true },
    fields: { type: Object as PropType<Fields>, required: true },
    files: { type: Array as PropType<File[]>, required: true },
    certificatePassword: { type: String as PropType<string | null>, default: null },
  },
  emits: [
    'update:open',
    'update:kind',
    'update:fields',
    'update:files',
    'update:certificatePassword',
  ],
  computed: {
    kinds: accessKindOptions,
    accessHint(): string {
      if (this.kind === 'basic') return this.$t('auth.accessBasicHint')
      if (this.kind === 'headers') return this.$t('auth.accessHeadersHint')
      return this.$t('auth.accessHint')
    },
  },
}
</script>

<style scoped>
/* The rows share one outline, in the server tiles' own edge and corner. */
.connection-options {
  border: 1px solid var(--beacon-hairline);
  border-radius: 12px;
  overflow: hidden;
}

.connection-options :deep(.v-expansion-panel) {
  background: rgba(var(--v-theme-on-surface), 0.03);
}

.connection-options :deep(.v-expansion-panel-text__wrapper) {
  padding: 4px 12px 14px;
}

.connection-option {
  min-height: 56px;
  padding: 8px 12px;
}

.connection-option--unavailable {
  cursor: default;
}

.connection-option__icon {
  margin-right: 12px;
  opacity: 0.8;
}

.connection-option__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  gap: 2px;
}

.connection-option__state {
  color: rgba(var(--v-theme-on-surface), 0.6);
  line-height: 1.35;
}

/* A value can be a long address or file name; a purpose may wrap. */
.connection-option__state--set {
  color: rgb(var(--v-theme-primary));
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
