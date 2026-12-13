<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.ownLibrary.passwordsTitle') }}</h2>
    <div class="beacon-panel beacon-panel--flush app-passwords">
      <div class="app-passwords__head">
        <span class="app-passwords__badge" aria-hidden="true">
          <v-icon icon="mdi-form-textbox-password" size="22" />
        </span>
        <p class="setting__description app-passwords__intro">
          {{ $t('settings.ownLibrary.passwordsWhat') }}
        </p>
        <v-btn
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-plus"
          class="app-passwords__add"
          @click="adding = true"
        >
          {{ $t('settings.ownLibrary.passwordsAdd') }}
        </v-btn>
      </div>

      <ul v-if="passwords.length" class="app-passwords__list">
        <li v-for="entry in passwords" :key="entry.id" class="app-passwords__row">
          <span
            class="app-passwords__art"
            :class="{ 'app-passwords__art--current': entry.current }"
          >
            <v-icon
              :icon="entry.kind === 'sign_in' ? 'mdi-monitor-cellphone' : 'mdi-application-outline'"
              size="22"
            />
          </span>
          <div class="app-passwords__text">
            <span class="app-passwords__name">{{ entry.name }}</span>
            <span class="setting__hint setting__hint--inline">{{ statusOf(entry) }}</span>
          </div>
          <!-- This sign-in's own is ended by logging out, which also
             - clears what this device keeps. -->
          <v-btn
            v-if="!entry.current"
            variant="tonal"
            rounded="pill"
            prepend-icon="mdi-key-remove"
            :disabled="busy"
            class="app-passwords__revoke"
            @click="revoke(entry)"
          >
            {{ $t('settings.ownLibrary.revoke') }}
          </v-btn>
        </li>
      </ul>
    </div>
    <app-password-dialog v-model="adding" @created="onCreated" />
  </section>
</template>

<script lang="ts">
import AppPasswordDialog from '@/components/settings/AppPasswordDialog.vue'
import { timeAgo } from '@/services/relativeTime'
import {
  listAppPasswords,
  revokeAppPassword,
  type AppPassword,
} from '@/services/connect/ownLibrary'

/**
 * Beacon's own library takes the account password only to sign in to
 * Beacon. Each sign-in gets a password of its own, and so does every other
 * app, made here: listed together, so a lost phone or a forgotten browser
 * can be cut off without changing the account password.
 */
export default {
  name: 'AppPasswordsSection',
  components: { AppPasswordDialog },
  data() {
    return {
      passwords: [] as AppPassword[],
      adding: false,
      busy: false,
    }
  },
  created() {
    void this.load()
  },
  methods: {
    async load() {
      try {
        this.passwords = await listAppPasswords()
      } catch (error) {
        console.error('[settings] Failed to list the app passwords:', error)
      }
    },
    statusOf(entry: AppPassword): string {
      const kind = this.$t(
        entry.kind === 'sign_in' ? 'settings.ownLibrary.kindSignIn' : 'settings.ownLibrary.kindApp',
      )
      if (entry.current) return `${kind} · ${this.$t('settings.ownLibrary.current')}`
      if (!entry.lastUsed) return `${kind} · ${this.$t('settings.ownLibrary.neverUsed')}`
      const ago = timeAgo(Date.parse(entry.lastUsed), Date.now(), this.$i18n.locale)
      return `${kind} · ${this.$t('settings.ownLibrary.lastUsed', { ago })}`
    },
    onCreated(entry: AppPassword) {
      this.passwords = [entry, ...this.passwords]
    },
    async revoke(entry: AppPassword) {
      this.busy = true
      try {
        await revokeAppPassword(entry.id)
        this.passwords = this.passwords.filter((other) => other.id !== entry.id)
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.passwordsTitle'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Revoking an app password failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The shape of DeviceKeysSection, the section beside it on the tab: both
 * list what may reach this server, so they read as one family. */
.app-passwords {
  container-type: inline-size;
}

.app-passwords__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.app-passwords__badge,
.app-passwords__art {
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

.app-passwords__badge {
  color: rgb(var(--v-theme-primary));
}

.app-passwords__art--current {
  border-color: rgba(var(--v-theme-success), 0.45);
  box-shadow: 0 0 18px rgba(var(--v-theme-success), 0.18);
}

.app-passwords__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.app-passwords__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.app-passwords__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.app-passwords__row + .app-passwords__row {
  border-top: 1px solid var(--beacon-hairline);
}

.app-passwords__text {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.app-passwords__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

/* A phone: the button would leave the name a few letters. */
@container (max-width: 480px) {
  .app-passwords__add {
    width: 100%;
  }

  .app-passwords__row {
    grid-template-columns: 48px minmax(0, 1fr);
  }

  .app-passwords__revoke {
    grid-column: 1 / -1;
    justify-self: end;
  }
}
</style>
