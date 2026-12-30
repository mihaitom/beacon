<template>
  <!-- Docker/web only, like the casting permissions: the desktop app belongs
     - to one person. Gone with SERVER_LOCK, which has decided already. -->
  <section v-if="servers" class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.loginServers.title') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel beacon-panel--flush login-servers">
      <div class="login-servers__head">
        <p class="setting__description login-servers__intro">
          {{ $t('settings.loginServers.what') }}
        </p>
        <v-btn
          variant="text"
          rounded="pill"
          prepend-icon="mdi-help-circle-outline"
          @click="$emitter.emit('openHelp', 'faq/signing-in')"
        >
          {{ $t('settings.audiomuseHelp') }}
        </v-btn>
      </div>

      <ul v-if="servers.asked.length || servers.allowed.length" class="login-servers__list">
        <li v-for="server in servers.asked" :key="keyOf(server)" class="login-servers__row">
          <span class="login-servers__icon login-servers__icon--asked">
            <component :is="iconOf(server)" />
          </span>
          <div class="login-servers__text">
            <span class="login-servers__name">{{ server.address }}</span>
            <span class="setting__hint setting__hint--inline">
              {{ $t('settings.loginServers.asked', { date: dateOf(server.at) }) }}
            </span>
          </div>
          <v-btn
            variant="tonal"
            rounded="pill"
            size="small"
            class="login-servers__allow"
            @click="ask('allow', server)"
          >
            {{ $t('settings.loginServers.allow') }}
          </v-btn>
          <v-btn
            icon="mdi-close"
            variant="text"
            size="small"
            :disabled="busy"
            :aria-label="$t('settings.loginServers.dismiss', { address: server.address })"
            @click="change(() => removeLoginServer(server))"
          />
        </li>
        <li v-for="server in servers.allowed" :key="keyOf(server)" class="login-servers__row">
          <span class="login-servers__icon">
            <component :is="iconOf(server)" />
          </span>
          <div class="login-servers__text">
            <span class="login-servers__name">{{ server.address }}</span>
            <span v-if="server.mine" class="setting__hint setting__hint--inline">
              {{ $t('settings.loginServers.mine') }}
            </span>
          </div>
          <v-btn
            v-if="!server.mine"
            icon="mdi-delete-outline"
            variant="text"
            size="small"
            :aria-label="$t('settings.loginServers.removeLabel', { address: server.address })"
            @click="ask('remove', server)"
          />
        </li>
      </ul>
    </div>

    <!-- The server is kept after closing, so the text does not change while
       - it fades out. -->
    <v-dialog v-model="asking" max-width="440">
      <v-card>
        <v-card-title>{{ $t(`settings.loginServers.${action}Title`) }}</v-card-title>
        <v-card-text>
          {{ $t(`settings.loginServers.${action}Text`, { address: chosen?.address ?? '' }) }}
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="asking = false">{{ $t('common.cancel') }}</v-btn>
          <v-btn
            :color="action === 'remove' ? 'error' : 'primary'"
            :loading="busy"
            @click="confirm"
          >
            {{ $t(`settings.loginServers.${action}`) }}
          </v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </section>
</template>

<script lang="ts">
import type { Component } from 'vue'
import { serverIcon } from '@/components/auth/serverIcon'
import { ConnectApiError } from '@/services/connect/http'
import {
  allowLoginServer,
  getLoginServers,
  removeLoginServer,
  type LoginServer,
  type LoginServers,
} from '@/services/connect/loginServers'
import { useAuthStore } from '@/stores/auth'
import { pollingAllowed } from '@/services/connect/pollGate'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/** Somebody may be trying to sign in while the list is open. */
const REFRESH_MS = 10_000

/** At which media servers people may sign in to this Beacon, for its
 * administrators. A server gets on the list by somebody trying it: there is
 * no typing, and so no address with a mistake in it. */
export default {
  name: 'LoginServersSection',
  components: { SettingScopes },
  data() {
    return {
      servers: null as LoginServers | null,
      action: 'allow' as 'allow' | 'remove',
      chosen: null as LoginServer | null,
      asking: false,
      busy: false,
      refreshTimer: undefined as ReturnType<typeof setInterval> | undefined,
      /** Bumped by every change, so a list asked for before it is dropped. */
      listVersion: 0,
    }
  },
  computed: {
    isAdmin(): boolean {
      return !window.api && useAuthStore().isAdmin === true
    },
    scopeItems(): ScopeItem[] {
      return [{ scope: 'everyone' }]
    },
  },
  watch: {
    // The role can arrive after the settings are open.
    isAdmin: {
      immediate: true,
      handler(isAdmin: boolean) {
        if (isAdmin) void this.load()
        else this.servers = null
      },
    },
  },
  created() {
    this.refreshTimer = setInterval(() => {
      // Without a list there is none to have here, see load().
      if (this.servers && !this.busy && pollingAllowed()) void this.load()
    }, REFRESH_MS)
  },
  beforeUnmount() {
    clearInterval(this.refreshTimer)
  },
  methods: {
    removeLoginServer,
    keyOf(server: LoginServer): string {
      return `${server.server_type} ${server.server_url}`
    },
    iconOf(server: LoginServer): Component {
      return serverIcon(server.server_type)
    },
    dateOf(at: number): string {
      return new Date(at * 1000).toLocaleDateString(this.$i18n.locale)
    },
    async load() {
      const version = this.listVersion
      try {
        const servers = await getLoginServers()
        if (version === this.listVersion && this.isAdmin) this.servers = servers
      } catch (error) {
        const notHere = error instanceof ConnectApiError && error.status === 404
        if (!notHere) console.error('[settings] Failed to load the sign-in servers:', error)
      }
    },
    ask(action: 'allow' | 'remove', server: LoginServer) {
      this.action = action
      this.chosen = server
      this.asking = true
    },
    async confirm() {
      const { action, chosen } = this
      if (!chosen) return
      await this.change(() =>
        action === 'allow' ? allowLoginServer(chosen) : removeLoginServer(chosen),
      )
      this.asking = false
    },
    async change(run: () => Promise<LoginServers>) {
      this.busy = true
      this.listVersion++
      try {
        this.servers = await run()
      } catch (error) {
        console.error('[settings] Failed to change the sign-in servers:', error)
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.loginServers.title'),
          message: this.$t('settings.loginServers.failed'),
        })
        await this.load()
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
/* The list of LinkedServersSection, whose servers these are not. */
.login-servers {
  container-type: inline-size;
}

.login-servers__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

.login-servers__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.login-servers__list {
  margin: 0;
  padding: 0;
  list-style: none;
}

.login-servers__row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 12px 12px 12px 20px;
  border-top: 1px solid var(--beacon-hairline);
}

.login-servers__icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
  border-radius: 50%;
  font-size: 22px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.login-servers__icon--asked {
  opacity: 0.6;
}

.login-servers__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

/* Whole, not cut off: a stranger chose it, and the end is where one address
 * differs from another. */
.login-servers__name {
  font-weight: 600;
  overflow-wrap: anywhere;
}

@container (max-width: 480px) {
  .login-servers__row {
    flex-wrap: wrap;
  }

  /* All but the icon, the close button and the gaps. */
  .login-servers__text {
    flex-basis: calc(100% - 110px);
  }

  .login-servers__allow {
    order: 1;
    margin-left: 54px;
  }
}
</style>
