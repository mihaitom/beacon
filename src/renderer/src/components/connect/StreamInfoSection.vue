<template>
  <!-- No icon/button of its own — rendered inline inside
   - ConnectDevicePicker.vue, which the user already opens to pick where
   - the music plays, rather than adding another always-visible affordance
   - somewhere in the app's permanent chrome. Shown whether or not a cast
   - is active: since the quality setting arrived, local playback has a
   - format worth knowing too. -->
  <div v-if="hasStream" class="stream-info-section">
    <div class="eyebrow-label stream-info-heading">{{ $t('connect.streamInfo.title') }}</div>
    <!-- Hidden for a station unless it really is being re-encoded: for
     - every other cast station `transcoding` is true purely as bookkeeping
     - and would claim a conversion that never happens. See
     - hasStreamInfo()'s own comment. -->
    <div v-if="!isRadio || radioReencoded" class="stream-info-row">
      <span class="text-medium-emphasis">{{ $t('connect.streamInfo.transcoding') }}</span>
      <span class="stream-info-value">
        <v-icon
          :icon="transcoding ? 'mdi-cog-sync-outline' : 'mdi-check-circle-outline'"
          :color="transcoding ? 'warning' : 'success'"
          size="small"
        />
        {{ transcoding ? targetLabel : $t('connect.streamInfo.no') }}
      </span>
    </div>
    <!-- Only while something is actually being converted, and only the
     - reasons this build knows a wording for — a key from a newer backend
     - is left out rather than leaking a raw "codec_unknown" into the UI.
     - The full sentences open on a click instead of a hover title, which a
     - touch screen never shows. -->
    <template v-if="reasons.length > 0">
      <button
        type="button"
        class="stream-info-row stream-info-reasons-toggle"
        :aria-expanded="reasonsOpen"
        @click="reasonsOpen = !reasonsOpen"
      >
        <span class="text-medium-emphasis">
          {{ $t('connect.streamInfo.reason', reasons.length) }}
        </span>
        <span class="stream-info-value stream-info-reasons-value">
          <span class="stream-info-reason-list">
            <span v-for="reason in reasons" :key="reason.key" class="stream-info-reason">
              {{ reason.short }}
            </span>
          </span>
          <v-icon :icon="reasonsOpen ? 'mdi-chevron-up' : 'mdi-chevron-down'" size="small" />
        </span>
      </button>
      <v-expand-transition>
        <ul v-if="reasonsOpen" class="stream-info-reason-details text-medium-emphasis">
          <li v-for="reason in reasons" :key="reason.key">{{ reason.text }}</li>
        </ul>
      </v-expand-transition>
    </template>
    <div v-if="sourceLine" class="stream-info-row">
      <span class="text-medium-emphasis">{{ $t('connect.streamInfo.source') }}</span>
      <span>{{ sourceLine }}</span>
    </div>
    <!-- Both of these describe a device pulling a stream from this backend,
     - which is exactly what does not happen for local playback — the
     - browser fetches its own audio and there is no cast connection to
     - report the health of. -->
    <!-- ...and not for a station either: these count connections to
     - connect's own /stream proxy, which a station is not served through.
     - Same reasoning as the transcoding row above. -->
    <template v-if="isCasting && !isRadio">
      <div class="stream-info-row">
        <span class="text-medium-emphasis">{{ $t('connect.streamInfo.connection') }}</span>
        <span class="stream-info-value">
          <v-icon
            :icon="castInfo.active_connections > 0 ? 'mdi-circle' : 'mdi-circle-outline'"
            :color="castInfo.active_connections > 0 ? 'success' : undefined"
            size="10"
          />
          {{
            castInfo.active_connections > 0
              ? $t('connect.streamInfo.connected')
              : $t('connect.streamInfo.idle')
          }}
        </span>
      </div>
      <!-- Only shown once there's something to actually flag — a healthy
       - 0.00s reading on every tick isn't information a casual glance
       - needs, only a real, currently-elevated stall is. See
       - core/loop_health.py's own _STALL_WARN_SECONDS: the same 1.0s
       - threshold that decides whether a stall gets logged there decides
       - whether it's worth surfacing here. -->
      <div v-if="castInfo.loop_lag >= 1.0" class="stream-info-row">
        <span class="text-medium-emphasis">{{ $t('connect.streamInfo.serverLag') }}</span>
        <span class="text-warning stream-info-lag">{{ castInfo.loop_lag.toFixed(1) }}s</span>
      </div>
    </template>
  </div>
</template>

<script lang="ts">
import { useConnectStore } from '@/stores/connect'
import { usePlaybackStore } from '@/stores/playback'
import { useRadioMetadataStore } from '@/stores/radioMetadata'
import type { ConnectStreamInfo } from '@/services/connect/types'
import type { LocalStreamPlan } from '@/services/streamQuality'
import { fetchLocalSourceInfo, type LocalSourceInfo } from '@/services/connect/localStreamInfo'
// Shared with the phone remote's own cast sheet, which is handed these
// lines ready-made in the snapshot - see streamInfoLabels.ts.
import {
  castTargetLabel,
  sourceLine,
  TARGET_LABEL_FOR_CONTENT_TYPE,
} from '@/services/connect/streamInfoLabels'

const FALLBACK_INFO: ConnectStreamInfo = {
  label: '',
  content_type: '',
  transcoding: false,
  source_codec: null,
  source_sample_rate: null,
  source_bit_depth: null,
  source_bitrate_kbps: null,
  source_channels: null,
  target_sample_rate: null,
  target_bit_depth: null,
  target_channels: null,
  target_bitrate_kbps: null,
  transcode_reason: null,
  active_connections: 0,
  loop_lag: 0,
}

const NO_LOCAL_SOURCE: LocalSourceInfo = {
  source_codec: null,
  source_sample_rate: null,
  source_bit_depth: null,
  source_bitrate_kbps: null,
  source_channels: null,
}

// resolve_output_format()'s transcoding tiers only ever produce one of
// these content types (see core/streamer.py) — the copy tier (the only
// non-transcoding case) isn't in here at all, since castTargetLabel below
// is never read while transcoding is false. The mp3 entry carries no
// bitrate because the tier it belongs to can now be reached at several
// (the fallback's fixed 192k, or whatever ceiling the listener set), and a
// hardcoded number would be a guess for all but one of them. Each tier
// reports its own via target_bitrate_kbps instead.
/** Whether this panel has anything to describe at all. Nothing is loaded
 * before the first track, and a radio station has no local stream of ours
 * behind it (the URL is the station's own) — in both cases the panel says
 * nothing rather than describing a stream that isn't there.
 *
 * The radio check applies while casting too, not just locally: /play-url
 * (routes/playback.py) hands the target the station's raw URL directly and
 * leaves `current_output_format` on the generic mp3 fallback purely as
 * bookkeeping, never actually running it through the transcode pipeline
 * that field describes. Without this, the panel reported "transcoding to
 * MP3" for every cast radio station regardless of the quality setting, and
 * a "connected"/lag reading that reflects connections to connect's own
 * /stream proxy, which radio never uses either — none of stream_info means
 * anything here.
 *
 * What radio *does* have to describe is the station itself: what it says
 * it broadcasts, read straight off its own ICY response headers (see
 * connect/core/icy_metadata.py). That is a genuine property of what is
 * playing rather than of a pipeline it never enters, it is the same
 * number locally and while casting, and it is the only thing this panel
 * can say about a station at all — so the section is shown as soon as
 * there is one.
 *
 * The other radio case worth describing is when the device refused the
 * station's own stream and connect fell back to re-encoding it
 * (core/streamer.py's REASON_DEVICE_REJECTED_STREAM) — then there
 * genuinely is a transcode, running through the very pipeline this panel
 * reports on, and hiding it would leave a listener wondering why the
 * station sounds different from the one they picked. Matched on that
 * reason specifically rather than on `transcoding`, which stays true for
 * every cast station purely as the bookkeeping described above; the
 * template gates the transcoding rows on it for the same reason.
 *
 * Exported (not just this component's own `hasStream` computed) so
 * ConnectDevicePicker.vue can decide whether the divider above this
 * section has anything below it to separate from — one answer, asked in
 * two places, rather than two conditions that could quietly drift apart. */
/** The three reasons a station is really being re-encoded rather than
 * passed through: a device refused the raw stream (Beacon re-encodes to
 * rescue the cast), the station is over the cast-quality ceiling and the
 * relay brings it down, or it arrives in a format the relay does not hand
 * out at all — its repertoire is MP3 and AAC, whatever the device itself
 * would have taken — see connect's core/radio_relay.py. Anything else
 * `transcoding` claims for a station is bookkeeping, not a conversion. */
export const RADIO_REENCODED_REASONS = [
  'device_rejected_stream',
  'quality_limit',
  'relay_format_limit',
]

function isRadioReencoded(reason: string | null | undefined): boolean {
  return reason != null && RADIO_REENCODED_REASONS.includes(reason)
}

export function hasStreamInfo(): boolean {
  const playback = usePlaybackStore()
  const radioMeta = useRadioMetadataStore()
  const connect = useConnectStore()
  if (playback.radioStation) {
    if (radioMeta.bitrate !== null || radioMeta.codec !== null) return true
    // Same two places the reason is read from as in the component's own
    // radioReencodeReason(): the cast status while casting, the relay's own
    // report otherwise. A station that says nothing about itself but is
    // being converted still has something worth showing.
    const reason = connect.isActive
      ? connect.status?.stream_info?.transcode_reason
      : radioMeta.relayReason
    return isRadioReencoded(reason)
  }
  return (
    connect.isActive || (playback.currentSong?.id != null && playback.activeLocalStream !== null)
  )
}

export default {
  name: 'StreamInfoSection',
  data() {
    return {
      localSource: NO_LOCAL_SOURCE as LocalSourceInfo,
      reasonsOpen: false,
    }
  },
  computed: {
    connectStore() {
      return useConnectStore()
    },
    playbackStore() {
      return usePlaybackStore()
    },
    radioMeta() {
      return useRadioMetadataStore()
    },
    isCasting(): boolean {
      return this.connectStore.isActive
    },
    isRadio(): boolean {
      return this.playbackStore.radioStation !== null
    },
    /** The one case where a station really is going through the transcode
     * pipeline the rows below describe — see hasStreamInfo()'s own comment
     * for why `transcoding` alone cannot be trusted to say so. */
    radioReencoded(): boolean {
      return isRadioReencoded(this.radioReencodeReason)
    },
    /** Why the current station is being re-encoded, or null while it is
     * passed through. Two sources for the same fact: while casting it comes
     * with the cast status, and locally from the relay's own report in
     * /radio-metadata — local playback has no cast status to read, which is
     * why a station brought down to this device's own ceiling used to show
     * nothing at all here. */
    radioReencodeReason(): string | null {
      if (this.isCasting) return this.connectStore.status?.stream_info?.transcode_reason ?? null
      return this.radioMeta.relayReason
    },
    castInfo(): ConnectStreamInfo {
      return this.connectStore.status?.stream_info ?? FALLBACK_INFO
    },
    /** The track this section is describing — null while nothing is loaded,
     * which is also what stops the local probe from being fetched. */
    currentSongId(): string | null {
      return this.playbackStore.currentSong?.id ?? null
    },
    /** What the running local stream actually is — *not* the setting.
     * Two things separate them, and reading the setting instead got both
     * wrong: a change only applies from the next song start, and the
     * setting is a ceiling, so a track already under it plays untouched
     * (see plan() in services/streamQuality.ts). */
    activePlan(): LocalStreamPlan | null {
      return this.playbackStore.activeLocalStream
    },
    // See hasStreamInfo() above for the actual logic and why it lives
    // there instead of only here.
    hasStream(): boolean {
      return hasStreamInfo()
    },
    transcoding(): boolean {
      if (this.isRadio) return this.radioReencoded
      if (this.isCasting) return this.castInfo.transcoding
      return this.activePlan !== null && this.activePlan.quality.format !== 'original'
    },
    /** What is actually being produced. For a cast that is connect's own
     * decision, reported back; locally it is what this app asked for when
     * it started the track. */
    targetLabel(): string {
      // Named from what the relay reports it is handing out, not assumed:
      // the quality setting can ask for AAC, and a local player can inherit
      // the relay a cast started, so "a station is always MP3 out of the
      // relay" stopped being true.
      if (this.isRadio && !this.isCasting) {
        const { relayBitrate, relayContentType } = this.radioMeta
        const format =
          (relayContentType ? TARGET_LABEL_FOR_CONTENT_TYPE[relayContentType] : null) ?? 'MP3'
        return relayBitrate ? `${format}, ${relayBitrate} kb/s` : format
      }
      if (!this.isCasting) {
        if (!this.activePlan) return ''
        const { format, bitrate } = this.activePlan.quality
        // No bitrate for the lossless rescue Original falls back to (see
        // plan()) — "FLAC, 0 kb/s" would be a number where there is none,
        // and the panel says the same thing about a cast FLAC by leaving
        // it out too.
        return bitrate > 0 ? `${format.toUpperCase()}, ${bitrate} kb/s` : format.toUpperCase()
      }
      return this.castTargetLabel
    },
    // Falls back to the raw content_type for a tier this map doesn't know
    // about, rather than showing nothing. Every tier the app can currently
    // produce is in it.
    //
    // The rate/depth are appended only where they were actually forced away
    // from the source's own (see ConnectStreamInfo.target_sample_rate) —
    // that's the case worth spelling out, since "FLAC" alone reads as an
    // unchanged copy of a FLAC source when it's really a downsampled one.
    castTargetLabel(): string {
      return castTargetLabel(this.castInfo)
    },
    // e.g. "FLAC, 96 kHz / 24-bit, 320 kb/s" — omits whichever parts weren't
    // detected (see OutputFormat's own docstring on why any of them can be
    // null — lossless codecs in particular never report a bitrate) rather
    // than showing a misleading "unknown".
    //
    // Both paths report the same four numbers from the same ffmpeg probe:
    // casting through the session status, local playback through
    // /stream/local/{id}/info. That is the whole reason that endpoint
    // exists — a Song carries neither sample rate nor bit depth.
    sourceLine(): string | null {
      // A station is described by what it says it sends, not by an ffmpeg
      // probe of a file — there is no file, and the fields below stay null
      // for it (see connect/routes/playback.py's radio fallback, which
      // carries a transcode reason and nothing else). Same two numbers
      // whether this device is playing the station or a speaker is.
      if (this.isRadio) {
        const { codec, bitrate } = this.radioMeta
        const parts = [codec, bitrate ? `${bitrate} kb/s` : null].filter(Boolean)
        return parts.length > 0 ? parts.join(', ') : null
      }
      return sourceLine(this.isCasting ? this.castInfo : this.localSource)
    },
    /** Whichever side is playing, why it is being converted — as stable
     * keys, weightiest first, translated below. Casting gets them from
     * connect (see the REASON_* constants in core/streamer.py); local
     * playback decides them client-side, since the decision itself is made
     * there (see plan()). `browser_unsupported` is the one key with no
     * backend counterpart: a cast device's own format limits are a
     * different question, already covered by `device_limit`. */
    reasonKeys(): string[] {
      // A station has its own answer either way round — see
      // radioReencodeReason(), which knows where to read it from.
      if (this.isRadio) return this.radioReencoded ? [this.radioReencodeReason as string] : []
      if (!this.isCasting) return this.activePlan?.reasons ?? []
      if (!this.castInfo.transcoding) return []
      const { transcode_reasons, transcode_reason } = this.castInfo
      return transcode_reasons ?? (transcode_reason ? [transcode_reason] : [])
    },
    /** Each known reason as a couple of words for the row and a sentence
     * for the opened list. A missing short wording falls back to the
     * sentence, so a half-translated locale still says something. */
    reasons(): { key: string; short: string; text: string }[] {
      return this.reasonKeys.flatMap((key) => {
        const textPath = `connect.streamInfo.reasons.${key}`
        if (!this.$te(textPath)) return []
        const text = this.$t(textPath)
        const shortPath = `connect.streamInfo.reasonsShort.${key}`
        return [{ key, text, short: this.$te(shortPath) ? this.$t(shortPath) : text }]
      })
    },
  },
  watch: {
    currentSongId: { handler: 'loadLocalSource', immediate: true },
    isCasting: 'loadLocalSource',
  },
  methods: {
    /** Fetch the probe for the current track, unless casting is doing that
     * job already (its numbers ride along on the session status, with no
     * request of their own).
     *
     * Only ever runs while this section is mounted, i.e. while the picker
     * is actually open — the probe itself is cached backend-side, so
     * reopening the picker mid-track costs a round trip and no ffmpeg. */
    async loadLocalSource(): Promise<void> {
      const songId = this.currentSongId
      if (this.isCasting || !songId) {
        this.localSource = NO_LOCAL_SOURCE
        return
      }
      try {
        const info = await fetchLocalSourceInfo(songId)
        // The track can change while this is in flight; showing the
        // previous one's format under the new one's name would be worse
        // than showing nothing.
        if (this.currentSongId === songId) this.localSource = info
      } catch {
        // An unreachable backend or an unresolvable track leaves the source
        // row hidden. Everything else in the panel is derived locally and
        // stays correct, so there is nothing here worth an error banner.
        if (this.currentSongId === songId) this.localSource = NO_LOCAL_SOURCE
      }
    },
  },
}
</script>

<style scoped>
.stream-info-section {
  padding: 4px 12px 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

/* Reuses ConnectDevicePicker.vue's own .device-group-heading look (an
 * "eyebrow-label" utility class, not scoped, so this just needs the same
 * spacing rather than redeclaring the class itself) — reads as one more
 * section of that card, not a bolted-on second component. */
.stream-info-heading {
  padding: 4px 0 2px;
}

/* A whole row as the button, so the label is part of the target too. */
.stream-info-reasons-toggle {
  align-items: flex-start;
  width: 100%;
  padding: 0;
  border: 0;
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

/* One reason per line, right-aligned like every other value. Its own
 * column rather than a comma list, which wrapped mid-reason at three. */
.stream-info-reasons-value {
  align-items: flex-start;
}

.stream-info-reason-list {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  line-height: 1.3;
  text-align: right;
}

.stream-info-reason-details {
  margin: 0;
  padding-left: 16px;
  font-size: 0.75rem;
  line-height: 1.4;
}

.stream-info-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  font-size: 0.8125rem;
}

/* The right-hand column of a row where a value sits next to its status
 * icon. Replaces the inline flex styling those two rows used to repeat. */
.stream-info-value {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
