<template>
  <!-- Persistent once the password is there: a stray click beside the
     - dialog would take it away for good. -->
  <v-dialog
    :model-value="modelValue"
    max-width="420"
    :persistent="!!secret"
    @update:model-value="$emit('update:modelValue', $event)"
    @after-leave="reset"
  >
    <v-card v-if="secret" class="app-password-dialog">
      <v-card-title class="app-password-dialog__title">
        {{ $t('settings.ownLibrary.shownTitle', { name: createdName }) }}
      </v-card-title>
      <v-card-text class="app-password-dialog__body">
        <div class="beacon-panel app-password-dialog__secret-panel">
          <code class="app-password-dialog__secret">{{ secret }}</code>
          <v-btn
            color="primary"
            variant="flat"
            rounded="pill"
            :prepend-icon="copied ? 'mdi-check' : 'mdi-content-copy'"
            @click="copy"
          >
            {{ $t('settings.ownLibrary.copy') }}
          </v-btn>
        </div>
        <p class="app-password-dialog__once text-body-medium">
          <v-icon icon="mdi-alert-circle-outline" color="primary" size="20" />
          <span>{{
            $t(chosen ? 'settings.ownLibrary.onceChosen' : 'settings.ownLibrary.once', { username })
          }}</span>
        </p>
      </v-card-text>
      <v-card-actions class="app-password-dialog__actions">
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.close') }}
        </v-btn>
      </v-card-actions>
    </v-card>

    <v-card v-else class="app-password-dialog">
      <v-card-title class="app-password-dialog__title">
        {{ $t('settings.ownLibrary.passwordsAdd') }}
      </v-card-title>
      <v-card-text class="app-password-dialog__body">
        <v-text-field
          v-model="name"
          :label="$t('settings.ownLibrary.passwordName')"
          :placeholder="$t('settings.ownLibrary.passwordNameHint')"
          variant="solo-filled"
          maxlength="100"
          hide-details
          autofocus
          @keyup.enter="create"
        />
        <!-- Plain text, not masked: it is typed into a phone next, and the
           - next screen shows it anyway. -->
        <v-text-field
          v-model="ownPassword"
          :label="$t('settings.ownLibrary.passwordOwn')"
          :hint="$t('settings.ownLibrary.passwordOwnHint')"
          :error-messages="ownPasswordError"
          variant="solo-filled"
          maxlength="128"
          persistent-hint
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
          @keyup.enter="create"
        />
      </v-card-text>
      <v-card-actions class="app-password-dialog__actions">
        <v-spacer />
        <v-btn variant="text" @click="$emit('update:modelValue', false)">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn color="primary" :loading="busy" :disabled="!canCreate" @click="create">
          {{ $t('settings.ownLibrary.create') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { copyToClipboard } from '@/services/clipboard'
import { createAppPassword, ownLibraryErrorKey } from '@/services/connect/ownLibrary'
import { useAuthStore } from '@/stores/auth'

/** The library's own limits (library/internal/api/accounts.go). */
const MIN_OWN_PASSWORD = 8

const FAILED = 'settings.ownLibrary.failed'
const ERROR_MESSAGES: Record<string, string> = {
  too_many_passwords: 'settings.ownLibrary.tooManyPasswords',
  account_password: 'settings.ownLibrary.passwordIsAccount',
  password_taken: 'settings.ownLibrary.passwordTaken',
  too_many_tries: 'settings.ownLibrary.passwordTooManyChosen',
}

/** Makes a password for another app, or keeps one chosen for it, and
 * shows it the one time it is ever shown (DevicesAndAppsSection.vue). */
export default {
  name: 'AppPasswordDialog',
  props: {
    modelValue: { type: Boolean, required: true },
  },
  emits: ['update:modelValue', 'created'],
  data() {
    return {
      name: '',
      ownPassword: '',
      busy: false,
      secret: '',
      chosen: false,
      createdName: '',
      copied: false,
      copiedTimer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  computed: {
    canCreate(): boolean {
      return !this.busy && !!this.name.trim() && !this.ownPasswordError
    },
    /** Counted as the library counts, in characters, not UTF-16 units. */
    ownPasswordError(): string {
      const length = [...this.ownPassword].length
      if (length > 0 && length < MIN_OWN_PASSWORD) {
        return this.$t('settings.ownLibrary.passwordOwnShort')
      }
      return ''
    },
    username(): string {
      return useAuthStore().username
    },
  },
  beforeUnmount() {
    clearTimeout(this.copiedTimer)
  },
  methods: {
    reset() {
      this.name = ''
      this.ownPassword = ''
      this.chosen = false
      this.secret = ''
      this.createdName = ''
      this.copied = false
    },
    async create() {
      if (!this.canCreate) return
      this.busy = true
      try {
        const { password, ...entry } = await createAppPassword(this.name.trim(), this.ownPassword)
        this.secret = password
        this.chosen = !!this.ownPassword
        this.createdName = entry.name
        this.$emit('created', entry)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.passwordsTitle'),
          message: this.$t(ERROR_MESSAGES[ownLibraryErrorKey(error) ?? ''] ?? FAILED),
        })
        console.error('[settings] Creating an app password failed:', error)
      } finally {
        this.busy = false
      }
    },
    async copy() {
      if (!(await copyToClipboard(this.secret))) return
      clearTimeout(this.copiedTimer)
      this.copied = true
      this.copiedTimer = setTimeout(() => {
        this.copied = false
      }, 2000)
    },
  },
}
</script>

<style scoped>
.app-password-dialog.v-card {
  border-radius: 16px;
}

.app-password-dialog__title {
  padding-top: 20px;
  white-space: normal;
  overflow-wrap: anywhere;
}

.app-password-dialog__body {
  display: flex;
  flex-direction: column;
  gap: 20px;
  padding-top: 12px;
  padding-bottom: 8px;
}

.app-password-dialog__actions {
  padding: 8px 24px 20px;
}

.app-password-dialog__secret-panel {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 14px;
}

/* Selected whole at a click: on plain http the browser has no clipboard for
 * the button to use, and this is the only way to get the password out. */
.app-password-dialog__secret {
  font-family: monospace;
  font-size: 1rem;
  line-height: 1.6;
  word-break: break-all;
  user-select: all;
}

.app-password-dialog__once {
  display: flex;
  gap: 10px;
}

.app-password-dialog__once .v-icon {
  flex: none;
}
</style>
