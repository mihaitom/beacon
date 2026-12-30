<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.playbackTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <div class="setting__label-row">
          <p class="setting__label setting__label--inline">{{ $t('settings.replayGain') }}</p>
          <setting-scopes :items="scopeItems" part="replayGain" />
        </div>
        <segmented-control
          v-model="replayGainMode"
          :options="replayGainOptions"
          :label="$t('settings.replayGain')"
        />
        <p class="setting__hint">{{ $t('settings.replayGainHint') }}</p>
        <!-- A slider, set while listening. The native range rather than
         - v-slider, which loses the drag on a real phone (see
         - TouchVolumeSlider). -->
        <div v-if="playbackStore.replayGainMode !== 'off'" class="preamp">
          <div class="preamp__head">
            <p class="setting__label setting__label--inline">
              {{ $t('settings.replayGainPreamp') }}
            </p>
            <span class="preamp__value">{{ preampLabel }}</span>
          </div>
          <touch-volume-slider
            class="preamp__slider"
            :model-value="playbackStore.replayGainPreamp"
            :min="preampMin"
            :max="preampMax"
            :step="1"
            :aria-label="$t('settings.replayGainPreamp')"
            @update:model-value="playbackStore.setReplayGainPreamp($event)"
          />
          <div class="preamp__scale setting__hint" :style="preampZeroStyle" aria-hidden="true">
            <span>{{ preampMin }} dB</span>
            <span class="preamp__zero">0</span>
            <span>+{{ preampMax }} dB</span>
          </div>
          <p class="setting__hint">{{ $t('settings.replayGainPreampHint') }}</p>
        </div>
        <!-- Local playback on a phone runs without a Web Audio graph, which
         - is also what ReplayGain needs to change the level (see
         - webAudioAllowed() in services/audioEngine.ts) — saying so beats a
         - setting that silently does half of what it claims. -->
        <p v-if="!hasLocalGain && !mixAppliesGain" class="setting__hint">
          {{ $t('settings.replayGainMobileHint') }}
        </p>
      </div>

      <div class="setting">
        <div class="setting__label-row">
          <p class="setting__label setting__label--inline">{{ $t('settings.transitions') }}</p>
          <setting-scopes :items="scopeItems" part="transitions" />
        </div>
        <segmented-control
          v-model="transitionMode"
          :options="transitionOptions"
          :label="$t('settings.transitions')"
        />
        <!-- A stepper rather than a slider: Vuetify's slider loses the drag
         - on a real phone (see
         - docs/investigations/phone-and-browser/mobile-volume-slider-ignores-drags.md).
         - A beatmix is a choice of phrase lengths, not a number of seconds -
         - see BEATMIX_BARS. -->
        <div v-if="transitionsStore.mode === 'crossfade'" class="crossfade-lengths">
          <v-number-input
            :model-value="transitionsStore.crossfadeSeconds"
            :label="$t('settings.crossfadeLength')"
            :min="lengthMin"
            :max="lengthMax"
            :step="1"
            suffix="s"
            control-variant="stacked"
            variant="solo-filled"
            prepend-inner-icon="mdi-vector-intersection"
            hide-details
            @update:model-value="setCrossfadeSeconds"
          />
          <v-select
            :model-value="transitionsStore.beatmixBars"
            :items="beatmixBarOptions"
            :label="$t('settings.beatmixLength')"
            variant="solo-filled"
            prepend-inner-icon="mdi-metronome"
            hide-details
            @update:model-value="transitionsStore.set({ beatmixBars: $event })"
          />
        </div>
        <p class="setting__hint">{{ $t('settings.transitionsHint') }}</p>
        <template v-if="transitionsStore.mode === 'crossfade'">
          <p class="setting__label on-skip-label">{{ $t('settings.transitionsOnSkip') }}</p>
          <segmented-control
            v-model="onSkip"
            :options="onSkipOptions"
            :label="$t('settings.transitionsOnSkip')"
          />
          <p class="setting__hint">{{ onSkipHint }}</p>
        </template>
      </div>

      <div class="setting">
        <!-- The label with the recommendations beside it. Which format
         - and which number to pick is not something a listener can read
         - off the two dropdowns, and the hint under them explains what
         - the setting *is* rather than what to choose — so the advice
         - sits where the question is asked, out of the way until it is
         - wanted. -->
        <div class="setting__label-row">
          <p class="setting__label setting__label--inline">
            {{ $t('settings.localQuality') }}
          </p>
          <quality-tips :lines="localQualityTips" />
          <setting-scopes :items="scopeItems" part="quality" />
        </div>
        <div class="quality-row">
          <v-select
            :model-value="playbackStore.localQuality.format"
            :items="formatOptions"
            :label="$t('settings.qualityFormat')"
            variant="solo-filled"
            hide-details
            @update:model-value="playbackStore.setLocalQuality($event)"
          />
          <v-select
            v-if="playbackStore.localQuality.format !== 'original'"
            :model-value="playbackStore.localQuality.bitrate"
            :items="bitrateOptions(playbackStore.localQuality.format)"
            :label="$t('settings.qualityBitrate')"
            variant="solo-filled"
            hide-details
            @update:model-value="
              playbackStore.setLocalQuality(playbackStore.localQuality.format, $event)
            "
          />
        </div>
        <p class="setting__hint">{{ $t('settings.localQualityHint') }}</p>
        <!-- Here and under the cast quality: the doc covers this device
         - and casting alike, and radio, which neither setting governs. -->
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
    </div>
  </section>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import {
  BEATMIX_BARS,
  CROSSFADE_SECONDS_MAX,
  CROSSFADE_SECONDS_MIN,
  useTransitionsStore,
  type BeatmixBars,
  type SkipTransition,
  type TransitionMode,
} from '@/stores/transitions'
import { PREAMP_MAX, PREAMP_MIN, type ReplayGainMode } from '@/services/replayGain'
import { getAudioEngine } from '@/services/audioEngine'
import {
  BITRATES,
  localFormats,
  type StreamFormat,
  type TranscodeFormat,
} from '@/services/streamQuality'
import SegmentedControl from '@/components/SegmentedControl.vue'
import TouchVolumeSlider from '@/components/mobile/TouchVolumeSlider.vue'
import QualityTips from './QualityTips.vue'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/**
 * How audio is played here: ReplayGain, transitions between songs and the
 * quality ceiling for this device. What only concerns casting is in
 * CastingSection.vue.
 */
export default {
  name: 'PlaybackSection',
  components: { SettingScopes, QualityTips, SegmentedControl, TouchVolumeSlider },
  computed: {
    scopeItems(): ScopeItem[] {
      return [
        { id: 'replayGain', shared: 'replayGain' },
        { id: 'transitions', shared: 'transitions' },
        { id: 'quality', scope: 'device' },
      ]
    },
    playbackStore() {
      return usePlaybackStore()
    },
    transitionsStore() {
      return useTransitionsStore()
    },
    transitionMode: {
      get(): TransitionMode {
        return this.transitionsStore.mode
      },
      set(mode: TransitionMode) {
        this.transitionsStore.set({ mode })
      },
    },
    transitionOptions(): { title: string; value: TransitionMode }[] {
      return [
        { title: this.$t('settings.transitionsOff'), value: 'off' },
        { title: this.$t('settings.transitionsGapless'), value: 'gapless' },
        { title: this.$t('settings.transitionsCrossfade'), value: 'crossfade' },
      ]
    },
    onSkip: {
      get(): SkipTransition {
        return this.transitionsStore.onSkip
      },
      set(onSkip: SkipTransition) {
        this.transitionsStore.set({ onSkip })
      },
    },
    onSkipOptions(): { title: string; value: SkipTransition }[] {
      return [
        { title: this.$t('settings.transitionsOff'), value: 'off' },
        { title: this.$t('settings.transitionsCrossfade'), value: 'crossfade' },
        { title: this.$t('settings.transitionsBeatmix'), value: 'beatmix' },
      ]
    },
    onSkipHint(): string {
      if (this.onSkip === 'crossfade') return this.$t('settings.transitionsOnSkipCrossfadeHint')
      if (this.onSkip === 'beatmix') return this.$t('settings.transitionsOnSkipBeatmixHint')
      return this.$t('settings.transitionsOnSkipOffHint')
    },
    beatmixBarOptions(): { title: string; value: BeatmixBars }[] {
      return BEATMIX_BARS.map((n) => ({ title: this.$t('settings.beatmixBars', { n }), value: n }))
    },
    lengthMin(): number {
      return CROSSFADE_SECONDS_MIN
    },
    lengthMax(): number {
      return CROSSFADE_SECONDS_MAX
    },
    preampMin(): number {
      return PREAMP_MIN
    },
    preampMax(): number {
      return PREAMP_MAX
    },
    /** Where 0 dB sits on the track, for its mark on the scale. */
    preampZeroStyle(): string {
      return `--zero: ${-PREAMP_MIN / (PREAMP_MAX - PREAMP_MIN)}`
    },
    preampLabel(): string {
      const db = this.playbackStore.replayGainPreamp
      return `${db > 0 ? '+' : ''}${db} dB`
    },
    hasLocalGain(): boolean {
      return getAudioEngine().hasAnalyser
    },
    /** A mix applies ReplayGain itself, so it reaches phones too. */
    mixAppliesGain(): boolean {
      return this.transitionsStore.enabled
    },
    replayGainMode: {
      get(): ReplayGainMode {
        return this.playbackStore.replayGainMode
      },
      set(mode: ReplayGainMode) {
        this.playbackStore.setReplayGainMode(mode)
      },
    },
    replayGainOptions(): { title: string; value: ReplayGainMode }[] {
      return [
        { title: this.$t('settings.replayGainOff'), value: 'off' },
        { title: this.$t('settings.replayGainTrack'), value: 'song' },
        { title: this.$t('settings.replayGainAlbum'), value: 'album' },
      ]
    },
    formatOptions(): { title: string; value: StreamFormat }[] {
      return localFormats().map((value) => ({ title: this.formatLabel(value), value }))
    },
    localQualityTips(): string[] {
      const lines = [
        this.$t('settings.qualityTips.ceiling'),
        this.$t('settings.qualityTips.home'),
        this.$t('settings.qualityTips.mobile'),
      ]
      if (localFormats().includes('opus')) lines.push(this.$t('settings.qualityTips.slow'))
      lines.push(this.$t('settings.qualityTips.compatibility'))
      return lines
    },
  },
  methods: {
    /** A field emptied while typing sends null; the stored length stays. */
    setCrossfadeSeconds(value: number | null): void {
      if (value !== null) this.transitionsStore.set({ crossfadeSeconds: value })
    },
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
/* Two equal halves of the row, one under the other once a half would be
 * too narrow for its label. */
.preamp {
  margin-top: 20px;
}
.preamp__head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
}
.preamp__value {
  font-size: 0.875rem;
  font-weight: 600;
  color: rgb(var(--v-theme-primary));
  font-variant-numeric: tabular-nums;
}
.preamp__slider {
  display: block;
  width: 100%;
}
/* The ends and 0 dB under the track. 0 is placed the way the browser
 * places the thumb: its centre travels from half a thumb (10px) in at
 * either end, not across the whole width. */
.preamp__scale {
  position: relative;
  display: flex;
  justify-content: space-between;
  margin-top: 2px;
  font-variant-numeric: tabular-nums;
}
.preamp__zero {
  position: absolute;
  left: calc(10px + (100% - 20px) * var(--zero));
  transform: translateX(-50%);
}
.on-skip-label {
  margin-top: 1rem;
}

.crossfade-lengths {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 12px;
  margin-top: 12px;
}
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
