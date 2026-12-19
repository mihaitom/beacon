<template>
  <!-- Docker/web only: the desktop build spawns a one-user connect, so
     - there is nobody to restrict and this must never appear there (see
     - docs/plans/cast-permissions.md). window.api is the same web-build test
     - useIsMobileWeb.ts uses. -->
  <section v-if="visible" class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.castPermissionsTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <p v-if="loadFailed" class="setting__hint">
        {{ $t('settings.castPermissionsLoadFailed') }}
      </p>
      <template v-else>
        <div class="setting">
          <p class="setting__description">{{ $t('settings.castPermissionsHint') }}</p>
          <!-- One control, not two: "who may cast" already says everything
             - the mode/unlisted-default pair said between them. The list
             - only matters for the two middle choices, so it is hidden for
             - "everyone"/"nobody" where it has no effect. -->
          <v-select
            v-model="policy"
            :items="policyItems"
            item-title="title"
            item-value="value"
            :label="$t('settings.castPermissionsPolicy')"
            variant="solo-filled"
            hide-details
          />
          <p class="setting__hint">{{ effectHint }}</p>

          <template v-if="listApplies">
            <v-select
              v-model="accounts"
              :items="suggestedAccounts"
              :label="accountLabel"
              class="cast-permissions__list"
              variant="solo-filled"
              multiple
              chips
              closable-chips
              hide-details
            />
            <!-- Shown whenever the server cannot hand over its full account
               - list (Navidrome), so an account missing from the picker is
               - understood rather than looked for. -->
            <p v-if="!listsUsers" class="setting__hint">
              {{ $t('settings.castPermissionsNoUsers') }}
            </p>
          </template>
        </div>

        <div class="setting">
          <p class="setting__description">{{ $t('settings.castPermissionsOutsideHint') }}</p>
          <v-select
            v-model="outsideMode"
            :items="outsideItems"
            item-title="title"
            item-value="value"
            :label="$t('settings.castPermissionsOutside')"
            variant="solo-filled"
            hide-details
          />
          <v-select
            v-if="outsideMode === 'listed'"
            v-model="outsideAccounts"
            :items="suggestedAccounts"
            :label="$t('settings.castPermissionsOutsideAccounts')"
            class="cast-permissions__list"
            variant="solo-filled"
            multiple
            chips
            closable-chips
            hide-details
          />
        </div>

        <div class="setting">
          <p class="setting__description">{{ $t('settings.castPermissionsNetworksHint') }}</p>
          <!-- Free entry: these are the admin's own networks, there is
             - nothing to offer. The backend checks each one. -->
          <v-combobox
            v-model="homeNetworks"
            :label="$t('settings.castPermissionsNetworks')"
            variant="solo-filled"
            multiple
            chips
            closable-chips
            hide-details
          />
          <p v-if="clientAddress" class="setting__hint">
            {{ addressHint }}
          </p>
          <p v-if="proxyUntrusted" class="setting__hint cast-permissions__warning">
            {{ $t('settings.castPermissionsProxyUntrusted') }}
          </p>
        </div>
      </template>
      <div class="setting__control-row cast-permissions__save">
        <v-spacer />
        <v-btn
          color="primary"
          rounded="pill"
          :loading="saving"
          :disabled="saving || loadFailed"
          @click="save"
        >
          {{ $t('settings.castPermissionsSave') }}
        </v-btn>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import {
  getCastPermissions,
  setCastPermissions,
  type CastPermissionMode,
  type CastPermissionsSaved,
  type OutsideCastMode,
} from '@/services/connect/castPermissions'
import { ConnectApiError } from '@/services/connect/http'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

type CastPolicy = 'everyone' | 'allowlist' | 'blocklist' | 'nobody'

/** The four states the (mode, default_allow) pair can be in, as one
 * choice. Only these four exist, which is why they are offered directly
 * rather than as two switches that mostly repeat each other. */
function toPolicy(mode: CastPermissionMode, defaultAllow: boolean): CastPolicy {
  if (mode === 'blocklist') return defaultAllow ? 'blocklist' : 'nobody'
  return defaultAllow ? 'everyone' : 'allowlist'
}

function fromPolicy(policy: CastPolicy): {
  mode: CastPermissionMode
  default_allow: boolean
} {
  switch (policy) {
    case 'everyone':
      return { mode: 'allowlist', default_allow: true }
    case 'blocklist':
      return { mode: 'blocklist', default_allow: true }
    case 'nobody':
      return { mode: 'blocklist', default_allow: false }
    default:
      return { mode: 'allowlist', default_allow: false }
  }
}

/** The network a 422 from the save names as not being one, if that is
 * why the save failed. */
function invalidNetwork(error: unknown): string | null {
  if (!(error instanceof ConnectApiError)) return null
  const detail = (error.body as { detail?: { error?: string; network?: string } } | null)?.detail
  return detail?.error === 'invalid_network' ? (detail.network ?? null) : null
}

/**
 * The server admin's cast policy: who may cast to speakers at all. See
 * docs/plans/cast-permissions.md. Visible only in the web/Docker build, for a
 * Subsonic/Jellyfin admin (capabilities.ts's castPermissions handles the
 * server/account half; window.api the build half).
 *
 * The picker's accounts come from the backend (see
 * routes/cast_permissions.py): every account that has signed in to this
 * Beacon, plus the server's own list where it offers one (Jellyfin). There
 * is no typing.
 *
 * Below it, what applies from outside the home network, and which networks
 * besides the private ranges count as home. The admin's own address is
 * shown with whether it counts as home, since that is the one thing they
 * can check from here.
 */
export default {
  name: 'CastPermissionsSection',
  components: { SettingScopes },
  data() {
    return {
      accounts: [] as string[],
      policy: 'everyone' as CastPolicy,
      suggestedAccounts: [] as string[],
      listsUsers: false,
      outsideMode: 'same' as OutsideCastMode,
      outsideAccounts: [] as string[],
      homeNetworks: [] as string[],
      clientAddress: '',
      clientIsHome: true,
      proxyUntrusted: false,
      saving: false,
      loadFailed: false,
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ scope: 'everyone' }]
    },
    authStore() {
      return useAuthStore()
    },
    visible(): boolean {
      return !window.api && this.authStore.capabilities.castPermissions
    },
    policyItems(): { value: CastPolicy; title: string }[] {
      return [
        { value: 'everyone', title: this.$t('settings.castPermissionsPolicyEveryone') },
        { value: 'allowlist', title: this.$t('settings.castPermissionsPolicyAllowlist') },
        { value: 'blocklist', title: this.$t('settings.castPermissionsPolicyBlocklist') },
        { value: 'nobody', title: this.$t('settings.castPermissionsPolicyNobody') },
      ]
    },
    outsideItems(): { value: OutsideCastMode; title: string }[] {
      return [
        { value: 'same', title: this.$t('settings.castPermissionsOutsideSame') },
        { value: 'listed', title: this.$t('settings.castPermissionsOutsideListed') },
        { value: 'admins', title: this.$t('settings.castPermissionsOutsideAdmins') },
        { value: 'nobody', title: this.$t('settings.castPermissionsOutsideNobody') },
      ]
    },
    addressHint(): string {
      return this.clientIsHome
        ? this.$t('settings.castPermissionsAddressHome', { address: this.clientAddress })
        : this.$t('settings.castPermissionsAddressOutside', { address: this.clientAddress })
    },
    /** Whether the account list has any effect for the chosen policy — it
     * does not for "everyone" or "nobody". */
    listApplies(): boolean {
      return this.policy === 'allowlist' || this.policy === 'blocklist'
    },
    accountLabel(): string {
      return this.policy === 'allowlist'
        ? this.$t('settings.castPermissionsAccountAllow')
        : this.$t('settings.castPermissionsAccountBlock')
    },
    effectHint(): string {
      if (this.policy === 'everyone') return this.$t('settings.castPermissionsEffectEveryone')
      if (this.policy === 'blocklist') {
        return this.$t('settings.castPermissionsEffectAllExceptListed')
      }
      if (this.policy === 'nobody') return this.$t('settings.castPermissionsEffectNobody')
      return this.accounts.length
        ? this.$t('settings.castPermissionsEffectOnlyListed')
        : this.$t('settings.castPermissionsEffectNobody')
    },
  },
  created() {
    if (this.visible) void this.load()
  },
  methods: {
    apply(stored: CastPermissionsSaved): void {
      this.accounts = [...stored.accounts]
      this.policy = toPolicy(stored.mode, stored.default_allow)
      this.outsideMode = stored.outside_mode
      this.outsideAccounts = [...stored.outside_accounts]
      this.homeNetworks = [...stored.home_networks]
      this.clientAddress = stored.client_address
      this.clientIsHome = stored.client_is_home
      this.proxyUntrusted = stored.proxy_untrusted
    },
    async load(): Promise<void> {
      try {
        const stored = await getCastPermissions()
        this.apply(stored)
        this.suggestedAccounts = [...stored.suggested_accounts]
        this.listsUsers = stored.lists_users
      } catch (error) {
        this.loadFailed = true
        console.error('[settings] Failed to load casting permissions:', error)
      }
    },
    async save(): Promise<void> {
      this.saving = true
      try {
        const saved = await setCastPermissions({
          accounts: this.accounts,
          ...fromPolicy(this.policy),
          outside_mode: this.outsideMode,
          outside_accounts: this.outsideAccounts,
          home_networks: this.homeNetworks,
        })
        this.apply(saved)
        this.$emitter.emit('toast', {
          level: 'success',
          title: this.$t('settings.castPermissionsTitle'),
          message: this.$t('settings.castPermissionsSaved'),
        })
      } catch (error) {
        const network = invalidNetwork(error)
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.castPermissionsTitle'),
          message: network
            ? this.$t('settings.castPermissionsInvalidNetwork', { network })
            : this.$t('settings.castPermissionsSaveFailed'),
        })
        console.error('[settings] Failed to save casting permissions:', error)
      } finally {
        this.saving = false
      }
    },
  },
}
</script>

<style scoped>
.cast-permissions__list {
  margin-top: 12px;
}

.cast-permissions__warning {
  color: rgb(var(--v-theme-warning));
}

.cast-permissions__save {
  margin-top: 18px;
}
</style>
