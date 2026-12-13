<template>
  <v-dialog
    :model-value="modelValue"
    max-width="420"
    @update:model-value="$emit('update:modelValue', $event)"
    @after-leave="reset"
  >
    <v-card class="library-user-dialog">
      <v-card-title class="library-user-dialog__title">
        {{ $t('settings.ownLibrary.usersAdd') }}
      </v-card-title>
      <v-card-text class="library-user-dialog__body">
        <v-text-field
          v-model="username"
          autocomplete="off"
          :label="$t('settings.ownLibrary.username')"
          variant="solo-filled"
          maxlength="64"
          hide-details="auto"
          :error-messages="usernameError"
          autofocus
        />
        <v-text-field
          v-model="password"
          type="password"
          autocomplete="new-password"
          :label="$t('settings.ownLibrary.password')"
          variant="solo-filled"
          hide-details
          @keyup.enter="create"
        />
        <div class="beacon-panel beacon-panel--flush">
          <label class="library-user-dialog__row">
            <span class="library-user-dialog__row-text">
              <span class="text-body-medium">{{ $t('settings.ownLibrary.roleAdmin') }}</span>
              <span class="text-body-small text-medium-emphasis">
                {{ $t('settings.ownLibrary.adminHint') }}
              </span>
            </span>
            <v-switch
              v-model="admin"
              color="primary"
              density="compact"
              hide-details
              class="library-user-dialog__switch"
            />
          </label>
        </div>
        <p v-if="error" class="library-user-dialog__error text-body-medium">{{ error }}</p>
      </v-card-text>
      <v-card-actions class="library-user-dialog__actions">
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
import { createUser, ownLibraryErrorKey } from '@/services/connect/ownLibrary'

/** A new account for Beacon's own library (LibraryUsersSection.vue). */
export default {
  name: 'LibraryUserDialog',
  props: {
    modelValue: { type: Boolean, required: true },
  },
  emits: ['update:modelValue', 'created'],
  data() {
    return {
      username: '',
      password: '',
      admin: false,
      busy: false,
      usernameError: '',
      error: '',
    }
  },
  computed: {
    canCreate(): boolean {
      return !this.busy && !!this.username.trim() && !!this.password
    },
  },
  methods: {
    reset() {
      this.username = ''
      this.password = ''
      this.admin = false
      this.usernameError = ''
      this.error = ''
    },
    async create() {
      if (!this.canCreate) return
      this.busy = true
      this.usernameError = ''
      this.error = ''
      try {
        const user = await createUser({
          username: this.username.trim(),
          password: this.password,
          admin: this.admin,
        })
        this.$emit('created', user)
        this.$emit('update:modelValue', false)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        if (key === 'user_exists') {
          this.usernameError = this.$t('settings.ownLibrary.userExists')
        } else if (key === 'bad_request') {
          this.usernameError = this.$t('settings.ownLibrary.usernameInvalid')
        } else {
          this.error = this.$t('settings.ownLibrary.failed')
          console.error('[settings] Creating an account failed:', error)
        }
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.library-user-dialog.v-card {
  border-radius: 16px;
}

.library-user-dialog__title {
  padding-top: 20px;
}

.library-user-dialog__body {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-top: 12px;
  padding-bottom: 8px;
}

/* A dialog's switch row, as in DeviceKeyDialog: words on the left, the
 * switch on the right, the whole row clickable. */
.library-user-dialog__row {
  display: flex;
  align-items: center;
  gap: 16px;
  min-height: 44px;
  padding: 2px 14px 2px 16px;
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.library-user-dialog__row:hover {
  background: var(--beacon-hover);
}

.library-user-dialog__row-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  padding-block: 6px;
}

.library-user-dialog__switch.v-input {
  flex: none;
}

.library-user-dialog__error {
  color: rgb(var(--v-theme-error));
}

.library-user-dialog__actions {
  padding: 8px 24px 20px;
}
</style>
