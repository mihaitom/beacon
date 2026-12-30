<template>
  <div class="mobile-transport" :class="{ 'mobile-transport--essential': essential }">
    <!-- Queue-shaped controls are disabled on radio for the same reason as
     - CenterControls.vue's identical gating — see its own comment: a live
     - stream has no queue for shuffle/repeat/prev/next to act on. -->
    <div class="mobile-transport__row">
      <div class="mobile-transport__row-side">
        <!-- The phone's only Autoplay switch: PlayerBar.vue's own copy is
         - desktop chrome, and NowPlayingView.vue's is for fullscreen
         - there. Disabled on radio like everything else in this row -
         - there is no queue for it to top up while a live stream plays. -->
        <v-btn
          v-if="authStore.capabilities.songRadio && !essential"
          icon="mdi-infinity"
          :color="!isRadio && autoplayStore.enabled ? 'primary' : undefined"
          variant="text"
          density="comfortable"
          :disabled="isRadio"
          :title="$t('player.autoplay')"
          @click="playbackStore.setAutoplayEnabled(!autoplayStore.enabled)"
        />
        <v-btn
          v-if="!essential"
          icon="mdi-shuffle"
          :color="!isRadio && playbackStore.shuffle ? 'primary' : undefined"
          variant="text"
          density="comfortable"
          :disabled="isRadio"
          @click="playbackStore.toggleShuffle()"
        />
        <v-btn
          icon="mdi-skip-previous"
          variant="text"
          density="comfortable"
          :disabled="isRadio || !hasPlayable"
          @click="playbackStore.playPrevious()"
        />
      </div>
      <v-btn
        class="mobile-transport__play-btn"
        :icon="playbackStore.isPlaying ? 'mdi-pause' : 'mdi-play'"
        variant="flat"
        color="primary"
        size="large"
        :disabled="!hasPlayable"
        @click="playbackStore.togglePlay()"
      />
      <div class="mobile-transport__row-side">
        <v-btn
          icon="mdi-skip-next"
          variant="text"
          density="comfortable"
          :disabled="isRadio || !hasPlayable || !playbackStore.hasNext"
          @click="playbackStore.playNext()"
        />
        <v-btn
          v-if="!essential"
          :icon="repeatIcon"
          :color="!isRadio && playbackStore.repeatMode !== 'off' ? 'primary' : undefined"
          variant="text"
          density="comfortable"
          :disabled="isRadio"
          @click="playbackStore.cycleRepeatMode()"
        />
        <v-btn
          v-if="!essential"
          :icon="connectStore.isActive ? 'mdi-cast-connected' : 'mdi-cast'"
          :color="connectStore.isActive ? 'primary' : undefined"
          variant="text"
          density="comfortable"
          @click="devicePickerOpen = true"
        />
      </div>
    </div>

    <preview-status class="mobile-transport__preview" />
    <fade-status class="mobile-transport__preview" />
    <div class="mobile-transport__seek-row">
      <!-- See RadioLiveStatus.vue: radio replaces the whole bar rather
       - than showing one with nothing to represent, buffering state
       - included, in one row that never changes height. -->
      <div v-if="playbackStore.radioStation" class="mobile-transport__live">
        <radio-live-status />
      </div>
      <template v-else>
        <span
          class="text-body-small text-medium-emphasis mobile-transport__time mobile-transport__time--start"
        >
          {{ formatTime(seekPreviewPosition ?? playbackStore.localPosition) }}
        </span>
        <song-waveform
          :model-value="seekPreviewPosition ?? playbackStore.localPosition"
          :duration="playbackStore.duration"
          :buffered="bufferedPosition"
          :disabled="!hasPlayable || !!playbackStore.preview || !!playbackStore.fadingOut"
          :dimmed="!hasPlayable"
          @update:model-value="seekPreviewPosition = $event"
          @end="onSeekEnd"
        />
        <span class="text-body-small text-medium-emphasis mobile-transport__time">{{
          formatTime(playbackStore.duration)
        }}</span>
      </template>
    </div>

    <!-- Left out entirely where this device's own level cannot be changed
     - from here anyway - see volumeControlAvailable. A speaker being cast
     - to keeps its slider either way, that one is set over the network. -->
    <div v-if="volumeControlAvailable && !essential" class="mobile-transport__bottom-row">
      <v-btn
        :icon="volumeIcon"
        :disabled="muteDisabled"
        variant="text"
        density="comfortable"
        size="small"
        @click="toggleMute"
      />
      <touch-volume-slider
        v-if="castVolumeShown"
        :model-value="castVolume ?? 0"
        :max="100"
        :disabled="castVolume == null"
        :aria-label="$t('player.volume')"
        @update:model-value="onDeviceVolumeInput"
        @commit="onDeviceVolumeCommit"
      />
      <v-slider
        v-else
        class="volume-slider-touch"
        :model-value="playbackStore.volume"
        :max="1"
        density="compact"
        hide-details
        :disabled="playbackStore.isCasting"
        @update:model-value="playbackStore.setVolume($event)"
        @touchcancel="endCancelledSliderTouch"
      />
      <span class="text-body-small text-medium-emphasis mobile-transport__volume-value">{{
        volumePercentLabel
      }}</span>
    </div>

    <mobile-device-picker v-if="!essential" v-model="devicePickerOpen" />
  </div>
</template>

<script lang="ts">
import { usePlaybackStore } from '@/stores/playback'
import { useConnectStore } from '@/stores/connect'
import { useAuthStore } from '@/stores/auth'
import { useAutoplayStore } from '@/stores/autoplay'
import { pollingAllowed } from '@/services/connect/pollGate'
import {
  acceptsVolumeReading,
  endVolumeDrag,
  noteVolumeChange,
} from '@/services/connect/volumeGuard'
import { writeDeviceVolume } from '@/services/connect/volumeWrite'
import { endCancelledSliderTouch } from '@/services/sliderTouchCancel'
import { formatTrackTime } from '@/services/trackTime'
import SongWaveform from '@/components/player/SongWaveform.vue'
import PreviewStatus from '@/components/player/PreviewStatus.vue'
import RadioLiveStatus from '@/components/player/RadioLiveStatus.vue'
import FadeStatus from '@/components/player/FadeStatus.vue'
import { getAudioEngine } from '@/services/audioEngine'
import MobileDevicePicker from './MobileDevicePicker.vue'
import TouchVolumeSlider from './TouchVolumeSlider.vue'
import { setVolume, toggleMute as toggleVolumeMute, volumeScope } from '@/services/volumeControl'
import { groupVolumeMixin } from '@/components/player/groupVolumeMixin'
import type { ConnectDeviceRef } from '@/services/connect/types'

export default {
  name: 'MobileTransportControls',
  mixins: [groupVolumeMixin],
  components: {
    SongWaveform,
    RadioLiveStatus,
    FadeStatus,
    MobileDevicePicker,
    TouchVolumeSlider,
    PreviewStatus,
  },
  props: {
    /** Only what is needed while driving: previous, play and next, large,
     * and the position. The phone held sideways in a car mount. */
    essential: {
      type: Boolean,
      default: false,
    },
  },
  data() {
    return {
      devicePickerOpen: false,
      deviceVolume: null as number | null,
      volumePollTimer: null as ReturnType<typeof setInterval> | null,
      // Same purpose as PlayerBar.vue's identical field — decoupled visual
      // drag position vs. the actual seek() round-trip, fired once on
      // release rather than on every drag tick.
      seekPreviewPosition: null as number | null,
      // What to restore to on un-mute — same pair PlayerBar.vue songs, see
      // its own comment.
      volumeBeforeMute: 1,
      deviceVolumeBeforeMute: 50,
      // The master under the finger, shown until it lifts - nothing is sent
      // before then (see onDeviceVolumeInput).
      groupVolumeDraft: null as number | null,
    }
  },
  computed: {
    playbackStore() {
      return usePlaybackStore()
    },
    connectStore() {
      return useConnectStore()
    },
    authStore() {
      return useAuthStore()
    },
    autoplayStore() {
      return useAutoplayStore()
    },
    hasPlayable() {
      return this.playbackStore.currentSong != null || this.playbackStore.radioStation != null
    },
    isRadio() {
      return this.playbackStore.radioStation != null
    },
    // Same reasoning as SeekBar.vue's identical computed: no local buffer
    // to show while casting, which buffers on the device itself. Radio no
    // longer reaches this at all — the template above swaps the whole bar
    // out for the live-elapsed label instead.
    bufferedPosition() {
      if (this.playbackStore.isCasting) return 0
      return this.playbackStore.bufferedPosition
    },
    repeatIcon() {
      return this.playbackStore.repeatMode === 'one' ? 'mdi-repeat-once' : 'mdi-repeat'
    },
    singleActiveTarget() {
      const targets = this.connectStore.activeTargets
      return targets.length === 1 ? targets[0] : null
    },
    singleActiveTargetKey() {
      const target = this.singleActiveTarget
      return target ? `${target.type}:${target.name}` : null
    },
    /** One device's volume, or the master's over several. */
    castVolumeShown(): boolean {
      return !!this.singleActiveTarget || !!this.volumeGroup
    },
    castVolume(): number | null {
      if (this.singleActiveTarget) return this.deviceVolume
      return this.groupVolumeDraft ?? this.groupVolumeLevel
    },
    volumePercentLabel() {
      if (this.castVolumeShown) {
        return this.castVolume == null ? '—' : `${this.castVolume}%`
      }
      return `${Math.round(this.playbackStore.volume * 100)}%`
    },
    volumeIcon() {
      const muted = this.castVolumeShown ? this.castVolume === 0 : this.playbackStore.volume === 0
      return muted ? 'mdi-volume-mute' : 'mdi-volume-high'
    },
    /** Whether there is any volume here worth offering a control for. On a
     * phone the local level cannot be changed from the page at all (the
     * element's volume is read-only there and the Web Audio graph that
     * could do it is deliberately absent, see AudioEngine.canSetVolume) —
     * the system volume buttons own it instead, and a slider that moves
     * without doing anything is worse than none. Casting is unrelated:
     * that level is set on the speakers over the network. */
    volumeControlAvailable() {
      return this.castVolumeShown || getAudioEngine().canSetVolume
    },
    muteDisabled() {
      return this.castVolumeShown ? this.castVolume == null : this.playbackStore.isCasting
    },
    // Pushed reading for push-capable types (Sonos today - see
    // connectStore.isVolumePushCapable()'s own comment), null for
    // everything else (and whenever nothing's pushed a reading yet), which
    // the watcher below simply ignores rather than overwriting a real value
    // with nothing.
    pushedDeviceVolume(): number | null {
      const target = this.singleActiveTarget
      return target ? this.connectStore.pushedVolumeFor(target.type, target.name) : null
    },
  },
  watch: {
    singleActiveTargetKey: {
      immediate: true,
      handler() {
        this.deviceVolume = null
        clearInterval(this.volumePollTimer ?? undefined)
        this.volumePollTimer = null
        // Not just "a target is active": a type without a per-device volume
        // endpoint (see connectStore.isVolumeCapable()) can only ever answer
        // empty — once, let alone every 4s.
        if (
          this.singleActiveTarget &&
          this.connectStore.isVolumeCapable(this.singleActiveTarget.type)
        ) {
          // Still needed for every type, push-capable included: a push
          // channel only ever fires on the *next* change, so the very
          // first paint still needs one real round trip.
          this.fetchDeviceVolume(this.singleActiveTarget)
          if (
            !this.connectStore.isVolumePushCapable(
              this.singleActiveTarget.type,
              this.singleActiveTarget.name,
            )
          ) {
            // Skipped while the window is hidden or the app is being
            // denied by whatever sits in front of the backend — see
            // pollGate.ts. The timer keeps ticking rather than being torn
            // down and rebuilt, so the reading resumes on its own.
            this.volumePollTimer = setInterval(() => {
              if (this.singleActiveTarget && pollingAllowed()) {
                this.fetchDeviceVolume(this.singleActiveTarget)
              }
            }, 4000)
          }
        }
      },
    },
    pushedDeviceVolume(value: number | null) {
      // See services/connect/volumeGuard.ts — a reading must not land on
      // top of a drag in progress.
      const target = this.singleActiveTarget
      if (value != null && target && acceptsVolumeReading(target)) this.deviceVolume = value
    },
  },
  beforeUnmount() {
    clearInterval(this.volumePollTimer ?? undefined)
  },
  methods: {
    endCancelledSliderTouch,
    formatTime(seconds: number): string {
      return formatTrackTime(seconds)
    },
    async fetchDeviceVolume(target: ConnectDeviceRef) {
      // Not even asked for while the user is setting it: the answer would
      // be the value from before their change either way.
      if (!acceptsVolumeReading(target)) return
      const raw = await this.connectStore.getDeviceVolume(target.type, target.name)
      // Checked again on the way back — a drag can start while this is in
      // flight, and this answer predates it.
      if (!acceptsVolumeReading(target)) return
      this.deviceVolume = raw == null ? null : Math.round(raw)
    },
    /**
     * A move under the finger only moves the slider. Nothing is sent until
     * it lifts.
     *
     * The speaker is told once, on release, the way the LAN remote has
     * always done it (an `input` listener that only paints, a `change`
     * listener that sends - see static/remote/js/views/now-playing.js).
     * Sending every frame instead is what all the machinery around this
     * was built to survive: a drag reports ~25 moves, each its own request
     * to a speaker that answers in its own time, so the level it ended up
     * at was whichever one landed last and its readings disagreed with the
     * slider for as long as the backlog took to clear. None of that has to
     * be survived if it is never created. The cost is no live ramp at the
     * speaker while the finger moves, which is the trade the remote makes
     * too.
     */
    onDeviceVolumeInput(value: number) {
      if (this.volumeGroup) {
        this.groupVolumeDraft = Math.round(value)
        return
      }
      const target = this.singleActiveTarget
      if (!target) return
      this.deviceVolume = Math.round(value)
      // A native range has no drag start/end to hold the guard open with,
      // so each move does it: the window outlasts the gap between two
      // moves many times over, and the release restarts it anyway.
      noteVolumeChange(target)
    },
    /** The finger lifted: this is the value the speaker is actually told.
     * Also reached by a drag the browser took away - the synthesised
     * touchend (see sliderTouchCancel.ts) makes Vuetify emit `end` - and by
     * the mute button, neither of which should leave the level unsent. */
    onDeviceVolumeCommit(value: number) {
      if (this.volumeGroup) {
        this.groupVolumeDraft = null
        void setVolume(volumeScope(), Math.round(value))
        return
      }
      const target = this.singleActiveTarget
      if (!target) return
      const rounded = Math.round(value)
      this.deviceVolume = rounded
      endVolumeDrag(target)
      noteVolumeChange(target)
      writeDeviceVolume(target, rounded, (volume) =>
        this.connectStore.setDeviceVolume(target.type, target.name, volume),
      )
    },
    async onSeekEnd(value: number) {
      await this.playbackStore.seek(value)
      this.seekPreviewPosition = null
    },
    toggleMute() {
      // Shared with the desktop bar, so the master's pre-mute level is one
      // value however it was muted.
      if (this.volumeGroup) {
        void toggleVolumeMute()
        return
      }
      if (this.singleActiveTarget) {
        if (this.deviceVolume === 0) {
          this.onDeviceVolumeCommit(this.deviceVolumeBeforeMute || 50)
        } else {
          this.deviceVolumeBeforeMute = this.deviceVolume ?? 50
          this.onDeviceVolumeCommit(0)
        }
        return
      }
      if (this.playbackStore.volume === 0) {
        this.playbackStore.setVolume(this.volumeBeforeMute || 1)
      } else {
        this.volumeBeforeMute = this.playbackStore.volume
        this.playbackStore.setVolume(0)
      }
    },
  },
}
</script>

<style scoped>
.mobile-transport {
  padding: 0 16px calc(6px + env(safe-area-inset-bottom));
}

/* Three columns rather than one centred row of buttons: the cast toggle
 * sits at the end of it, which makes the two sides uneven, and the play
 * button has to stay on the middle of the screen either way. The side
 * columns are minmax(0, 1fr) so they stay exactly equal - a plain 1fr
 * grows for content that does not fit and would take the play button off
 * centre with it. */
.mobile-transport__row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  align-items: center;
  margin-bottom: 4px;
}

/* Both sides hug the play button in the middle, so the gap around it is
 * the same on the left and on the right. */
.mobile-transport__row-side {
  display: flex;
  align-items: center;
  gap: 4px;
}

.mobile-transport__row-side:first-child {
  justify-content: flex-end;
}

/* Seven buttons are a few pixels too wide for a 320px screen, and a
 * Vuetify button is flex-shrink: 0 of its own accord, so the row hung off
 * both ends there instead of tightening up. They may give those pixels up
 * to each other: the icon inside is 24px of the 36, so what is looked at
 * and aimed at survives it. */
.mobile-transport__row-side .v-btn {
  min-width: 0;
  flex-shrink: 1;
}

/* Centred over the waveform it explains. */
.mobile-transport__preview {
  justify-content: center;
  margin-bottom: 8px;
}

/* The position, the waveform and the remaining time on one line. */
.mobile-transport__seek-row {
  display: flex;
  align-items: center;
  margin-bottom: 8px;
  gap: 10px;
}

.mobile-transport__bottom-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.mobile-transport__play-btn :deep(.v-icon) {
  color: rgb(var(--v-theme-background));
}

/* 6ch of tabular digits holds "999:59" - see SeekBar.vue's .seek-bar__time. */
.mobile-transport__time {
  flex: 0 0 6ch;
  font-variant-numeric: tabular-nums;
}

/* Both times sit against the waveform, so the gap beside it stays the
 * same however short the time is. */
.mobile-transport__time--start {
  text-align: right;
}

.mobile-transport__live {
  width: 100%;
  min-height: 24px;
  display: flex;
  align-items: center;
  justify-content: center;
}

.text-right {
  text-align: right;
}

.mobile-transport__volume-value {
  width: 32px;
  text-align: right;
  flex-shrink: 0;
}

/* The one filled button in the row, given room on both sides. 48px rather
 * than size="large"'s 56: at 56 the amber disc all but touched the buttons
 * beside it on a narrow phone. Still a full touch target. */
.mobile-transport__play-btn {
  margin-inline: 8px;
  width: 48px;
  height: 48px;
}

/* Hit at a glance with one thumb from the wheel: three big targets with
 * clear gaps between them instead of seven small ones. */
.mobile-transport--essential .mobile-transport__row {
  margin-bottom: 8px;
}

.mobile-transport--essential .mobile-transport__row-side .v-btn {
  width: 64px;
  height: 64px;
  flex-shrink: 0;
}

.mobile-transport--essential .mobile-transport__row-side .v-btn :deep(.v-icon) {
  font-size: 40px;
}

.mobile-transport--essential .mobile-transport__play-btn {
  margin-inline: 24px;
  width: 72px;
  height: 72px;
}

.mobile-transport--essential .mobile-transport__play-btn :deep(.v-icon) {
  font-size: 44px;
}
</style>
