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

      <!-- Installation-wide: the pairings live in connect, not in this
         - browser, so resetting them affects everyone using this Beacon. -->
      <div v-if="authStore.managesInstallation" class="setting">
        <p class="setting__description">{{ $t('settings.resetAirplayHint') }}</p>
        <v-btn
          variant="tonal"
          rounded="pill"
          prepend-icon="mdi-cast-off"
          :loading="resettingAirplay"
          @click="resetAirplayPairings"
        >
          {{ $t('settings.resetAirplay') }}
        </v-btn>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useAuthStore } from '@/stores/auth'
import { useConnectStore } from '@/stores/connect'
import { usePlaybackStore } from '@/stores/playback'
import { useRadioSettingsStore } from '@/stores/radioSettings'
import {
  BITRATES,
  CAST_FORMATS,
  type StreamFormat,
  type TranscodeFormat,
} from '@/services/streamQuality'
import QualityTips from './QualityTips.vue'

/**
 * What only concerns casting: the quality ceiling for cast targets,
 * whether radio goes straight from the station or through Beacon's own
 * relay, and the AirPlay pairings.
 */
export default {
  name: 'CastingSection',
  components: { QualityTips },
  data() {
    return {
      resettingAirplay: false,
    }
  },
  computed: {
    authStore() {
      return useAuthStore()
    },
    connectStore() {
      return useConnectStore()
    },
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
    async resetAirplayPairings() {
      this.resettingAirplay = true
      try {
        await this.connectStore.unpairAll()
        this.$emitter.emit('toast', {
          level: 'success',
          title: this.$t('settings.resetAirplay'),
          message: this.$t('settings.airplayReset'),
        })
      } catch (error) {
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.resetAirplay'),
          message: this.$t('settings.airplayResetFailed'),
        })
        console.error('[settings] Failed to reset AirPlay pairings:', error)
      } finally {
        this.resettingAirplay = false
      }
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
