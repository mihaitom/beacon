<template>
  <section class="settings-section">
    <h2 class="section-title">
      {{ $t('settings.castingTitle') }}
      <setting-scope :shared="['speakerFormats', 'castRadioDirectly']" inline />
    </h2>
    <div class="beacon-panel">
      <device-formats-setting />

      <div class="setting">
        <v-switch
          :model-value="radioSettingsStore.castDirectly"
          color="primary"
          density="compact"
          hide-details
          :label="$t('settings.castRadioDirectly')"
          @update:model-value="radioSettingsStore.setCastDirectly(!!$event)"
        />
        <p class="setting__hint">{{ $t('settings.castRadioDirectlyHint') }}</p>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useRadioSettingsStore } from '@/stores/radioSettings'
import DeviceFormatsSetting from './DeviceFormatsSetting.vue'
import SettingScope from './SettingScope.vue'

/**
 * What only concerns casting: the formats each speaker plays reliably, and
 * whether radio goes straight from the station or through Beacon's own
 * relay. AirPlay pairings are forgotten in the cast menu itself.
 */
export default {
  name: 'CastingSection',
  components: { SettingScope, DeviceFormatsSetting },
  computed: {
    radioSettingsStore() {
      return useRadioSettingsStore()
    },
  },
}
</script>
