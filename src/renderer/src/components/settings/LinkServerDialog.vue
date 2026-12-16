<template>
  <v-dialog v-model="visible" max-width="480" scrollable @after-leave="stopWaiting">
    <v-card class="link-server beacon-dialog">
      <v-card-title class="link-server__title">
        <span v-if="replaces" class="link-server__logo"><component :is="logo" /></span>
        <span class="link-server__heading">{{
          replaces
            ? $t(again ? 'settings.linkSignInTitle' : 'settings.linkSignInFirstTitle', {
                name: replaces.name,
              })
            : $t('settings.linkAddTitle')
        }}</span>
        <v-btn
          icon="mdi-help-circle-outline"
          variant="text"
          density="comfortable"
          :title="$t('settings.serverLinkDocs')"
          @click="$emitter.emit('openHelp', 'guides/several-servers')"
        />
      </v-card-title>
      <v-card-text>
        <v-form class="link-server__form" @submit.prevent="submit">
          <server-type-tiles
            v-if="!replaces"
            :model-value="serverType"
            @update:model-value="setType"
          />

          <template v-if="serverType === 'plex'">
            <p v-if="!waiting && !plexServers.length" class="text-body-medium text-medium-emphasis">
              {{ $t('auth.plexHint') }}
            </p>
            <template v-if="waiting">
              <p class="text-body-medium text-medium-emphasis">{{ $t('auth.plexWaitingHint') }}</p>
              <v-progress-linear indeterminate color="primary" height="4" rounded />
            </template>
            <template v-if="plexServers.length">
              <p class="text-body-medium text-medium-emphasis">{{ $t('auth.plexChooseServer') }}</p>
              <div class="beacon-panel beacon-panel--flush">
                <button
                  v-for="server in plexServers"
                  :key="server.machine_identifier"
                  type="button"
                  class="link-server__plex"
                  :disabled="busy"
                  @click="linkPlex(server)"
                >
                  <v-icon icon="mdi-server" size="20" class="link-server__plex-icon" />
                  <span class="link-server__plex-name">{{ server.name }}</span>
                  <v-icon icon="mdi-chevron-right" size="20" class="link-server__plex-icon" />
                </button>
              </div>
            </template>
          </template>
          <template v-else>
            <v-text-field
              v-model="url"
              :label="urlLabel"
              :placeholder="urlPlaceholder"
              variant="solo-filled"
              hide-details
              autocapitalize="off"
              autocorrect="off"
              spellcheck="false"
              autocomplete="off"
              inputmode="url"
            />
            <segmented-control
              v-if="serverType === 'jellyfin'"
              :model-value="quickConnect ? 'quickconnect' : 'password'"
              :options="modeOptions"
              :label="$t('auth.password')"
              @update:model-value="setMode"
            />
            <template v-if="!quickConnect">
              <v-text-field
                v-model="username"
                :label="$t('auth.username')"
                variant="solo-filled"
                hide-details
                autocapitalize="off"
                autocorrect="off"
                spellcheck="false"
                autocomplete="off"
              />
              <v-text-field
                v-model="password"
                :label="$t('auth.password')"
                :type="showPassword ? 'text' : 'password'"
                :append-inner-icon="showPassword ? 'mdi-eye-off' : 'mdi-eye'"
                variant="solo-filled"
                hide-details
                autocomplete="new-password"
                @click:append-inner="showPassword = !showPassword"
              />
            </template>
            <p v-else-if="!code" class="text-body-medium text-medium-emphasis">
              {{ $t('auth.quickConnectHint') }}
            </p>
            <template v-else>
              <quick-connect-code :code="code" />
              <v-progress-linear indeterminate color="primary" height="4" rounded />
            </template>

            <!-- A Beacon is signed in to as on the login page: by its address. -->
            <div v-if="serverType !== 'beacon'">
              <v-btn
                variant="text"
                size="small"
                :append-icon="advancedOpen ? 'mdi-chevron-up' : 'mdi-chevron-down'"
                :aria-expanded="advancedOpen"
                @click="advancedOpen = !advancedOpen"
              >
                {{ $t('auth.advanced') }}
              </v-btn>
              <v-expand-transition>
                <div v-show="advancedOpen" class="link-server__advanced">
                  <p v-if="replaces?.has_access" class="text-body-small text-medium-emphasis">
                    {{ $t(again ? 'settings.linkAccessKept' : 'settings.linkAccessNeeded') }}
                  </p>
                  <connection-options
                    v-model:open="openOption"
                    v-model:kind="accessKind"
                    v-model:fields="accessFields"
                    v-model:files="certificateFiles"
                    v-model:certificate-password="certificatePassword"
                    :options="connectionOptions"
                  />
                </div>
              </v-expand-transition>
            </div>
          </template>

          <p class="text-body-small text-medium-emphasis">{{ $t('settings.linkStored') }}</p>
          <!-- Enter submits only a form that has a submit button of its own. -->
          <button type="submit" hidden />
        </v-form>
      </v-card-text>
      <!-- Outside of what scrolls: with Advanced open it would be below it. -->
      <v-alert
        v-if="error"
        type="error"
        variant="tonal"
        density="compact"
        class="link-server__error"
      >
        {{ error }}
      </v-alert>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="visible = false">{{ $t('common.cancel') }}</v-btn>
        <!-- Nothing to press while the next step is elsewhere. -->
        <v-btn
          v-if="!waiting && !plexServers.length"
          color="primary"
          :loading="busy"
          :disabled="!canSubmit"
          @click="submit"
        >
          {{ submitLabel }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import type { LoginServerType } from '@/components/auth/ServerTypeTiles.vue'
import type { Component } from 'vue'
import ConnectionOptions from '@/components/auth/ConnectionOptions.vue'
import QuickConnectCode from '@/components/auth/QuickConnectCode.vue'
import ServerTypeTiles from '@/components/auth/ServerTypeTiles.vue'
import {
  accessOption,
  certificateOption,
  type ConnectionOption,
  type ConnectionOptionName,
} from '@/components/auth/connectionOptions'
import { serverIcon } from '@/components/auth/serverIcon'
import SegmentedControl from '@/components/SegmentedControl.vue'
import { buildSubsonicCredential } from '@/services/subsonic/client'
import { postPlexPinCheck, postPlexPinInitiate, postPlexResources } from '@/services/connect/plex'
import { loginFailureReason } from '@/services/connect/errorMessage'
import { linkedSignInName, signInToOwnLibrary } from '@/services/connect/ownLibrary'
import {
  checkLinkedQuickConnect,
  LinkNotBeacon,
  linkErrorMessage,
  startLinkedQuickConnect,
  type LinkedServer,
  type LinkRequest,
  type OfferedServer,
} from '@/services/connect/linkedServers'
import {
  accessToSend,
  canSendAccess,
  certificateToSend,
  emptyAccessFields,
  type AccessKind,
} from '@/services/loginAccess'
import { useLinkedServersStore } from '@/stores/linkedServers'
import type { LoginAccess, PlexServer } from '@/services/connect/types'

/** How often Quick Connect and Plex are asked whether the login has been
 * approved, as on the login page. */
const POLL_MS = 2000

/**
 * Signs in to a further media server, or to a linked one again. The same
 * ways in as the login page, except for the internal address: nothing but
 * Beacon talks to a linked server, so the one address is enough.
 */
export default {
  name: 'LinkServerDialog',
  components: { ConnectionOptions, QuickConnectCode, SegmentedControl, ServerTypeTiles },
  emits: {
    /** With the key of a server that was not linked before. */
    linked: (key: string) => !!key,
  },
  data() {
    return {
      visible: false,
      replaces: null as LinkedServer | OfferedServer | null,
      /** Signing in to one that is linked already, not to an offered one. */
      again: false,
      serverType: 'subsonic' as LoginServerType,
      url: '',
      username: '',
      password: '',
      showPassword: false,
      quickConnect: false,
      code: '',
      plexServers: [] as PlexServer[],
      plexUsername: '',
      plexAccountToken: '',
      advancedOpen: false,
      openOption: undefined as ConnectionOptionName | undefined,
      accessKind: 'none' as AccessKind,
      accessFields: emptyAccessFields(),
      accessPossible: canSendAccess(),
      certificateFiles: [] as File[],
      certificatePassword: '' as string | null,
      busy: false,
      waiting: false,
      error: '',
      /** Counts up whenever waiting for an approval ends, so that an answer
       * still on its way finds out it is no longer wanted. */
      attempt: 0,
      timer: undefined as ReturnType<typeof setTimeout> | undefined,
    }
  },
  computed: {
    logo(): Component {
      return serverIcon(this.serverType)
    },
    urlLabel(): string {
      if (this.serverType === 'beacon') return this.$t('auth.serverUrlBeacon')
      return this.$t(
        this.serverType === 'jellyfin' ? 'auth.serverUrlJellyfin' : 'auth.serverUrlSubsonic',
      )
    },
    urlPlaceholder(): string {
      if (this.serverType === 'beacon') return 'https://beacon.example.com'
      return this.serverType === 'jellyfin'
        ? 'https://jellyfin.example.com'
        : 'https://navidrome.example.com'
    },
    modeOptions() {
      return [
        { title: this.$t('auth.password'), value: 'password' },
        { title: 'Quick Connect', value: 'quickconnect' },
      ]
    },
    connectionOptions(): ConnectionOption[] {
      return [
        accessOption(this.accessKind, this.accessPossible),
        certificateOption(this.certificateFiles, this.accessPossible),
      ]
    },
    canSubmit(): boolean {
      if (this.busy || this.waiting || this.plexServers.length) return false
      if (this.serverType === 'plex') return true
      if (!this.url.trim()) return false
      if (this.quickConnect) return true
      // Jellyfin has accounts without a password.
      return !!this.username.trim() && (!!this.password || this.serverType === 'jellyfin')
    },
    submitLabel(): string {
      if (this.serverType === 'plex') return this.$t('auth.plexSignIn')
      if (this.quickConnect) return this.$t('auth.quickConnectRequestCode')
      return this.$t(this.replaces ? 'auth.login' : 'settings.linkAdd')
    },
  },
  beforeUnmount() {
    this.stopWaiting()
  },
  methods: {
    open(replaces: LinkedServer | OfferedServer | null = null): void {
      this.stopWaiting()
      this.replaces = replaces
      this.again = useLinkedServersStore().byKey.has(replaces?.key ?? '')
      // Another Beacon's library is a Subsonic server that wants its own sign-in.
      this.serverType =
        replaces && 'software' in replaces && replaces.software === 'beacon'
          ? 'beacon'
          : (replaces?.server_type ?? 'subsonic')
      this.url = replaces?.url ?? ''
      this.username = replaces?.username ?? ''
      this.password = ''
      this.showPassword = false
      this.quickConnect = false
      // An offered server's access stays on the server that offers it.
      this.advancedOpen = !this.again && !!replaces?.has_access
      this.openOption = undefined
      this.accessKind = 'none'
      this.accessFields = emptyAccessFields()
      this.certificateFiles = []
      this.certificatePassword = ''
      this.error = ''
      this.visible = true
    },
    setType(type: LoginServerType): void {
      this.stopWaiting()
      this.serverType = type
      this.quickConnect = false
      this.error = ''
    },
    setMode(mode: string): void {
      this.stopWaiting()
      this.quickConnect = mode === 'quickconnect'
      this.error = ''
    },
    stopWaiting(): void {
      clearTimeout(this.timer)
      this.attempt++
      this.waiting = false
      this.code = ''
      this.plexServers = []
    },
    async access(): Promise<LoginAccess | undefined> {
      if (!this.accessPossible) return undefined
      return accessToSend(
        this.accessKind,
        this.accessFields,
        await certificateToSend(this.certificateFiles, this.certificatePassword),
      )
    },
    async submit(): Promise<void> {
      if (!this.canSubmit) return
      await this.attemptTo(async () => {
        if (this.serverType === 'plex') return this.startPlex()
        if (this.quickConnect) return this.startQuickConnect()
        if (this.serverType === 'beacon') return this.linkBeacon()
        const username = this.username.trim()
        await this.link({
          server_type: this.serverType,
          url: this.url.trim(),
          username,
          access: await this.access(),
          ...(this.serverType === 'jellyfin'
            ? { password: this.password }
            : { credential: buildSubsonicCredential(username, this.password) }),
        })
      })
    },
    /** Another Beacon's library takes the account password only once, for
     * a password of this link's own, as at the login. */
    async linkBeacon(): Promise<void> {
      const url = this.url.trim()
      const signedIn = await signInToOwnLibrary({
        url,
        username: this.username.trim(),
        password: this.password,
        name: linkedSignInName(window.location.host, navigator.userAgent, !!window.api),
      })
      if (!signedIn) throw new LinkNotBeacon()
      await this.link({
        server_type: 'subsonic',
        url,
        username: signedIn.username,
        credential: buildSubsonicCredential(signedIn.username, signedIn.password),
        fresh_sign_in: true,
      })
    },
    /** Runs a step of signing in and says what went wrong with it. */
    async attemptTo(step: () => Promise<void>): Promise<void> {
      this.busy = true
      this.error = ''
      try {
        await step()
      } catch (error) {
        this.stopWaiting()
        this.error = linkErrorMessage(error)
        const reason = loginFailureReason(error) ?? ''
        if (/^(login_page|access_|certificate_)/.test(reason)) {
          this.advancedOpen = true
          if (this.accessPossible) {
            this.openOption = reason.startsWith('certificate_') ? 'certificate' : 'access'
          }
        }
      } finally {
        this.busy = false
      }
    },
    async link(request: LinkRequest): Promise<void> {
      const added = await useLinkedServersStore().link({
        ...request,
        ...(this.replaces ? { replaces: this.replaces.key } : {}),
      })
      this.visible = false
      if (added) this.$emit('linked', added)
    },
    /** Asks `approved` until it has an answer, or nobody waits for it. */
    waitFor(approved: () => Promise<boolean>): void {
      this.waiting = true
      const attempt = this.attempt
      const ask = async () => {
        await this.attemptTo(async () => {
          if (await approved()) this.waiting = false
        })
        if (this.waiting && this.attempt === attempt) this.timer = setTimeout(ask, POLL_MS)
      }
      this.timer = setTimeout(ask, POLL_MS)
    },
    async startQuickConnect(): Promise<void> {
      const { attempt } = this
      const url = this.url.trim()
      const access = await this.access()
      const replaces = this.replaces?.key
      const { code, secret } = await startLinkedQuickConnect({ url, access, replaces })
      if (this.attempt !== attempt) return
      this.code = code
      this.waitFor(async () => {
        const status = await checkLinkedQuickConnect({ url, secret, access, replaces })
        if (this.attempt !== attempt || !status.authenticated || !status.token) return false
        await this.link({
          server_type: 'jellyfin',
          url,
          access,
          credential: status.token,
          user_id: status.user_id,
          username: status.username ?? '',
        })
        return true
      })
    },
    async startPlex(): Promise<void> {
      const { attempt } = this
      const { id, auth_url: authUrl } = await postPlexPinInitiate()
      if (this.attempt !== attempt) return
      window.open(authUrl, '_blank')
      this.waitFor(async () => {
        const status = await postPlexPinCheck({ id })
        if (this.attempt !== attempt || !status.authenticated || !status.account_token) return false
        const { servers } = await postPlexResources({ account_token: status.account_token })
        if (this.attempt !== attempt) return false
        this.plexUsername = status.username ?? ''
        this.plexAccountToken = status.account_token
        const [only] = servers
        if (!only) this.error = this.$t('auth.plexNoServers')
        else if (servers.length === 1) await this.linkPlexNow(only)
        else this.plexServers = servers
        return true
      })
    },
    linkPlex(server: PlexServer): Promise<void> {
      return this.attemptTo(() => this.linkPlexNow(server))
    },
    linkPlexNow(server: PlexServer): Promise<void> {
      return this.link({
        server_type: 'plex',
        url: server.url,
        credential: server.token,
        machine_identifier: server.machine_identifier,
        plex_account_token: this.plexAccountToken,
        username: this.plexUsername,
        name: server.name,
      })
    },
  },
}
</script>

<style scoped>
.link-server__title {
  display: flex;
  align-items: center;
  gap: 12px;
  padding-top: 20px;
  white-space: normal;
}

.link-server__logo {
  display: grid;
  place-items: center;
  flex: none;
  width: 40px;
  height: 40px;
  border-radius: 50%;
  font-size: 22px;
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.link-server__heading {
  flex: 1;
  min-width: 0;
}

.link-server__form {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding-top: 8px;
}

.link-server__error.v-alert {
  flex: none;
  margin: 8px 24px 0;
}

.link-server__advanced {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding-top: 8px;
}

.link-server__plex {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  padding: 12px 16px;
  font: inherit;
  color: inherit;
  text-align: left;
  background: none;
  border: 0;
  cursor: pointer;
}

.link-server__plex-name {
  flex: 1;
  min-width: 0;
}

.link-server__plex-icon {
  opacity: 0.7;
}

.link-server__plex + .link-server__plex {
  border-top: 1px solid var(--beacon-hairline);
}

.link-server__plex:hover,
.link-server__plex:focus-visible {
  background: var(--beacon-hover);
}
</style>
