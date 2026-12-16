<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.ownLibrary.usersTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel beacon-panel--flush library-users">
      <div class="library-users__head">
        <span class="library-users__badge" aria-hidden="true">
          <v-icon icon="mdi-account-multiple-outline" size="22" />
        </span>
        <p class="setting__description library-users__intro">
          {{ $t('settings.ownLibrary.usersWhat') }}
        </p>
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-account-plus-outline"
          class="library-users__add"
          @click="adding = true"
        >
          {{ $t('settings.ownLibrary.usersAdd') }}
        </v-btn>
      </div>

      <ul v-if="users.length" class="library-users__list">
        <li v-for="user in users" :key="user.id" class="library-users__row">
          <span class="library-users__art">
            <v-icon :icon="user.admin ? 'mdi-shield-account-outline' : 'mdi-account-outline'" />
          </span>
          <div class="library-users__text">
            <span class="library-users__name">{{ user.username }}</span>
            <span class="setting__hint setting__hint--inline">{{ detailsOf(user) }}</span>
          </div>
          <v-menu location="bottom end">
            <template #activator="{ props: menu }">
              <v-btn
                v-bind="menu"
                icon="mdi-dots-vertical"
                variant="text"
                :disabled="busy"
                :aria-label="$t('settings.ownLibrary.userActions', { name: user.username })"
              />
            </template>
            <v-list density="compact">
              <v-list-item
                prepend-icon="mdi-account-edit-outline"
                :title="$t('settings.ownLibrary.userEdit')"
                @click="openEdit(user)"
              />
              <v-list-item
                prepend-icon="mdi-form-textbox-password"
                :title="$t('settings.ownLibrary.setPassword')"
                @click="settingPasswordOf = user"
              />
              <v-list-item
                :prepend-icon="user.admin ? 'mdi-shield-off-outline' : 'mdi-shield-account-outline'"
                :title="
                  $t(
                    user.admin
                      ? 'settings.ownLibrary.removeAdmin'
                      : 'settings.ownLibrary.makeAdmin',
                  )
                "
                :disabled="user.admin && onlyAdmin"
                @click="toggleAdmin(user)"
              />
              <!-- One's own account is not deleted from inside its own
                 - sign-in; the library refuses it too. -->
              <v-list-item
                v-if="!isSelf(user)"
                prepend-icon="mdi-delete-outline"
                base-color="error"
                :title="$t('settings.ownLibrary.deleteUser')"
                @click="deleting = user"
              />
            </v-list>
          </v-menu>
        </li>
      </ul>
    </div>

    <library-user-dialog
      v-model="adding"
      :libraries="libraries"
      @created="onCreated"
      @stale="load"
    />
    <!-- Its own instance, and the account kept after closing, so the title
       - does not turn into the new account's while it fades out. -->
    <library-user-dialog
      v-model="editingOpen"
      :user="editing"
      :libraries="libraries"
      @saved="onChanged"
      @stale="load"
    />
    <library-password-dialog
      :model-value="!!settingPasswordOf"
      :title="$t('settings.ownLibrary.setPasswordFor', { name: settingPasswordOf?.username ?? '' })"
      :hint="$t('settings.ownLibrary.setPasswordHint')"
      :save="setPassword"
      @update:model-value="settingPasswordOf = $event ? settingPasswordOf : null"
    />
    <v-dialog :model-value="!!deleting" max-width="420" @update:model-value="deleting = null">
      <v-card class="library-users__confirm">
        <v-card-title class="library-users__confirm-title">
          {{ $t('settings.ownLibrary.deleteTitle', { name: deleting?.username ?? '' }) }}
        </v-card-title>
        <v-card-text>{{ $t('settings.ownLibrary.deleteText') }}</v-card-text>
        <v-card-actions class="library-users__confirm-actions">
          <v-spacer />
          <v-btn variant="text" @click="deleting = null">{{ $t('common.cancel') }}</v-btn>
          <v-btn variant="text" color="error" :loading="busy" @click="confirmDelete">
            {{ $t('settings.ownLibrary.deleteUser') }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </section>
</template>

<script lang="ts">
import LibraryPasswordDialog from '@/components/settings/LibraryPasswordDialog.vue'
import LibraryUserDialog from '@/components/settings/LibraryUserDialog.vue'
import {
  deleteUser,
  listLibraries,
  listUsers,
  ownLibraryErrorKey,
  updateUser,
  type LibraryUser,
  type OwnLibrary,
} from '@/services/connect/ownLibrary'
import { useAuthStore } from '@/stores/auth'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * Who may sign in to Beacon's own library, for its administrators: made,
 * shown libraries, given a new password when someone forgot theirs, made
 * an administrator or not, deleted. Renaming is left out on purpose: Beacon keeps settings,
 * history and paired devices by user name, and would lose them.
 */
export default {
  name: 'LibraryUsersSection',
  components: { SettingScopes, LibraryPasswordDialog, LibraryUserDialog },
  data() {
    return {
      users: [] as LibraryUser[],
      libraries: [] as OwnLibrary[],
      adding: false,
      editingOpen: false,
      editing: null as LibraryUser | null,
      busy: false,
      settingPasswordOf: null as LibraryUser | null,
      deleting: null as LibraryUser | null,
      /** Only the newest load is shown: the libraries section's changes
       * start one while another may still be under way. */
      loadSeq: 0,
    }
  },
  created() {
    void this.load()
    this.$emitter.on('ownLibraryAccessChanged', this.onAccessChanged)
  },
  beforeUnmount() {
    this.$emitter.off('ownLibraryAccessChanged', this.onAccessChanged)
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ scope: 'everyone' }]
    },
    /** The library keeps at least one administrator; it refuses the
     * change too (last_admin). */
    onlyAdmin(): boolean {
      return this.users.filter((u) => u.admin).length < 2
    },
  },
  methods: {
    async load() {
      const seq = ++this.loadSeq
      try {
        const [users, libraries] = await Promise.all([listUsers(), listLibraries()])
        if (seq !== this.loadSeq) return
        this.users = users
        this.libraries = libraries
      } catch (error) {
        console.error('[settings] Failed to list the accounts:', error)
      }
    },
    /** Libraries made, renamed or reassigned under Settings' Library tab. */
    onAccessChanged(from: 'users' | 'libraries') {
      if (from !== 'users') void this.load()
    },
    isSelf(user: LibraryUser): boolean {
      return user.username.toLowerCase() === useAuthStore().username.toLowerCase()
    },
    roleOf(user: LibraryUser): string {
      const role = this.$t(
        user.admin ? 'settings.ownLibrary.roleAdmin' : 'settings.ownLibrary.roleMember',
      )
      return this.isSelf(user) ? `${role} · ${this.$t('settings.ownLibrary.you')}` : role
    },
    seenOf(user: LibraryUser): string {
      const seen = this.libraries.filter((l) => user.libraries.includes(l.id))
      if (!seen.length) return this.$t('settings.ownLibrary.seesNone')
      if (seen.length === this.libraries.length && seen.length > 1) {
        return this.$t('settings.ownLibrary.seesAll')
      }
      return seen.map((l) => l.name).join(', ')
    },
    detailsOf(user: LibraryUser): string {
      const parts = [this.roleOf(user)]
      if (this.libraries.length) parts.push(this.seenOf(user))
      if (!user.download) parts.push(this.$t('settings.ownLibrary.noDownloads'))
      return parts.join(' · ')
    },
    openEdit(user: LibraryUser) {
      this.editing = user
      this.editingOpen = true
    },
    onCreated(user: LibraryUser) {
      this.users = [...this.users, user].sort((a, b) => a.username.localeCompare(b.username))
      this.$emitter.emit('ownLibraryAccessChanged', 'users')
    },
    onChanged(changed: LibraryUser) {
      this.users = this.users.map((other) => (other.id === changed.id ? changed : other))
      this.$emitter.emit('ownLibraryAccessChanged', 'users')
    },
    setPassword(_current: string, password: string): Promise<unknown> {
      return updateUser(this.settingPasswordOf!.id, { password })
    },
    async toggleAdmin(user: LibraryUser) {
      await this.run(async () => {
        const changed = await updateUser(user.id, { admin: !user.admin })
        this.users = this.users.map((other) => (other.id === changed.id ? changed : other))
        // Stepping down oneself takes this section away at the next look.
        if (this.isSelf(user)) useAuthStore().isAdmin = changed.admin
      })
    },
    async confirmDelete() {
      const user = this.deleting
      if (!user) return
      await this.run(async () => {
        await deleteUser(user.id)
        this.users = this.users.filter((other) => other.id !== user.id)
        this.$emitter.emit('ownLibraryAccessChanged', 'users')
      })
      this.deleting = null
    },
    async run(action: () => Promise<void>) {
      this.busy = true
      try {
        await action()
      } catch (error) {
        const key = ownLibraryErrorKey(error)
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.usersTitle'),
          message: this.$t(
            key === 'last_admin' ? 'settings.ownLibrary.lastAdmin' : 'settings.ownLibrary.failed',
          ),
        })
        if (key !== 'last_admin') console.error('[settings] Changing an account failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The shape of the list sections on the Connections tab (DeviceKeysSection,
 * AppPasswordsSection), with a menu in place of a button: an account has
 * three things to do to it, and three pills would leave a phone no room
 * for the name. */
.library-users {
  container-type: inline-size;
}

.library-users__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.library-users__badge,
.library-users__art {
  flex: none;
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 12px;
  border: 1px solid var(--beacon-hairline);
  background: rgba(var(--v-theme-on-surface), 0.04);
  color: rgba(var(--v-theme-on-surface), 0.85);
}

.library-users__badge {
  color: rgb(var(--v-theme-primary));
}

.library-users__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.library-users__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.library-users__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.library-users__row + .library-users__row {
  border-top: 1px solid var(--beacon-hairline);
}

.library-users__text {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.library-users__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.library-users__confirm.v-card {
  border-radius: 16px;
}

.library-users__confirm-title {
  padding-top: 20px;
  white-space: normal;
  overflow-wrap: anywhere;
}

.library-users__confirm-actions {
  padding: 8px 24px 20px;
}

@container (max-width: 480px) {
  .library-users__add {
    width: 100%;
  }
}
</style>
