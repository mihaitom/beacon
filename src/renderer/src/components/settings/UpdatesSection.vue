<template>
  <!-- Desktop only: the web build is updated by whoever runs it, and which
     - image it runs decides what it hears of. -->
  <section v-if="isDesktop" class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.updateChannel') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <v-select
          :model-value="updateStore.channel"
          :items="channelItems"
          :label="$t('settings.updateChannelLabel')"
          variant="solo-filled"
          hide-details
          @update:model-value="updateStore.setChannel($event)"
        />
        <p class="setting__hint">{{ channelHint }}</p>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useUpdateStore } from '@/stores/update'
import { isPrerelease, type UpdateChannel } from '@/services/updateCheck'
import packageJson from '../../../../../package.json'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/** Which builds the desktop app takes as updates: releases only, or the
 * development builds as well (stores/update.ts). */
export default {
  name: 'UpdatesSection',
  components: { SettingScopes },
  data() {
    return {
      appVersion: packageJson.version,
      isDesktop: !!window.api,
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ scope: 'device' }]
    },
    updateStore() {
      return useUpdateStore()
    },
    channelItems(): { title: string; value: UpdateChannel }[] {
      return [
        { title: this.$t('settings.updateChannelRelease'), value: 'release' },
        { title: this.$t('settings.updateChannelDev'), value: 'dev' },
      ]
    },
    channelHint(): string {
      if (this.updateStore.channel === 'dev') return this.$t('settings.updateChannelDevHint')
      // A development build is never newer than itself on the release
      // channel; it waits for the release that ends its line.
      return isPrerelease(this.appVersion)
        ? this.$t('settings.updateChannelReleaseFromDev')
        : this.$t('settings.updateChannelReleaseHint')
    },
  },
}
</script>
