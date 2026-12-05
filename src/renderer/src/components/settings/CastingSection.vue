<template>
  <section class="settings-section">
    <h2 class="section-title">{{ $t('settings.castingTitle') }}</h2>
    <div class="beacon-panel">
      <div class="setting">
        <div class="setting__label-row">
          <p class="setting__label setting__label--inline">
            {{ $t('settings.castQuality') }}
          </p>
          <quality-tips :lines="castQualityTips" />
        </div>
        <div class="quality-row">
          <v-select
            :model-value="playbackStore.castQuality.format"
            :items="castFormatOptions"
            :label="$t('settings.qualityFormat')"
            variant="solo-filled"
            hide-details
            @update:model-value="playbackStore.setCastQuality($event)"
          />
          <v-select
            v-if="playbackStore.castQuality.format !== 'original'"
            :model-value="playbackStore.castQuality.bitrate"
            :items="bitrateOptions(playbackStore.castQuality.format)"
            :label="$t('settings.qualityBitrate')"
            variant="solo-filled"
            hide-details
            @update:model-value="
              playbackStore.setCastQuality(playbackStore.castQuality.format, $event)
            "
          />
        </div>
        <p class="setting__hint">{{ $t('settings.castQualityHint') }}</p>
        <div class="setting__control-row">
          <v-btn
            variant="text"
            rounded="pill"
            prepend-icon="mdi-help-circle-outline"
            @click="$emitter.emit('openHelp', 'reference/transcoding-decisions')"
          >
            {{ $t('help.conversion') }}
          </v-btn>
        </div>
      </div>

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
import { usePlaybackStore } from '@/stores/playback'
import { useRadioSettingsStore } from '@/stores/radioSettings'
import {
  BITRATES,
  CAST_FORMATS,
  type StreamFormat,
  type TranscodeFormat,
} from '@/services/streamQuality'
import QualityTips from './QualityTips.vue'
import DeviceFormatsSetting from './DeviceFormatsSetting.vue'

/**
 * What only concerns casting: the quality ceiling for cast targets, the
 * format each speaker plays reliably, and whether radio goes straight from
 * the station or through Beacon's own relay. AirPlay pairings are forgotten in the cast menu itself.
 */
export default {
  name: 'CastingSection',
  components: { QualityTips, DeviceFormatsSetting },
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    radioSettingsStore() {
      return useRadioSettingsStore()
    },
    castFormatOptions(): { title: string; value: StreamFormat }[] {
      return CAST_FORMATS.map((value) => ({ title: this.formatLabel(value), value }))
    },
    castQualityTips(): string[] {
      return [
        this.$t('settings.qualityTips.ceiling'),
        this.$t('settings.qualityTips.castDefault'),
        this.$t('settings.qualityTips.castWhenNeeded'),
        this.$t('settings.qualityTips.castCompatibility'),
        this.$t('settings.qualityTips.castDevice'),
      ]
    },
  },
  methods: {
    formatLabel(format: StreamFormat): string {
      return format === 'original' ? this.$t('settings.qualityOriginal') : format.toUpperCase()
    },
    bitrateOptions(format: TranscodeFormat): { title: string; value: number }[] {
      return BITRATES[format].map((value) => ({
        title: this.$t('settings.qualityBitrateItem', { value }),
        value,
      }))
    },
  },
}
</script>

<style scoped>
/* Format and bitrate side by side, with the format wider — it carries the
 * actual decision, while the bitrate is a number that needs no room. Wraps
 * on a narrow window (the mobile web build) instead of squeezing both into
 * something unreadable. */
.quality-row {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.quality-row > :first-child {
  flex: 2 1 180px;
}
.quality-row > :last-child:not(:first-child) {
  flex: 1 1 120px;
}
</style>
