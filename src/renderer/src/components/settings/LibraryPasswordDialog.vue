<template>
  <v-dialog
    :model-value="modelValue"
    max-width="420"
    @update:model-value="$emit('update:modelValue', $event)"
    @after-leave="reset"
  >
    <v-card class="library-password-dialog">
      <v-card-title class="library-password-dialog__title">{{ title }}</v-card-title>
      <v-card-text class="library-password-dialog__body">
        <p v-if="hint" class="text-body-medium text-medium-emphasis">{{ hint }}</p>
        <v-text-field
          v-if="askCurrent"
          v-model="current"
          type="password"
          autocomplete="current-password"
          :label="$t('settings.ownLibrary.currentPassword')"
          variant="solo-filled"
          hide-details="auto"
          :error-messages="currentError"
          autofocus
        />
        <v-text-field
          v-model="password"
          type="password"
          autocomplete="new-password"
          :label="$t('settings.ownLibrary.newPassword')"
          variant="solo-filled"
          hide-details
          :autofocus="!askCurrent"
        />
        <v-text-field
          v-model="repeated"
          type="password"
          autocomplete="new-password"
          :label="$t('settings.ownLibrary.repeatPassword')"
          variant="solo-filled"
          hide-details="auto"
          :error-messages="mismatch ? $t('settings.ownLibrary.passwordsDiffer') : ''"
          @keyup.enter="submit"
        />
        <p v-if="error" class="library-password-dialog__error text-body-medium">{{ error }}</p>
      </v-card-text>
      <v-card-actions class="library-password-dialog__actions">
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn color="primary" :loading="busy" :disabled="!canSave" @click="submit">
          {{ $t('common.save') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import { ownLibraryErrorKey } from '@/services/connect/ownLibrary'

/** A new password for an account of Beacon's own library: one's own, with
 * the current one, or someone else's, set by an administrator. `save`
 * throws what the library answered. */
export default {
  name: 'LibraryPasswordDialog',
  props: {
    modelValue: { type: Boolean, required: true },
    title: { type: String, required: true },
    hint: { type: String, default: '' },
    askCurrent: { type: Boolean, default: false },
    save: {
      type: Function as PropType<(current: string, password: string) => Promise<unknown>>,
      required: true,
    },
  },
  emits: ['update:modelValue', 'saved'],
  data() {
    return {
      current: '',
      password: '',
      repeated: '',
      busy: false,
      currentError: '',
      error: '',
    }
  },
  computed: {
    mismatch(): boolean {
      return !!this.repeated && this.repeated !== this.password
    },
    canSave(): boolean {
      return (
        !this.busy &&
        !!this.password &&
        this.password === this.repeated &&
        (!this.askCurrent || !!this.current)
      )
    },
  },
  methods: {
    reset() {
      this.current = ''
      this.password = ''
      this.repeated = ''
      this.currentError = ''
      this.error = ''
    },
    async submit() {
      if (!this.canSave) return
      this.busy = true
      this.currentError = ''
      this.error = ''
      try {
        await this.save(this.current, this.password)
        this.$emit('saved')
        this.$emit('update:modelValue', false)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        if (key === 'wrong_password') {
          this.currentError = this.$t('settings.ownLibrary.wrongPassword')
        } else if (key === 'too_many_tries') {
          this.currentError = this.$t('settings.ownLibrary.tooManyTries')
        } else {
          this.error = this.$t('settings.ownLibrary.failed')
          console.error('[settings] Setting a password failed:', error)
        }
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.library-password-dialog.v-card {
  border-radius: 16px;
}

.library-password-dialog__title {
  padding-top: 20px;
  white-space: normal;
  overflow-wrap: anywhere;
}

.library-password-dialog__body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-top: 12px;
  padding-bottom: 8px;
}

.library-password-dialog__error {
  color: rgb(var(--v-theme-error));
}

.library-password-dialog__actions {
  padding: 8px 24px 20px;
}
</style>
