<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.ownLibrary.externalInfo.title') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <label class="external-info">
        <span class="external-info__text">
          <span class="text-body-medium">{{ $t('settings.ownLibrary.externalInfo.label') }}</span>
          <span class="setting__hint setting__hint--inline">
            {{ $t('settings.ownLibrary.externalInfo.hint') }}
          </span>
        </span>
        <v-switch
          :model-value="on"
          :loading="busy"
          :disabled="busy || on === null"
          color="primary"
          density="compact"
          hide-details
          inset
          class="external-info__switch"
          @update:model-value="change(!!$event)"
        />
      </label>
    </div>
  </section>
</template>

<script lang="ts">
import { changeOwnLibrarySettings, getOwnLibrarySettings } from '@/services/connect/ownLibrary'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/** An administrator's switch for asking Deezer and ListenBrainz: similar
 * songs, top songs, similar artists and artist pictures. Off, the library
 * answers from what it holds alone. */
export default {
  name: 'ExternalInfoSection',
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
  display: flex;
  align-items: center;
  gap: 16px;
  cursor: pointer;
}

.external-info__text {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}

.external-info__switch {
  flex: none;
}
</style>
