import { useAppearanceStore } from '@/stores/appearance'
import { remotePalette } from '@/plugins/theme'
import { defineStore } from 'pinia'
import { watch } from 'vue'
import { useAudioMuseStore } from './audiomuse'
import {
  canSaveServerQueue,
  queueHasSongsFromElsewhere,
  serverQueueLoadState,
} from '@/services/playback/serverQueueSync'
import { homeMixPlaying } from '@/services/library/sonicHome'
import {
  enableRemoteControl,
  disableRemoteControl,
  getRemoteControlStatus,
  sendRemoteKeepalive,
  pushRemoteState,
  respondToRemoteQuery,
  respondToRemoteCommand,
} from '@/services/remoteControl/http'
import { RemoteAgentEventSource } from '@/services/remoteControl/agent'
import {
  handleRemoteCommand,
  resolveRemoteQuery,
  toRemoteSong,
  remoteRadioFaviconUrl,
} from '@/services/remoteControl/commands'
import { MIX_IN_KINDS } from './transitions'
import { usePlaybackStore } from './playback'
import { PLAYBACK_WATCH_DEPTH } from './playback/state'
import { getLocalMix } from '@/services/playback/localMix'
import { useRadioMetadataStore } from './radioMetadata'
import { useConnectStore } from './connect'
import { isBackingOff } from '@/services/connect/pollGate'
import { acceptsVolumeReading } from '@/services/connect/volumeGuard'
import { groupLevel } from '@/services/groupVolume'
import { useGroupVolumeStore } from './groupVolume'
import { knownDeviceVolume, recordDeviceVolume, volumeScope } from '@/services/volumeControl'
import type { ConnectDeviceRef } from '@/services/connect/types'
import { useAuthStore } from './auth'
import { useAutoplayStore } from './autoplay'
import { useLyricsStore } from './lyrics'
import { tabId as partyTabId, usePartyStore } from './party'
import { castTargetLabel, sourceLine } from '@/services/connect/streamInfoLabels'

interface RemoteControlState {
  enabled: boolean
  pin: string | null
  // Only ever populated right after *this* session's own enable() call (or
  // a manual regenerate) — deliberately never re-fetched from /status, to
  // minimize how long the plaintext bearer credential exists in memory.
  // refreshStatus() finding the feature already enabled without a locally
  // known password (e.g. after a renderer reload) surfaces as
  // needsRegenerate below instead of trying to recover it.
  password: string | null
  lanIp: string
  port: number
  needsRegenerate: boolean
  /** How many phones currently hold an open event stream (see
   * routes/remote.py's phone_events()). Shown on the Remote Control
   * button, and watched by the pairing dialog, which closes itself when
   * this goes *up* - a count rather than a "a phone connected" event
   * because the button needs the number anyway, and one source of truth
   * for both is one thing that can be wrong. */
  phoneCount: number
  /** A device key with the control right exists (connect/core/mdns.py's
   * steered_from_outside()). Home automation reaches this app through the
   * same relay as a phone, so the relay runs while either this or
   * `enabled` is on. */
  integration: boolean
}

const KEEPALIVE_INTERVAL_MS = 20_000
const STATE_PUSH_DEBOUNCE_MS = 300
// Matches the app's own volume polling interval — the fallback for
// device types connectStore.isVolumePushCapable() doesn't cover (see
// startDeviceVolumePoll()'s own comment for the push-capable case).
const DEVICE_VOLUME_POLL_INTERVAL_MS = 4_000

let agentSource: RemoteAgentEventSource | null = null
let keepaliveTimer: ReturnType<typeof setInterval> | null = null
let unsubscribePlayback: (() => void) | null = null
let statePushTimer: ReturnType<typeof setTimeout> | null = null
// Set by startStatePush() so startDeviceVolumePoll() below can trigger a
// fresh snapshot push once a poll actually changes the cached value,
// without needing its own separate debounce/push-transport machinery.
let schedulePushSnapshot: (() => void) | null = null
let deviceVolumePollTimer: ReturnType<typeof setInterval> | null = null
// null = either not casting to exactly one device, or the first poll since
// the target changed hasn't resolved yet — see startDeviceVolumePoll().
let deviceVolumeCache: number | null = null

// All of the above (timers, the agent SSE connection, deviceVolumeCache,
// ...) lives outside Pinia's reactive state — see playback.ts's identical
// accept()+invalidate() for the full story on why that's unsafe under
// Vite's partial HMR.
if (import.meta.hot) {
  import.meta.hot.accept(() => {
    import.meta.hot!.invalidate(
      'stores/remoteControl.ts holds singleton state that cannot be safely hot-reloaded',
    )
  })
}

export const useRemoteControlStore = defineStore('remoteControl', {
  state: (): RemoteControlState => ({
    enabled: false,
    pin: null,
    password: null,
    lanIp: '',
    port: 0,
    needsRegenerate: false,
    phoneCount: 0,
    integration: false,
  }),

  getters: {
    /** The address a phone should open/scan — Electron builds ask connect
     * itself for a LAN-reachable address (see connect/core/state.py's
     * get_local_ip()); the web/Docker build has no such backend to ask (its
     * own origin, whatever nginx/domain fronts it, already *is* the address
     * reachable from a phone — see also SettingsView's other window.api
     * branches for the same distinction). Trailing slash is required, not
     * cosmetic — every relative asset reference in index.html resolves
     * against this URL's directory, and routes/remote.py's own redirect from
     * the no-slash form is a fallback for anyone typing it by hand, not
     * something this getter should rely on for its own QR code / copy
     * button. */
    lanUrl(state): string {
      if (window.api) return `http://${state.lanIp}:${state.port}/remote/app/`
      return `${window.location.origin}/remote/app/`
    },
  },

  actions: {
    async enable(): Promise<void> {
      const creds = await enableRemoteControl()
      this.enabled = true
      this.password = creds.password
      this.pin = creds.pin
      this.lanIp = creds.lan_ip
      this.port = creds.port
      this.needsRegenerate = false
      // A new password locks out whatever was paired with the old one (see
      // connect/core/remote.py's enable()), so whoever was counted here is
      // on their way off. The backend says so again as each stream drops.
      this.phoneCount = 0
      this.startRelay()
    },

    async disable(): Promise<void> {
      try {
        await disableRemoteControl()
      } finally {
        this.enabled = false
        this.password = null
        this.pin = null
        this.needsRegenerate = false
        // Nothing can be connected to a feature that is off, and no
        // further count may arrive to say so: the agent stream this one
        // would have come down closes, unless an integration keeps it open.
        this.phoneCount = 0
        this.stopRelayUnlessNeeded()
      }
    },

    /** A device key with the control right steers this window through the
     * relay too (connect/routes/player_desktop.py), so making or revoking
     * one can start or end the need for it. */
    async deviceKeysChanged(): Promise<void> {
      await this.refreshStatus()
      if (!this.integration) this.stopRelayUnlessNeeded()
    },

    /** Sends connect a fresh snapshot soon, for a change no store
     * subscription below sees (party mode's lyrics and backdrop). */
    refreshSnapshot(): void {
      schedulePushSnapshot?.()
    },

    /** Switching one user of the relay off leaves it running for the others
     * (phones, a device key that steers playback, party guests). For the party, only while
     * this window is its host: one another tab took over must stop
     * answering guests and keeping the party alive. */
    stopRelayUnlessNeeded(): void {
      if (this.enabled || this.integration || usePartyStore().hostedHere) {
        // connect cleared its snapshot along with the phone credentials
        // (core/remote.py's disable()), so give it the current one again.
        schedulePushSnapshot?.()
        return
      }
      this.stopRelay()
    },

    /** Called once at app startup (App.vue) — reconciles this store's
     * (freshly-reset) state with connect's actual persisted RemoteState.
     * Needed because connect is a separate long-running process: a plain
     * renderer reload doesn't disable Remote Control server-side, but does
     * reset this Pinia store back to its initial `enabled: false` — without
     * this, the relay (agent SSE, keepalive, state push) would just silently
     * stay down until the user happened to toggle the Settings switch. */
    async refreshStatus(): Promise<void> {
      let status
      try {
        status = await getRemoteControlStatus()
      } catch {
        return // connect not reachable yet — nothing to reconcile
      }
      this.enabled = status.enabled
      this.pin = status.pin
      this.lanIp = status.lan_ip
      this.port = status.port
      this.phoneCount = status.phone_count
      this.integration = status.integration
      if (status.enabled) this.needsRegenerate = !this.password
      if (status.enabled || status.integration) this.startRelay()
    },

    startRelay(): void {
      this.startAgent()
      this.startKeepalive()
      this.startStatePush()
      this.startDeviceVolumePoll()
    },

    stopRelay(): void {
      agentSource?.stop()
      agentSource = null
      if (keepaliveTimer) clearInterval(keepaliveTimer)
      keepaliveTimer = null
      unsubscribePlayback?.()
      unsubscribePlayback = null
      if (statePushTimer) clearTimeout(statePushTimer)
      statePushTimer = null
      schedulePushSnapshot = null
      if (deviceVolumePollTimer) clearInterval(deviceVolumePollTimer)
      deviceVolumePollTimer = null
      deviceVolumeCache = null
    },

    startAgent(): void {
      if (agentSource) return
      const auth = useAuthStore()
      agentSource = new RemoteAgentEventSource(auth.apiUrl, auth.connectToken, auth.sessionId)
      agentSource.onCommand = (message) => {
        // POST /remote/command (routes/remote.py) now blocks the phone's
        // request on this ack instead of returning as soon as it's
        // broadcast — see that endpoint's own comment. handleRemoteCommand
        // itself already swallows the failures worth swallowing (a
        // not-found song, a failed device switch, ...), so `error` here
        // only ever fires for something it didn't anticipate.
        void handleRemoteCommand(message.type, message.payload)
          .then(() => respondToRemoteCommand(message.request_id, { success: true }))
          .catch((error) => {
            console.error('[remoteControl] Failed to handle command:', error)
            return respondToRemoteCommand(message.request_id, { error: String(error) })
          })
      }
      agentSource.onPhoneCount = (count: number) => {
        this.phoneCount = count
      }
      agentSource.onQuery = (message) => {
        void resolveRemoteQuery(message.type, message.payload)
          .then((data) => respondToRemoteQuery(message.request_id, data))
          .catch((error) => console.error('[remoteControl] Failed to answer query:', error))
      }
      agentSource.start()
    },

    startKeepalive(): void {
      if (keepaliveTimer) return
      void sendRemoteKeepalive().catch(() => {})
      keepaliveTimer = setInterval(() => {
        void sendRemoteKeepalive().catch(() => {})
      }, KEEPALIVE_INTERVAL_MS)
    },

    startStatePush(): void {
      // Already running for the other user of the relay: connect may have
      // just dropped its snapshot (a fresh enable() does), so send it again.
      if (unsubscribePlayback) {
        schedulePushSnapshot?.()
        return
      }
      const playback = usePlaybackStore()
      const connect = useConnectStore()
      const autoplay = useAutoplayStore()
      const push = (): void => {
        statePushTimer = null
        const snapshot = {
          playing: playback.isPlaying,
          position: playback.localPosition,
          duration: playback.duration,
          volume: playback.volume,
          shuffle: playback.shuffle,
          repeat: playback.repeatMode,
          autoplay: autoplay.enabled,
          // Same capability gate PlayerBar.vue's own Autoplay button uses
          // (authStore.capabilities.songRadio) — now-playing.js hides its
          // button entirely rather than showing an always-inert one when
          // this is false.
          song_radio_supported: useAuthStore().capabilities.songRadio,
          // The heart on the phone's Now Playing and in its song actions.
          favorites_supported: useAuthStore().capabilities.favorites,
          current_song: playback.currentSong ? toRemoteSong(playback.currentSong) : null,
          // A song picked by hand that fades in over current_song: the
          // countdown of FadeCountdown.vue and FadeStatus.vue.
          fading_in:
            playback.fadingOut?.startsIn != null
              ? {
                  title: playback.queuedSong?.title ?? '',
                  starts_in: playback.fadingOut.startsIn,
                }
              : null,
          // The two ways to mix a song in by hand, null while there is
          // nothing to mix into: how long each takes, and whether a song from
          // the library can be now - see mixInReady() for the queue's own.
          mix_in: playback.mixInAvailable
            ? MIX_IN_KINDS.map((kind) => ({
                kind,
                wait: playback.mixInWait(kind),
                ready: playback.mixInReady(kind),
              }))
            : null,
          radio: playback.radioStation
            ? {
                name: playback.radioStation.name,
                stream_url: playback.radioStation.streamUrl,
                favicon_url: remoteRadioFaviconUrl(
                  playback.radioStation.homePageUrl,
                  120,
                  playback.radioStation.favicon ?? null,
                ),
                // What favicon_url is built from, for an integration to
                // build it with its own key - same pair radio-request sends.
                home_page_url: playback.radioStation.homePageUrl ?? null,
                favicon_hint: playback.radioStation.favicon ?? null,
                // The station's ICY "now playing" tag and whether it is
                // currently stalled — the two things the phone's own
                // now-playing view needs to show a station the way this
                // app does (see RadioLiveStatus.vue and SongInfo.vue).
                // Both null/false rather than absent for a station that
                // reports neither, so the phone never has to tell "no tag"
                // apart from "an older desktop that never sent one".
                now_playing: useRadioMetadataStore().nowPlaying,
                buffering: playback.radioBuffering,
              }
            : null,
          queue: playback.queue.map(toRemoteSong),
          queue_index: playback.heardIndex,
          // Where the queue stands: on the picked song while it waits to fade in.
          queue_position: playback.currentIndex,
          // The song the mix has settled on as the next one, -1 without:
          // it can be neither moved nor removed.
          queue_locked_index: playback.lockedNextIndex,
          // All of them: a very short next song leaves two.
          queue_locked_indexes: playback.lockedIndexes,
          // The queue's save and load buttons, null where the media server
          // keeps no queue.
          server_queue: useAuthStore().capabilities.serverQueue
            ? {
                can_save: canSaveServerQueue(),
                songs_elsewhere: queueHasSongsFromElsewhere(),
                load: serverQueueLoadState(),
              }
            : null,
          // Discovery Radio, "Path to this song" and Home's mixes.
          audiomuse: useAudioMuseStore().available,
          // The mix tile on Home that what plays was started from.
          home_mix: homeMixPlaying(),
          // Queue position -> who wished for it; connect turns this into
          // what party guests see (core/party.py).
          party_requests: usePartyStore().snapshotRequests(),
          // What party guests see behind and beside the song (core/party.py).
          party_backdrop: usePartyStore().backdropSource(),
          party_backdrops: usePartyStore().backdropSources(),
          party_lyrics_key: usePartyStore().sharedLyricsKey(),
          // Tells the phone to ask for the lyrics again.
          lyrics_key: usePartyStore().lyricsKey(),
          // The ReplayGain this window plays the song with, so guests
          // listening along hear it at the same level.
          party_gain: playback.replayGainMultiplier,
          // The mix this window plays with transitions on, so guests
          // listening along hear its crossfades too.
          party_mix: getLocalMix().partyState(),
          // Which window this is, so connect hands guests only the host's
          // view of things (core/party.py's receive_snapshot).
          party_tab: usePartyStore().hostedHere ? partyTabId() : null,
          // Read-only party status for Home Assistant, the one thing about a
          // party that is safe to hand an integration: how many guests are
          // in, how many listen along online, and the online bitrate (0 when
          // off). Never the invite link - see /party-host/status on why.
          party: {
            running: usePartyStore().enabled,
            guests: usePartyStore().guests.length,
            listeners: usePartyStore().listeners,
            listen_kbps: usePartyStore().listenKbps,
          },
          casting: connect.activeTargets,
          // A cast device dropped out on its own and playback can be picked
          // back up. State rather than an event, because this channel only
          // ever pushes snapshots — the phone renders a banner for as long
          // as it stands, the same condition the desktop toast reports once.
          interrupted: playback.castInterrupted,
          // Separate from `volume` (always local) rather than overloading
          // it — mirrors PlayerBar.vue's own two distinct sliders
          // (deviceVolume vs playbackStore.volume) exactly, so the phone
          // can tell "no device volume yet" (still polling) apart from
          // "genuinely 0". With several targets it is the master volume
          // over all of them — see startDeviceVolumePoll().
          device_volume: connect.activeTargets.length > 0 ? deviceVolumeCache : null,
          // How that master moves several speakers, for the cast sheet's
          // switch - see services/groupVolume.ts.
          group_volume_mode: useGroupVolumeStore().mode,
          // What the speakers are being sent, and what it was made from -
          // the two lines the desktop's own cast sheet ends with. Sent as
          // finished text rather than as the raw fields, so the phone's
          // sheet (plain JS, no build step) renders what
          // StreamInfoSection.vue renders instead of formatting a second
          // time; see services/connect/streamInfoLabels.ts. Only while
          // casting: the rest of that panel describes this device's own
          // playback, which is not what the phone's sheet is about.
          // The colours of the theme picked here, so the phone looks like
          // this window (see plugins/theme.ts's remotePalette()).
          theme: remotePalette(useAppearanceStore().$state),
          stream_info:
            connect.isActive && connect.status?.stream_info
              ? {
                  transcoding: connect.status.stream_info.transcoding,
                  target: castTargetLabel(connect.status.stream_info),
                  source: sourceLine(connect.status.stream_info),
                }
              : null,
        }
        void pushRemoteState(snapshot).catch(() => {})
      }
      push() // seed connect's snapshot immediately rather than waiting for the first mutation
      const schedulePush = (): void => {
        if (statePushTimer) return
        statePushTimer = setTimeout(push, STATE_PUSH_DEBOUNCE_MS)
      }
      schedulePushSnapshot = schedulePush
      // Several stores, one debounced push — cast target changes land
      // in connect's own state (status.targets), not playback's, and
      // Autoplay's enabled flag lives in its own dedicated store (see
      // stores/autoplay.ts, toggled from PlayerBar.vue independently of
      // both); without these extra subscriptions, switching devices or
      // toggling Autoplay from the phone would only be reflected back once
      // something else happened to also mutate playback (see playback.ts's
      // connect.$subscribe handler, which *does* cascade indirectly for the
      // connect case, but relying on that would be fragile).
      const unsubFromPlayback = playback.$subscribe(schedulePush, {
        detached: true,
        deep: PLAYBACK_WATCH_DEPTH,
      })
      // A heart set in a pause, on a song of the queue or of a preview.
      const unwatchSongs = watch(
        [() => playback.queueJson, () => playback.currentSong?.starred],
        schedulePush,
      )
      const unsubFromConnect = connect.$subscribe(schedulePush, { detached: true })
      const unsubFromAutoplay = autoplay.$subscribe(schedulePush, { detached: true })
      const unsubFromParty = usePartyStore().$subscribe(schedulePush, { detached: true })
      const unsubFromAppearance = useAppearanceStore().$subscribe(schedulePush, { detached: true })
      const unsubFromGroupVolume = useGroupVolumeStore().$subscribe(schedulePush, {
        detached: true,
      })
      // A new ICY title changes nothing in playback itself.
      const unsubFromRadioMeta = useRadioMetadataStore().$subscribe(schedulePush, {
        detached: true,
      })
      // Another match or a corrected timing, in a pause as well.
      const unsubFromLyrics = useLyricsStore().$subscribe(schedulePush, { detached: true })
      const unsubFromAudioMuse = useAudioMuseStore().$subscribe(schedulePush, { detached: true })
      // What the server holds is known outside any store.
      const unwatchServerQueue = watch(serverQueueLoadState, schedulePush)
      unsubscribePlayback = () => {
        unsubFromPlayback()
        unsubFromAudioMuse()
        unsubFromLyrics()
        unwatchServerQueue()
        unwatchSongs()
        unsubFromConnect()
        unsubFromAutoplay()
        unsubFromParty()
        unsubFromAppearance()
        unsubFromGroupVolume()
        unsubFromRadioMeta()
      }
    },

    /** Polls the single active cast target's volume (if there is exactly
     * one) so the phone's main Now Playing slider can show/control it, the
     * same way PlayerBar.vue's own deviceVolume polling does. For a
     * push-capable type (see connectStore.isVolumePushCapable()) this
     * still ticks on the same interval - it doubles as "notice the target
     * changed", which the push channel alone doesn't tell this loop about
     * - but once a pushed reading actually exists it's used straight from
     * the store instead of a network round trip. Falls back to a real
     * fetch until the first one arrives (push only ever fires on the
     * *next* change, never proactively on claim), so the very first tick for a
     * newly-active push-capable device still costs one request, not zero.
     * With 2+ active targets the reading is the master volume over all
     * of them (see services/volumeControl.ts), the same value the desktop
     * bar's slider shows. */
    startDeviceVolumePoll(): void {
      if (deviceVolumePollTimer) return
      const connect = useConnectStore()
      const readDevice = async (target: ConnectDeviceRef): Promise<number | null> => {
        const pushed = connect.isVolumePushCapable(target.type, target.name)
          ? connect.pushedVolumeFor(target.type, target.name)
          : null
        return pushed ?? (await connect.getDeviceVolume(target.type, target.name))
      }
      const poll = async (): Promise<void> => {
        const targets = connect.activeTargets
        let volume: number | null = null
        if (targets.length === 1) {
          volume = await readDevice(targets[0]!)
        } else if (targets.length > 1) {
          const group = volumeScope().group ?? []
          await Promise.all(
            group.map(async (target) => {
              // Not while it is being set - same rule as every slider.
              if (!acceptsVolumeReading(target)) return
              const reading = await readDevice(target)
              if (reading != null && acceptsVolumeReading(target)) {
                recordDeviceVolume(target, Math.round(reading))
              }
            }),
          )
          volume = groupLevel(group.map(knownDeviceVolume))
        }
        if (volume !== deviceVolumeCache) {
          deviceVolumeCache = volume
          schedulePushSnapshot?.()
        }
      }
      void poll()
      deviceVolumePollTimer = setInterval(() => {
        // isBackingOff() rather than pollGate.ts's full pollingAllowed():
        // the consumer of this reading is the *phone*, so a hidden desktop
        // window is no reason to stop producing it. Being denied by
        // whatever sits in front of the backend is — the reading cannot
        // arrive anyway, and asking keeps the denial alive.
        if (!isBackingOff()) void poll()
      }, DEVICE_VOLUME_POLL_INTERVAL_MS)
    },

    /** Called right after commands.ts successfully applies a phone-initiated
     * device volume change — updates the cache immediately instead of
     * leaving it to startDeviceVolumePoll()'s next tick (up to
     * DEVICE_VOLUME_POLL_INTERVAL_MS away). Without this, the phone's own
     * slider (which stops overriding local drag state the instant it sends
     * the command, see now-playing.js) would get the next pushed snapshot
     * with the *old* cached value and visibly snap back before the poll
     * eventually caught up — the "jitter" this exists to avoid. */
    reportDeviceVolume(volume: number): void {
      deviceVolumeCache = volume
      schedulePushSnapshot?.()
    },
  },
})
