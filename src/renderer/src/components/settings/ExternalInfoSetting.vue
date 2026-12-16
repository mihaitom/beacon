<template>
  <!-- Under the recommendations switch, for whoever administers the library
     - beside this Beacon: the library's own lookups, which serve every
     - account and other apps whatever one account's switch above says. -->
  <div class="external-info">
    <div class="external-info__row">
      <v-switch
        :model-value="on"
        :loading="busy"
        :disabled="busy || on === null"
        color="primary"
        density="compact"
        hide-details
        :label="$t('settings.ownLibrary.externalInfo.label')"
        @update:model-value="change(!!$event)"
      />
      <setting-scopes :items="scopeItems" />
    </div>
    <p class="setting__hint">{{ $t('settings.ownLibrary.externalInfo.hint') }}</p>
  </div>
</template>

<script lang="ts">
import { changeOwnLibrarySettings, getOwnLibrarySettings } from '@/services/connect/ownLibrary'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/** An administrator's switch for asking Deezer and ListenBrainz: similar
 * songs, top songs, similar artists and artist pictures. Off, the library
 * answers from what it holds alone. */
export default {
  name: 'ExternalInfoSetting',
  components: { SettingScopes },
  data() {
    return {
      on: null as boolean | null,
      busy: false,
    }
  },
  async created() {
    try {
      this.on = (await getOwnLibrarySettings()).externalInfo
    } catch (error) {
      console.error('[settings] Failed to read the library settings:', error)
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ scope: 'everyone' }]
    },
  },
  methods: {
    async change(on: boolean) {
      const before = this.on
      this.on = on
      this.busy = true
      try {
        this.on = (await changeOwnLibrarySettings({ externalInfo: on })).externalInfo
      } catch (error) {
        this.on = before
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.ownLibrary.externalInfo.title'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Changing the library settings failed:', error)
      } finally {
        this.busy = false
      }
    },
  },
}
</script>

<style scoped>
.external-info {
  margin-top: 18px;
}

.external-info__row {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
