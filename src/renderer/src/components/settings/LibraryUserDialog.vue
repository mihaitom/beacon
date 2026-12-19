<template>
  <v-dialog
    :model-value="modelValue"
    max-width="420"
    :persistent="busy"
    @update:model-value="close"
    @after-leave="reset"
  >
    <v-card class="library-user-dialog">
      <v-card-title class="library-user-dialog__title">
        {{
          user
            ? $t('settings.ownLibrary.userEditOf', { name: user.username })
            : $t('settings.ownLibrary.usersAdd')
        }}
      </v-card-title>
      <v-card-text class="library-user-dialog__body">
        <v-text-field
          v-if="!user"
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
          v-if="!user"
          v-model="password"
          type="password"
          autocomplete="new-password"
          :label="$t('settings.ownLibrary.password')"
          variant="solo-filled"
          hide-details
          @keyup.enter="save"
        />
        <div class="beacon-panel beacon-panel--flush">
          <label v-if="!user" class="library-user-dialog__row">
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
          <label class="library-user-dialog__row">
            <span class="library-user-dialog__row-text">
              <span class="text-body-medium">{{ $t('settings.ownLibrary.downloads') }}</span>
              <span class="text-body-small text-medium-emphasis">
                {{ $t('settings.ownLibrary.downloadsHint') }}
              </span>
            </span>
            <v-switch
              v-model="download"
              color="primary"
              density="compact"
              hide-details
              class="library-user-dialog__switch"
            />
          </label>
        </div>
        <div v-if="libraries.length">
          <div v-if="!user" class="eyebrow-label library-user-dialog__label">
            {{ $t('settings.ownLibrary.userLibraries') }}
          </div>
          <div class="beacon-panel beacon-panel--flush">
            <label
              v-for="library in libraries"
              :key="library.id"
              class="library-user-dialog__row library-user-dialog__row--check"
            >
              <span class="text-body-medium library-user-dialog__name">{{ library.name }}</span>
              <v-checkbox-btn
                v-model="seeing"
                :value="library.id"
                color="primary"
                @update:model-value="picked = true"
              />
            </label>
          </div>
        </div>
        <p v-if="error" class="library-user-dialog__error text-body-medium">{{ error }}</p>
      </v-card-text>
      <v-card-actions class="library-user-dialog__actions">
        <v-spacer />
        <v-btn variant="text" :disabled="busy" @click="close(false)">
          {{ $t('common.cancel') }}
        </v-btn>
        <v-btn color="primary" :loading="busy" :disabled="!canSave" @click="save">
          {{ user ? $t('common.save') : $t('settings.ownLibrary.create') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { PropType } from 'vue'
import {
  createUser,
  ownLibraryErrorKey,
  updateUser,
  type LibraryUser,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'

/** A new account for Beacon's own library, or what an existing one sees
 * and may do (LibraryUsersSection.vue); the libraries' own dialog has the
 * choice of libraries the other way round. Administrator and password
 * stay in the account's menu, where the last administrator is guarded. */
export default {
  name: 'LibraryUserDialog',
  props: {
    modelValue: { type: Boolean, required: true },
    /** The account whose libraries to change; null for a new one. */
    user: { type: Object as PropType<LibraryUser | null>, default: null },
    libraries: { type: Array as PropType<OwnLibrary[]>, default: () => [] },
  },
  emits: {
    'update:modelValue': (open: boolean) => typeof open === 'boolean',
    created: (user: LibraryUser) => !!user,
    saved: (user: LibraryUser) => !!user,
    /** A library ticked here is gone: the list wants loading again. */
    stale: () => true,
  },
  data() {
    return {
      username: '',
      password: '',
      admin: false,
      download: true,
      seeing: [] as number[],
      /** Ticked or unticked by hand since opening. */
      picked: false,
      busy: false,
      usernameError: '',
      error: '',
    }
  },
  computed: {
    canSave(): boolean {
      if (this.busy) return false
      return !!this.user || (!!this.username.trim() && !!this.password)
    },
  },
  watch: {
    modelValue: {
      handler(open: boolean) {
        if (!open) return
        this.picked = false
        this.seeing = this.startingChoice()
        this.download = this.user?.download ?? true
      },
      immediate: true,
    },
    /** The list may arrive after the dialog opened, or change while it is
     * open: an untouched choice starts over, a picked one loses only what
     * is gone. */
    libraries() {
      if (!this.modelValue) return
      if (!this.picked) {
        this.seeing = this.startingChoice()
        return
      }
      const known = new Set(this.libraries.map((l) => l.id))
      this.seeing = this.seeing.filter((id) => known.has(id))
    },
  },
  methods: {
    /** A new account sees every library unless the admin says otherwise,
     * as a new library is seen by every account. */
    startingChoice(): number[] {
      return this.user ? [...this.user.libraries] : this.libraries.map((l) => l.id)
    },
    /** A save under way is not left behind: closing would say nothing
     * happened while the library still makes the change. */
    close(open: boolean) {
      if (this.busy && !open) return
      this.$emit('update:modelValue', open)
    },
    reset() {
      this.username = ''
      this.password = ''
      this.admin = false
      this.usernameError = ''
      this.error = ''
    },
    async save() {
      if (!this.canSave) return
      this.busy = true
      this.usernameError = ''
      this.error = ''
      try {
        if (this.user) {
          this.$emit(
            'saved',
            await updateUser(this.user.id, { libraries: this.seeing, download: this.download }),
          )
        } else {
          const user = await createUser({
            username: this.username.trim(),
            password: this.password,
            admin: this.admin,
            libraries: this.seeing,
            download: this.download,
          })
          this.$emit('created', user)
        }
        this.$emit('update:modelValue', false)
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        if (key === 'unknown_library') {
          this.error = this.$t('settings.ownLibrary.libraryGone')
          this.$emit('stale')
        } else if (!this.user && key === 'user_exists') {
          this.usernameError = this.$t('settings.ownLibrary.userExists')
        } else if (!this.user && key === 'bad_request') {
          this.usernameError = this.$t('settings.ownLibrary.usernameInvalid')
        } else {
          this.error = this.$t('settings.ownLibrary.failed')
          console.error('[settings] Saving an account failed:', error)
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

.library-user-dialog__label {
  margin-bottom: 6px;
}

.library-user-dialog__row--check {
  padding-right: 8px;
}

.library-user-dialog__row + .library-user-dialog__row {
  border-top: 1px solid var(--beacon-hairline);
}

.library-user-dialog__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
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
