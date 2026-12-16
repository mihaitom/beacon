<template>
  <!-- Under the Fanart.tv switch, for an account that manages the
     - installation: the personal key, optional since Beacon brings its own
     - project key. -->
  <div class="fanart-key">
    <div class="status-row">
      <span class="status-dot" :class="status.configured ? 'status-dot--ok' : 'status-dot--warn'" />
      <span class="setting__hint setting__hint--inline">{{ statusText }}</span>
    </div>

    <div class="fanart-key__row">
      <v-text-field
        v-model="keyInput"
        :label="label"
        :placeholder="
          status.configured ? $t('settings.apiKeySet') : $t('settings.apiKeyPlaceholder')
        "
        :loading="busy"
        :disabled="busy"
        variant="solo-filled"
        autocomplete="off"
        spellcheck="false"
        hide-details
        class="fanart-key__field"
        @keyup.enter="saveKey"
      />
      <!-- The how-to-get-one steps behind an info button rather than as
       - a paragraph under the field: a few lines that stop being
       - interesting the moment somebody has a key. See the styleguide,
       - "Advice on a setting". -->
      <quality-tips :lines="[$t('settings.fanartStep1'), $t('settings.fanartStep2')]" />
      <setting-scopes :items="scopeItems" />
    </div>

    <div class="fanart-key__actions">
      <v-btn
        variant="text"
        rounded="pill"
        :href="FANART_API_KEY_URL"
        target="_blank"
        rel="noopener noreferrer"
        append-icon="mdi-open-in-new"
      >
        {{ $t('settings.apiKeyGet') }}
      </v-btn>
      <!-- Removing a key that comes from the deployment or the paired
       - server would do nothing - that key stays in effect - so the
       - button would look broken. -->
      <v-btn
        v-if="status.configured && !status.fromEnvironment && !status.fromServer"
        variant="text"
        rounded="pill"
        :disabled="busy"
        @click="clearKey"
      >
        {{ $t('settings.apiKeyClear') }}
      </v-btn>
      <v-spacer />
      <v-btn
        color="primary"
        variant="flat"
        rounded="pill"
        :disabled="busy || !keyInput.trim()"
        @click="saveKey"
      >
        {{ $t('common.save') }}
      </v-btn>
    </div>
  </div>
</template>

<script lang="ts">
import { getApiKeyStatuses, setApiKey, type ApiKeyStatus } from '@/services/connect/apiKeys'
import QualityTips from './QualityTips.vue'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

// Opened from the button next to the field, so nobody has to copy the
// address out of a tooltip by hand.
const FANART_API_KEY_URL = 'https://fanart.tv/get-an-api-key/'

/**
 * The installation's personal Fanart.tv key (connect/core/api_keys.py).
 * ServicesSection shows it only to an account that manages the
 * installation (the auth store's managesInstallation).
 */
export default {
  name: 'FanartKeySetting',
  components: { SettingScopes, QualityTips },
  data() {
    return {
      status: { configured: false, fromEnvironment: false, fromServer: false } as ApiKeyStatus,
      keyInput: '',
      busy: false,
      FANART_API_KEY_URL,
    }
  },
  computed: {
    label(): string {
      return this.$t('settings.apiKeyLabel', { service: this.$t('settings.fanartTitle') })
    },
    scopeItems(): ScopeItem[] {
      return [{ scope: 'everyone', lent: this.status.fromServer }]
    },
    statusText(): string {
      if (!this.status.configured) return this.$t('settings.apiKeyMissing')
      if (this.status.fromServer) return this.$t('settings.apiKeyFromServer')
      return this.status.fromEnvironment
        ? this.$t('settings.apiKeyFromEnvironment')
        : this.$t('settings.apiKeyStored')
    },
  },
  created() {
    void this.loadStatus()
    // A sync may have brought or taken away the server's key.
    this.$emitter.on('serverLinkSynced', this.loadStatus)
  },
  beforeUnmount() {
    this.$emitter.off('serverLinkSynced', this.loadStatus)
  },
  methods: {
    async loadStatus() {
      try {
        this.status = (await getApiKeyStatuses()).fanart
      } catch (error) {
        console.error('[settings] Failed to load the Fanart.tv key status:', error)
      }
    },
    async saveKey() {
      const key = this.keyInput.trim()
      if (!key) return
      await this.applyKey(key, this.$t('settings.apiKeySaved'))
    },
    async clearKey() {
      await this.applyKey('', this.$t('settings.apiKeyCleared'))
    },
    async applyKey(key: string, successMessage: string) {
      this.busy = true
      try {
        this.status = (await setApiKey('fanart', key)).fanart
        this.keyInput = ''
        this.$emitter.emit('toast', {
          level: 'success',
          title: this.label,
          message: successMessage,
        })
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.label,
          message: this.$t('settings.apiKeyFailed'),
        })
        console.error('[settings] Failed to store the Fanart.tv key:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.fanart-key {
  margin-top: 14px;
}

.fanart-key__row {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-top: 10px;
}

.fanart-key__field {
  flex: 1;
  min-width: 0;
}

.fanart-key__actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
}
</style>
