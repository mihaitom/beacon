<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.deviceKeysTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel beacon-panel--flush devices">
      <div class="devices__head">
        <span class="devices__badge" aria-hidden="true">
          <v-icon icon="mdi-devices" size="22" />
        </span>
        <p class="setting__description devices__intro">{{ $t(introKey) }}</p>
        <!-- One kind only in the desktop app: no menu for a single entry. -->
        <v-btn
          v-if="addKinds.length === 1"
          color="primary"
          variant="flat"
          rounded="pill"
          prepend-icon="mdi-plus"
          class="devices__add"
          @click="add(addKinds[0]!.kind)"
        >
          {{ $t('settings.devicesAdd') }}
        </v-btn>
        <v-menu v-else location="bottom end">
          <template #activator="{ props: menu }">
            <v-btn
              v-bind="menu"
              color="primary"
              variant="flat"
              rounded="pill"
              prepend-icon="mdi-plus"
              append-icon="mdi-menu-down"
              class="devices__add"
            >
              {{ $t('settings.devicesAdd') }}
            </v-btn>
          </template>
          <v-list class="devices__kinds" lines="two">
            <v-list-item
              v-for="option in addKinds"
              :key="option.kind"
              :prepend-icon="KIND_ICONS[option.kind]"
              :title="$t(option.name)"
              :subtitle="$t(option.hint)"
              @click="add(option.kind)"
            />
          </v-list>
        </v-menu>
      </div>

      <ul v-if="rows.length" class="devices__list">
        <li v-for="row in shown" :key="row.id" class="devices__row">
          <span class="devices__art" :class="{ 'devices__art--live': row.current || row.active }">
            <v-icon :icon="KIND_ICONS[row.kind]" size="22" />
          </span>
          <div class="devices__text">
            <span class="devices__name">{{ row.name }}</span>
            <span class="devices__status">
              <span
                class="status-dot"
                :class="row.current || row.active ? 'status-dot--ok' : 'devices__dot--idle'"
              />
              <span class="setting__hint setting__hint--inline">
                {{ $t(KIND_NAMES[row.kind]) }} · {{ statusOf(row) }}
              </span>
            </span>
          </div>
          <!-- This sign-in's own ends with Log out in the account panel,
             - which also clears what this device keeps. -->
          <v-btn
            v-if="!row.current"
            variant="tonal"
            rounded="pill"
            :prepend-icon="row.kind === 'signIn' ? 'mdi-logout' : 'mdi-key-remove'"
            :disabled="busy"
            class="devices__revoke"
            @click="revoke(row)"
          >
            {{
              $t(
                row.kind === 'signIn' ? 'settings.ownLibrary.signOut' : 'settings.deviceKeysRevoke',
              )
            }}
          </v-btn>
          <!-- What the library sends an app that asks for no format itself. -->
          <v-select
            v-if="row.password && row.kind === 'musicApp'"
            :model-value="streamKey(row.password)"
            :items="streamChoices(row.password)"
            :label="$t('settings.ownLibrary.streamLabel')"
            :disabled="busy"
            variant="solo-filled"
            density="compact"
            hide-details
            class="devices__extra devices__stream"
            @update:model-value="setStream(row.password, $event)"
          />
          <div
            v-else-if="row.key && rightsOf(row.key).length"
            class="devices__extra devices__rights"
          >
            <v-chip
              v-for="right in rightsOf(row.key)"
              :key="right.label"
              size="small"
              variant="tonal"
              color="primary"
              :prepend-icon="right.icon"
            >
              {{ right.label }}
            </v-chip>
          </div>
        </li>
      </ul>
      <p v-else class="devices__empty">
        <v-icon icon="mdi-link-variant-off" size="18" />
        <span class="setting__hint setting__hint--inline">{{
          $t('settings.deviceKeysEmpty')
        }}</span>
      </p>
      <div v-if="collapsible" class="devices__more">
        <v-btn
          variant="text"
          size="small"
          :append-icon="expanded ? 'mdi-chevron-up' : 'mdi-chevron-down'"
          :aria-expanded="expanded"
          @click="expanded = !expanded"
        >
          {{
            expanded
              ? $t('library.showLess')
              : $t('settings.ownLibrary.signInsMore', { count: $n(rows.length - SHOWN) })
          }}
        </v-btn>
      </div>

      <!-- An app reaches a desktop over the network, which needs a port that
         - survives a restart. Collapses when the setting has nothing to
         - show (in dev, where connect's .env decides the port). -->
      <div v-if="isElectron" class="devices__port">
        <connect-port-setting />
      </div>
    </div>
    <app-password-dialog v-model="addingPassword" @created="onPasswordCreated" />
    <device-key-dialog v-model="addingKey" :kind="keyKind" @created="onKeyCreated" />
  </section>
</template>

<script lang="ts">
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'
import AppPasswordDialog from '@/components/settings/AppPasswordDialog.vue'
import ConnectPortSetting from '@/components/settings/ConnectPortSetting.vue'
import DeviceKeyDialog from '@/components/settings/DeviceKeyDialog.vue'
import { pollingAllowed } from '@/services/connect/pollGate'
import { timeAgo } from '@/services/relativeTime'
import {
  listAppPasswords,
  revokeAppPassword,
  setAppStream,
  type AppPassword,
  type StreamFormat,
} from '@/services/connect/ownLibrary'
import {
  APP_SCOPES,
  listDeviceKeys,
  revokeDeviceKey,
  type AppScope,
  type DeviceKey,
  type DeviceKeyScope,
} from '@/services/connect/serverLink'
import { useRemoteControlStore } from '@/stores/remoteControl'

type Kind = 'signIn' | 'musicApp' | 'desktop' | 'app'

/** One thing with access to the account, from either list. */
interface Row {
  id: string
  kind: Kind
  name: string
  current: boolean
  active: boolean
  /** ms; the time made for one never used, so a new one is at the top. */
  usedAt: number
  used: boolean
  password?: AppPassword
  key?: DeviceKey
}

const KIND_ICONS: Record<Kind, string> = {
  signIn: 'mdi-monitor-cellphone',
  musicApp: 'mdi-music-box-outline',
  desktop: 'mdi-laptop',
  app: 'mdi-application-braces-outline',
}

const KIND_NAMES: Record<Kind, string> = {
  signIn: 'settings.devicesKindSignIn',
  musicApp: 'settings.devicesKindMusicApp',
  desktop: 'settings.deviceKeysKindDesktop',
  app: 'settings.deviceKeysKindApp',
}

const ADD_MUSIC_APP = {
  kind: 'musicApp' as const,
  name: 'settings.devicesKindMusicApp',
  hint: 'settings.devicesKindMusicAppHint',
}
const ADD_DESKTOP = {
  kind: 'desktop' as const,
  name: 'settings.deviceKeysKindDesktop',
  hint: 'settings.deviceKeysKindDesktopHint',
}
const ADD_APP = {
  kind: 'app' as const,
  name: 'settings.deviceKeysKindApp',
  hint: 'settings.deviceKeysKindAppHint',
}

// A device that was just connected should show up while someone is still
// looking at this page.
const REFRESH_MS = 10_000

// Folded away only past one more than this: a button for a single row
// would take the room of that row.
const SHOWN = 6

/** The usual choices; one set through the API alone is added to them. */
const STREAM_PRESETS: [StreamFormat, number][] = [
  ['', 0],
  ['opus', 160],
  ['opus', 128],
  ['opus', 96],
  ['opus', 64],
  ['mp3', 320],
  ['mp3', 192],
  ['mp3', 128],
  ['aac', 256],
  ['aac', 128],
  ['flac', 0],
]

const SCOPE_ICONS: Record<AppScope, string> = {
  history: 'mdi-history',
  stats: 'mdi-chart-box-outline',
  now_playing: 'mdi-music-note',
  lyrics: 'mdi-text-box-outline',
  control: 'mdi-play-pause',
  library: 'mdi-library-outline',
}

// What a desktop's key carries beyond the sync itself.
const DESKTOP_RIGHTS: { scope: DeviceKeyScope; label: string; icon: string }[] = [
  { scope: 'api_keys', label: 'settings.deviceKeysSharesApi', icon: 'mdi-key-variant' },
  {
    scope: 'source_tokens',
    label: 'settings.deviceKeysSharesSourceTokens',
    icon: 'mdi-key-chain-variant',
  },
  { scope: 'sources', label: 'settings.deviceKeysSetsUpSources', icon: 'mdi-web' },
]

function passwordRow(entry: AppPassword): Row {
  const used = !!entry.lastUsed
  return {
    id: `password:${entry.id}`,
    kind: entry.kind === 'sign_in' ? 'signIn' : 'musicApp',
    name: entry.name,
    current: entry.current,
    active: false,
    usedAt: Date.parse(entry.lastUsed ?? entry.created) || 0,
    used,
    password: entry,
  }
}

function keyRow(entry: DeviceKey): Row {
  const used = entry.last_used_at !== null
  return {
    id: `key:${entry.id}`,
    kind: entry.scopes.includes('sync') ? 'desktop' : 'app',
    name: entry.label,
    current: false,
    active: entry.active,
    usedAt: (entry.last_used_at ?? entry.created_at) * 1000,
    used,
    key: entry,
  }
}

/**
 * Everything that reaches this account, and where to take it away: the
 * library's sign-ins and music apps' passwords, and connect's device keys.
 * Each row is revoked where it lives. A paired desktop's password is not
 * listed: it goes with its device key. In the desktop app only its own app
 * keys, for apps on its network.
 */
export default {
  name: 'DevicesAndAppsSection',
  components: { SettingScopes, AppPasswordDialog, ConnectPortSetting, DeviceKeyDialog },
  props: {
    /** The own library is beside this connect, so its passwords are here. */
    withLibrary: { type: Boolean, default: false },
  },
  data() {
    return {
      passwords: [] as AppPassword[],
      keys: [] as DeviceKey[],
      addingPassword: false,
      addingKey: false,
      keyKind: 'app' as 'desktop' | 'app',
      busy: false,
      expanded: false,
      refreshTimer: undefined as ReturnType<typeof setInterval> | undefined,
      /** Bumped by every change, so a list asked for before it is dropped. */
      listVersion: 0,
      KIND_ICONS,
      KIND_NAMES,
      SHOWN,
    }
  },
  computed: {
    isElectron(): boolean {
      return !!window.api
    },
    scopeItems(): ScopeItem[] {
      // On the desktop app the keys and the port reach this computer only.
      return this.isElectron ? [{ scope: 'device' }] : []
    },
    introKey(): string {
      if (this.isElectron) return 'settings.deviceKeysWhatDesktop'
      return this.withLibrary ? 'settings.devicesWhat' : 'settings.deviceKeysWhat'
    },
    addKinds(): (typeof ADD_APP | typeof ADD_DESKTOP | typeof ADD_MUSIC_APP)[] {
      if (this.isElectron) return [ADD_APP]
      return this.withLibrary ? [ADD_MUSIC_APP, ADD_DESKTOP, ADD_APP] : [ADD_DESKTOP, ADD_APP]
    },
    rows(): Row[] {
      const passwords = this.withLibrary
        ? this.passwords.filter((p) => !p.forBeacon).map(passwordRow)
        : []
      // This sign-in first: it is the one that cannot be revoked here. Then
      // the most recent, so the folded-away ones are the forgotten ones.
      return [...passwords, ...this.keys.map(keyRow)].sort(
        (a, b) =>
          Number(b.current) - Number(a.current) ||
          Number(b.active) - Number(a.active) ||
          b.usedAt - a.usedAt,
      )
    },
    collapsible(): boolean {
      return this.rows.length > SHOWN + 1
    },
    shown(): Row[] {
      return this.collapsible && !this.expanded ? this.rows.slice(0, SHOWN) : this.rows
    },
  },
  created() {
    void this.load()
    this.refreshTimer = setInterval(() => {
      if (pollingAllowed()) void this.load()
    }, REFRESH_MS)
  },
  beforeUnmount() {
    clearInterval(this.refreshTimer)
  },
  methods: {
    async load() {
      const version = this.listVersion
      const [keys, passwords] = await Promise.allSettled([
        listDeviceKeys(),
        this.withLibrary ? listAppPasswords() : Promise.resolve([]),
      ])
      if (version !== this.listVersion) return
      // Each list on its own: a library that does not answer keeps the keys.
      if (keys.status === 'fulfilled') this.keys = keys.value
      else console.error('[settings] Failed to list device keys:', keys.reason)
      if (passwords.status === 'fulfilled') this.passwords = passwords.value
      else console.error('[settings] Failed to list the app passwords:', passwords.reason)
    },
    statusOf(row: Row): string {
      if (row.current) return this.$t('settings.ownLibrary.current')
      if (row.active) return this.$t('settings.deviceKeysConnected')
      if (!row.used) return this.$t('settings.deviceKeysNeverUsed')
      const ago = timeAgo(row.usedAt, Date.now(), this.$i18n.locale)
      return this.$t('settings.deviceKeysLastUsed', { ago })
    },
    rightsOf(entry: DeviceKey): { label: string; icon: string }[] {
      if (entry.scopes.includes('sync')) {
        return DESKTOP_RIGHTS.filter(({ scope }) => entry.scopes.includes(scope)).map(
          ({ label, icon }) => ({ label: this.$t(label), icon }),
        )
      }
      return APP_SCOPES.filter((scope) => entry.scopes.includes(scope)).map((scope) => ({
        label: this.$t(`settings.deviceKeysScope_${scope}`),
        icon: SCOPE_ICONS[scope],
      }))
    },
    add(kind: 'musicApp' | 'desktop' | 'app') {
      if (kind === 'musicApp') {
        this.addingPassword = true
        return
      }
      this.keyKind = kind
      this.addingKey = true
    },
    streamKey(entry: { streamFormat: StreamFormat; streamMaxBitRate: number }): string {
      return `${entry.streamFormat}:${entry.streamMaxBitRate}`
    },
    streamChoices(entry: AppPassword): { title: string; value: string }[] {
      const choices = STREAM_PRESETS.map(([format, kbps]) => ({ format, kbps }))
      const own = { format: entry.streamFormat, kbps: entry.streamMaxBitRate }
      if (!choices.some((c) => c.format === own.format && c.kbps === own.kbps)) choices.push(own)
      return choices.map(({ format, kbps }) => ({
        title: this.streamTitle(format, kbps),
        value: this.streamKey({ streamFormat: format, streamMaxBitRate: kbps }),
      }))
    },
    streamTitle(format: StreamFormat, kbps: number): string {
      if (format === 'flac') return this.$t('settings.ownLibrary.streamLossless')
      if (!format) {
        return kbps
          ? this.$t('settings.ownLibrary.streamOriginalUpTo', { kbps })
          : this.$t('settings.ownLibrary.streamOriginal')
      }
      const name = format === 'opus' ? 'Opus' : format.toUpperCase()
      return kbps ? this.$t('settings.ownLibrary.streamKbps', { format: name, kbps }) : name
    },
    async setStream(entry: AppPassword, key: string) {
      const [format, kbps] = key.split(':') as [StreamFormat, string]
      this.busy = true
      try {
        await setAppStream(entry.id, format, Number(kbps))
        entry.streamFormat = format
        entry.streamMaxBitRate = Number(kbps)
      } catch (error) {
        this.failed()
        console.error('[settings] Setting what an app is sent failed:', error)
      } finally {
        this.busy = false
      }
    },
    onPasswordCreated(entry: AppPassword) {
      this.listVersion += 1
      this.passwords = [entry, ...this.passwords]
    },
    onKeyCreated(entry: DeviceKey) {
      this.listVersion += 1
      this.keys = [...this.keys, entry]
      this.followRelay()
    },
    /** On the desktop app, a key that steers playback needs the window's
     * relay running. */
    followRelay() {
      if (this.isElectron) void useRemoteControlStore().deviceKeysChanged()
    },
    async revoke(row: Row) {
      this.busy = true
      try {
        if (row.key) {
          await revokeDeviceKey(row.key.id)
          this.listVersion += 1
          this.keys = this.keys.filter((other) => other.id !== row.key!.id)
          this.followRelay()
        } else if (row.password) {
          await revokeAppPassword(row.password.id)
          this.listVersion += 1
          this.passwords = this.passwords.filter((other) => other.id !== row.password!.id)
        }
      } catch (error) {
        this.failed()
        console.error('[settings] Revoking an access failed:', error)
      } finally {
        this.busy = false
      }
    },
    failed() {
      this.$emitter.emit('toast', {
        level: 'error',
        title: this.$t('settings.deviceKeysTitle'),
        message: this.$t('settings.deviceKeysFailed'),
      })
    },
  },
}
</script>

<style scoped>
.devices {
  container-type: inline-size;
}

.devices__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 16px;
  padding: 18px 20px;
}

/* The same 48px tile as the Beacon server panel's ends of the link, so the
 * two sections of the tab read as one family. */
.devices__badge,
.devices__art {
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

.devices__badge {
  color: rgb(var(--v-theme-primary));
}

.devices__art--live {
  border-color: rgba(var(--v-theme-success), 0.45);
  box-shadow: 0 0 18px rgba(var(--v-theme-success), 0.18);
}

.devices__intro.setting__description {
  flex: 1 1 260px;
  margin-bottom: 0;
}

.devices__list {
  margin: 0;
  padding: 0;
  list-style: none;
  border-top: 1px solid var(--beacon-hairline);
}

.devices__row {
  display: grid;
  grid-template-columns: 48px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px 14px;
  padding: 14px 20px;
}

.devices__row + .devices__row {
  border-top: 1px solid var(--beacon-hairline);
}

.devices__text {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.devices__name {
  overflow: hidden;
  font-size: 1rem;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.devices__status {
  display: flex;
  align-items: center;
  gap: 6px;
}

.devices__dot--idle {
  background: rgba(var(--v-theme-on-surface), 0.3);
}

/* Under the name and the button together, where a long chip has room. */
.devices__extra {
  grid-column: 2 / -1;
}

.devices__stream {
  max-width: 280px;
}

.devices__rights {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.devices__empty {
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
  padding: 16px 20px;
  border-top: 1px solid var(--beacon-hairline);
  color: rgba(var(--v-theme-on-surface), 0.45);
}

.devices__more {
  display: flex;
  justify-content: center;
  padding: 6px 20px 10px;
  border-top: 1px solid var(--beacon-hairline);
}

.devices__port {
  padding: 18px 20px;
  border-top: 1px solid var(--beacon-hairline);
}

/* ConnectPortSetting renders only a comment when it has nothing to say;
 * :empty ignores comments, so the strip goes with it. */
.devices__port:empty {
  display: none;
}

/* A phone: the buttons would leave the name a few letters. */
@container (max-width: 480px) {
  .devices__add {
    width: 100%;
  }

  .devices__row {
    grid-template-columns: 48px minmax(0, 1fr);
  }

  .devices__extra {
    grid-column: 1 / -1;
  }

  .devices__revoke {
    grid-column: 1 / -1;
    grid-row: 3;
    justify-self: end;
  }
}
</style>
