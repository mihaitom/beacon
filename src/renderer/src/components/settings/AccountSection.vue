<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.account') }}</h2>
    <div class="beacon-panel">
      <div class="account-strip">
        <div class="account-badge">
          <v-icon v-if="authStore.isOwnLibrary" icon="mdi-lighthouse-on" color="primary" />
          <NavidromeIcon v-else-if="authStore.serverType === 'subsonic'" />
          <PlexIcon v-else-if="authStore.serverType === 'plex'" />
          <JellyfinIcon v-else />
        </div>
        <div class="account-info">
          <!-- The own library's address beside connect is 127.0.0.1. -->
          <p class="account-info__url">
            {{ authStore.ownLibraryBeside ? $t('settings.ownLibrary.accountServer') : serverUrl }}
          </p>
          <p class="account-info__user text-medium-emphasis">{{ username }}</p>
        </div>
        <!-- The password is the library's: changed there, in the browser. -->
        <v-btn
          v-if="authStore.ownLibraryBeside"
          variant="text"
          rounded="pill"
          size="small"
          @click="changingPassword = true"
        >
          {{ $t('settings.ownLibrary.changePassword') }}
        </v-btn>
        <v-btn variant="text" rounded="pill" color="error" size="small" @click="logout">
          {{ $t('settings.logout') }}
        </v-btn>
      </div>
      <!-- A player of another Beacon's library: what that library keeps for
         - the account is left out here and set there. The link goes to the
         - system browser in the desktop app (main/index.ts). -->
      <div v-if="authStore.libraryElsewhere" class="account-elsewhere">
        <p class="setting__hint account-elsewhere__text">{{ $t('settings.libraryHomeText') }}</p>
        <v-btn
          :href="authStore.serverUrl"
          target="_blank"
          rel="noopener"
          variant="text"
          rounded="pill"
          size="small"
          append-icon="mdi-open-in-new"
        >
          {{ $t('settings.libraryHomeOpen') }}
        </v-btn>
      </div>
    </div>
    <library-password-dialog
      v-if="authStore.ownLibraryBeside"
      v-model="changingPassword"
      ask-current
      :title="$t('settings.ownLibrary.changePassword')"
      :hint="$t('settings.ownLibrary.passwordChangeHint')"
      :save="changeOwnPassword"
      @saved="onPasswordChanged"
    />
  </section>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import NavidromeIcon from '@/components/auth/NavidromeIcon.vue'
import JellyfinIcon from '@/components/auth/JellyfinIcon.vue'
import PlexIcon from '@/components/auth/PlexIcon.vue'
import LibraryPasswordDialog from '@/components/settings/LibraryPasswordDialog.vue'
import { changeOwnPassword } from '@/services/connect/ownLibrary'
/**
 * Who is signed in, and where. The badge echoes
 * ServerLoginView's lit server mark - the same signal that confirmed which
 * server you signed into now confirms who you are on it.
 */
export default {
  name: 'AccountSection',
  components: { NavidromeIcon, PlexIcon, JellyfinIcon, LibraryPasswordDialog },
  data() {
    return {
      serverUrl: '',
      username: '',
      changingPassword: false,
    }
  },
  created() {
    this.serverUrl = this.authStore.serverUrl
    this.username = this.authStore.username
  },
  computed: {
    authStore() {
      return useAuthStore()
    },
  },
  methods: {
    changeOwnPassword,
    onPasswordChanged() {
      this.$emitter.emit('toast', {
        level: 'success',
        title: this.$t('settings.ownLibrary.changePassword'),
        message: this.$t('settings.ownLibrary.passwordChanged'),
      })
    },
    async logout() {
      await this.authStore.logout()
      this.$router.push('/login')
    },
  },
}
</script>

<style scoped>
.account-elsewhere {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 12px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--beacon-hairline);
}

.account-elsewhere__text {
  flex: 1 1 260px;
  margin: 0;
}

/* Echoes ServerLoginView.vue's lit account badge — the same signal that
 * confirmed which server you signed into now confirms who you're signed in
 * as, a deliberate bookend rather than a plain read-only form field. No
 * border or surface of its own any more: the panel around it draws both,
 * and two nested hairlines read as a mistake. */
.account-strip {
  display: flex;
  align-items: center;
  gap: 14px;
}
.account-badge {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: 50%;
  font-size: 22px;
  flex-shrink: 0;
  background: rgba(var(--v-theme-primary), 0.12);
  box-shadow: 0 0 16px rgba(var(--v-theme-primary), 0.2);
}
.account-info {
  flex: 1;
  min-width: 0;
}
.account-info__url {
  font-weight: 600;
  font-size: 0.95rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.account-info__user {
  font-size: 0.8rem;
  margin-top: 2px;
}

/* One row on a phone too, the same shape as on the desktop - only
 * tighter. What gives when there is not enough width is the URL, which
 * already ellipsises (see .account-info__url); it is the one part of this
 * row that can lose its tail and still say what it says. Wrapping instead
 * put the button on a line of its own under the username, where it read
 * as a third line of account text rather than as an action. */
@media (max-width: 600px) {
  .account-strip {
    gap: 10px;
  }

  .account-strip > .v-btn {
    flex-shrink: 0;
  }
}
</style>
