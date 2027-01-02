export type DeviceType = 'sonos' | 'chromecast' | 'dlna' | 'airplay'

export interface ConnectDeviceRef {
  name: string
  type: DeviceType
}

// One entry of ConnectStatus.targets below — a ConnectDeviceRef plus
// whatever's currently known about its volume. Kept separate from
// ConnectDeviceRef itself (rather than adding these fields there) since
// that type is also used for staged/requested targets (the device picker,
// PlayRequest) where a volume reading doesn't apply at all.
export interface ConnectStatusTarget extends ConnectDeviceRef {
  // Optional as well as nullable: the backend always sends both (null until
  // something has actually reported a reading — an unclaimed device, or a
  // claimed one whose first reading, device-volume GET or a Sonos
  // RenderingControl push, hasn't landed yet — see connect/routes/upnp.py),
  // but plenty of test fixtures build a target literal from just
  // {name, type} without caring about volume at all; optional lets those
  // keep doing that instead of needing `volume: null, muted: null` padding
  // everywhere. Populated for any device that reports its own volume: a
  // Sonos or DLNA renderer over a RenderingControl subscription, a
  // Chromecast through its own status listener (see
  // connect/core/device_volume.py).
  volume?: number | null
  muted?: boolean | null
  /** Whether this device is currently pushing those readings by itself, so
   * a client can stop asking it every few seconds. Per device rather than
   * per type: whether a DLNA renderer accepts a subscription at all is a
   * fact about that renderer, and a Sonos that refused one is polled like
   * anything else. Absent from an older backend's status, which is read as
   * "no" — polling then continues exactly as it used to. */
  volume_push?: boolean
  /** Whether this device's own reported position is worth watching while a
   * *station* is playing — what the radio visualizer and the cast
   * buffering indicator need (see connect/core/radio_position.py).
   *
   * Answered by the backend, out of the one place that decides it
   * (core/state.py's supports_radio_position). This used to be a list of
   * device types kept here as well, hand-synced with that one and unable
   * to know about its Sonos-while-relayed exception at all, since that
   * depends on the URL the session is dispatching. Absent from an older
   * backend's status, which reads as "no": the visualizer stays off, which
   * is exactly what it does today anyway (see stores/connect.ts's
   * RADIO_VISUALIZER_ENABLED). */
  supports_radio_position?: boolean
  /** Whether a Sonos has repeat on in its own settings, which Beacon offers
   * to turn off (see stores/connect.ts's noticeDeviceRepeat). Null where
   * unknown, absent from an older backend's status. */
  device_repeat?: boolean | null
}

export interface DiscoveredDevice {
  name: string
  // AirPlay-only.
  address?: string
  model?: string
  needs_pairing?: boolean
  /** Beacon holds a pairing for it, which the picker can forget. */
  paired?: boolean
  // DLNA-only.
  location?: string
  // Sonos-only.
  ip?: string
  /** Another account's session holds it. */
  in_use_by_other?: boolean
  in_use_by_name?: string | null
  in_use_by_song?: string | null
}

export interface DiscoverResponse {
  airplay: DiscoveredDevice[]
  chromecast: DiscoveredDevice[]
  dlna: DiscoveredDevice[]
  sonos: DiscoveredDevice[]
}

export interface DeviceInUseError {
  error: 'device_in_use'
  device: ConnectDeviceRef
  owner: string
}

/** A dispatch that reached the device and didn't start playing.
 *
 * `reason` is a stable key from connect/delivery/errors.py's own REASON_*
 * constants, deliberately coarse: a UPnP fault code says which layer
 * refused, not why, and the backend won't invent detail the speaker never
 * gave. `detail` is the library's raw text ("UPnP Error 800 received:
 * from 10.2.2.112") — the technical line under the message, never the
 * message itself. */
export interface DeliveryFailedError {
  error: 'delivery_failed'
  reason:
    | 'rejected'
    | 'busy'
    | 'unreachable'
    | 'needs_pairing'
    | 'station_refused'
    | 'source_failed'
    | 'stream_unreachable'
    | 'unknown'
  /** The speaker's own name, or every name in the group — see that
   * module's device_label() for why a group names all of them. */
  device: string
  detail: string
}

export interface GenericError {
  error: string
}

/** A cast refused by the server's cast policy (see
 * connect/core/cast_permissions.py and docs/plans/cast-permissions.md).
 * `account` is the verified media-server username, or an empty string when
 * it could not be resolved. `outside` is set when the account could cast
 * from the home network, just not from where it is now. */
export interface CastForbiddenError {
  error: 'cast_forbidden'
  account: string
  outside?: boolean
}

export type ConnectError =
  DeviceInUseError | DeliveryFailedError | CastForbiddenError | GenericError

/** Why a sign-in failed, from connect/media/login_errors.py - the reason
 * strings are matched exactly against the `auth.loginFailed.*` i18n keys.
 * Arrives as an HTTP error body, not inside a 200 like the ones above. */
export interface LoginFailedError {
  error: 'login_failed'
  reason:
    | 'rejected'
    | 'forbidden'
    | 'timeout'
    | 'unreachable'
    | 'dns'
    | 'tls'
    | 'invalid_url'
    | 'not_found'
    | 'unexpected_response'
    | 'server_unavailable'
    | 'server_error'
    | 'rate_limited'
    | 'too_many_tries'
    | 'incompatible'
    | 'auth_unsupported'
    | 'quick_connect_disabled'
    | 'login_page'
    | 'access_rejected'
    | 'access_invalid'
    | 'access_needs_https'
    | 'certificate_required'
    | 'certificate_rejected'
    | 'certificate_invalid'
    | 'certificate_password'
    | 'certificate_expired'
    | 'other_account'
    | 'server_not_allowed'
    | 'plex_unconfirmed'
    | 'unknown'
  // Set when the internal address failed, not the one signed in with.
  address?: 'internal'
  detail: string
}

export function isLoginFailedError(value: unknown): value is LoginFailedError {
  return isConnectError(value) && (value as LoginFailedError).error === 'login_failed'
}

export function isConnectError(value: unknown): value is ConnectError {
  return typeof value === 'object' && value !== null && 'error' in value
}

export function isDeviceInUseError(value: unknown): value is DeviceInUseError {
  return isConnectError(value) && (value as DeviceInUseError).error === 'device_in_use'
}

export function isDeliveryFailedError(value: unknown): value is DeliveryFailedError {
  return isConnectError(value) && (value as DeliveryFailedError).error === 'delivery_failed'
}

export function isCastForbiddenError(value: unknown): value is CastForbiddenError {
  return isConnectError(value) && (value as CastForbiddenError).error === 'cast_forbidden'
}

export interface HealthResponse {
  ffmpeg: boolean
  navidrome_configured: boolean
  // Set only when this deployment is locked to one specific server (see
  // connect/routes/devices.py's SERVER_LOCK/SERVER_URL) — ServerLoginView.vue
  // uses this to skip asking for a server URL/type at all, since there's
  // only ever one possible answer.
  server_lock: { url: string; server_type: string } | null
  // Beacon's own library, running beside connect: a fourth kind of server on
  // the login page, signed in to at this address (127.0.0.1, not shown).
  // Absent from an older connect.
  own_library_url?: string | null
  // What the *currently authenticated* session is actually talking to —
  // 'subsonic' | 'jellyfin', or null pre-login. Distinct from server_lock
  // above (only set for a locked deployment, even pre-auth) — this is what
  // an unlocked, multi-server deployment uses to gate Navidrome/Jellyfin-
  // specific UI (see services/capabilities.ts).
  session_server_type: string | null
  // Which Subsonic server it is, as it says itself ("navidrome"); empty
  // where it does not say, null pre-login. Absent from an older connect.
  session_server_software?: string | null
  // Signed in to the library beside this connect, not another Beacon's.
  // Absent from an older connect.
  session_library_beside?: boolean
  // Whether a client certificate may be entered there. Absent from an older
  // connect, which takes none.
  own_certificate?: boolean
  // Whether the account is an administrator, as the address signed in with
  // reports it. Null where it did not say.
  session_is_admin?: boolean | null
}

/** The chosen files as base64: a .p12/.pfx, or certificate and key as PEM. */
export interface CertificateUpload {
  files: string[]
  password: string
}

/** What gets connect past a login page in front of the media server, or a
 * proxy that asks for a client certificate, or both. */
export type LoginAccess = (
  | { kind: 'basic'; username: string; password: string }
  | { kind: 'headers'; headers: Record<string, string> }
  | { kind: 'certificate' }
) & { certificate?: CertificateUpload }

export interface ConfigRequest {
  credential: string
  url: string
  server_type: 'subsonic' | 'jellyfin' | 'plex'
  user_id?: string
  // Plex only — the server's own clientIdentifier (PlexServer.machine_identifier
  // below), needed for playlist writes. Ignored for Subsonic/Jellyfin.
  machine_identifier?: string
  username?: string
  // Plex only, right after a PIN login - lets connect confirm the account
  // name for cast permissions (see connect/routes/devices.py).
  plex_account_token?: string
  // Where connect reaches the server instead of `url`. Left out, the
  // account's earlier choice stays; empty removes it.
  internal_url?: string
  // Entered on the login page, or opened with this device's key or the
  // password (see connect/core/login_access.py). The password is sent for
  // nothing else.
  access?: LoginAccess
  access_key?: string
  password?: string
}

export interface ConfigResponse {
  status: string
  // The key to the account's session, for X-Connect-Session and ?session=.
  session: string
  // The account's internal address, if it has chosen one.
  internal_url?: string
  // Opens the account's access through a login page from this device.
  access_key?: string
}

export interface JellyfinLoginRequest {
  url: string
  username: string
  password: string
  access?: LoginAccess
}

export interface JellyfinLoginResponse {
  token: string
  user_id: string
  access_key?: string
}

export interface JellyfinQuickConnectInitiateRequest {
  url: string
  access?: LoginAccess
}

export interface JellyfinQuickConnectInitiateResponse {
  secret: string
  code: string
}

export interface JellyfinQuickConnectConnectRequest {
  url: string
  secret: string
  access?: LoginAccess
}

export interface JellyfinQuickConnectConnectResponse {
  authenticated: boolean
  // Only present once authenticated is true.
  token?: string
  user_id?: string
  username?: string
  access_key?: string
}

export interface PlexPinInitiateResponse {
  id: number
  code: string
  // Ready-built app.plex.tv/auth link — opened in the system browser (see
  // ServerLoginView.vue), not something the frontend needs to construct
  // itself.
  auth_url: string
}

export interface PlexPinCheckRequest {
  id: number
}

export interface PlexPinCheckResponse {
  authenticated: boolean
  // Both only present once authenticated is true. account_token is the
  // Plex *account* token, not yet a server-scoped one (see
  // PlexServer.token below). username is best-effort — a lookup failure
  // server-side leaves it as an empty string rather than failing the
  // whole login (see connect/routes/plex_auth.py).
  account_token?: string
  username?: string
}

export interface PlexResourcesRequest {
  account_token: string
}

export interface PlexServer {
  name: string
  machine_identifier: string
  url: string
  // Server-scoped token, distinct from the account token that listed it —
  // this is what gets sent to /config, same trust level as Jellyfin's own
  // AccessToken already flowing to the renderer.
  token: string
}

export interface PlexResourcesResponse {
  servers: PlexServer[]
}

export interface StatusSong {
  id: string
  artist: string
  album: string
  cover_art_url: string | null
  duration: number
  title: string
}

// What the backend is actually doing with the current/last-dispatched
// track's audio — see connect/core/streamer.py's OutputFormat and
// resolve_output_format(). Always present (even with nothing ever
// dispatched, it reflects the fallback default) so components can read it
// unconditionally; StreamInfoSection.vue only renders while actually
// casting (see ConnectDevicePicker.vue's own v-if).
export interface ConnectStreamInfo {
  // e.g. "flac (copy)", "flac → flac (resampled for device limit)",
  // "mp3-192k (fallback)" — see resolve_output_format()'s own tiers. Not
  // shown verbatim in the UI (too technical for a casual glance) — used
  // only to derive `transcoding` backend-side.
  label: string
  content_type: string
  // Derived backend-side from `label` (every copy-tier label ends in
  // "(copy)", nothing else does) rather than left for the frontend to
  // pattern-match the label text itself.
  transcoding: boolean
  // The probed source's own numbers — null when nothing has been probed
  // (the fallback default) or when a probe's result was discarded (the
  // ReplayGain-forced-fallback path). Never the *output* format's numbers;
  // for a resampled dispatch this is deliberately the source's original
  // rate/depth, not the capped one, so "96kHz, resampled for this device"
  // can be shown instead of hiding the resample happened. bitrate_kbps is
  // null for lossless codecs (they don't report one) as well as whenever
  // nothing was probed.
  source_codec: string | null
  source_sample_rate: number | null
  source_bit_depth: number | null
  source_bitrate_kbps: number | null
  // How many channels the source carries — null when ffmpeg's probe named
  // a layout connect has no count for. A surround source is the one case
  // where this matters to a listener, since every cast target downmixes it.
  source_channels: number | null
  // The output's own numbers, but *only* where they're forced away from
  // the source's (the tiers that fit a source to a device) — null
  // everywhere else, including every tier that simply keeps whatever the
  // source had. So a non-null value here always means "this specific
  // number changed on the way to the device", which is exactly what's
  // worth showing.
  target_sample_rate: number | null
  target_bit_depth: number | null
  target_channels: number | null
  // The bitrate the output was encoded at, on the tiers that pick one —
  // null wherever the bitrate is simply the source's own. Travels with the
  // format rather than being inferred from the content type: mp3 used to
  // mean "the 192k fallback" and can now also mean a conversion to the
  // formats ticked for a speaker (MP3 320).
  target_bitrate_kbps: number | null
  // Why this track is being transcoded, as a stable key (see
  // connect/core/streamer.py's REASON_* constants) that
  // StreamInfoSection.vue turns into a translated sentence. null on the
  // copy tier, which isn't transcoding, and on the shared fallback default
  // that was never resolved for a particular track.
  transcode_reason: string | null
  // Every reason that on its own rules out the copy, the one above first.
  // Optional only for a connect from before it existed.
  transcode_reasons?: string[]
  // How many cast devices currently have the stream open — 0 while paused
  // or between tracks is normal, not itself a health problem.
  active_connections: number
  // Worst event-loop stall in the last 30s, in seconds — process-wide, see
  // connect/core/loop_health.py. 0 is healthy; anything approaching 1s+ is
  // what a real drop looks like building up to.
  loop_lag: number
}

/** A guest's wish while the host casts, kept by connect rather than by
 * this window (connect/core/party_queue.py) - by its place in the cast
 * queue, which this window's queue mirrors. */
export interface CastPartyRequest {
  id: string
  position: number
  guest_id: string
  guest_name: string
  requested_at: number
  /** See stores/party.ts's PartyRequest.cameAfter. */
  came_after?: string | null
  came_after_copies?: number
}

export interface ConnectStatus {
  current_song: StatusSong | null
  stream_info: ConnectStreamInfo
  // Full queue (already-played history included, not just what's left) and
  // where current_song sits in it — see connect/core/state.py's
  // AppState.queue. Lets every client controlling this session mirror the
  // same queue/now-playing in its own UI, not just whichever one dispatched
  // it — see stores/playback.ts's queue-adoption logic in its
  // connect.$subscribe() handler.
  queue: string[]
  current_song_index: number
  // Standing shuffle/repeat preferences and the unshuffled reference order
  // `queue` was built from — see AppState.shuffle/repeat_mode/
  // original_queue's comments. original_queue matters together with
  // shuffle: it's what stores/playback.ts's toggleShuffle() reverts `queue`
  // to when switching shuffle off, so every client needs the same one, not
  // just the same on/off flag.
  original_queue: string[]
  shuffle: boolean
  repeat_mode: 'off' | 'all' | 'one'
  /** Whether this session tops its own queue up when it runs low — the
   * backend acts on this by itself while casting (see routes/stream.py's
   * _maybe_autoplay_topup), so a client showing its own stored setting
   * instead of this one can show "off" over a queue that is visibly
   * growing. Adopted like shuffle/repeat_mode above. */
  autoplay_enabled: boolean
  /** The newest dispatch the session took; this client numbers its next
   * request above it (services/connect/playback.ts's noteSessionSeq()).
   * Absent from an older connect. */
  play_seq?: number
  /** With transitions on: the song after the current one is settled in the
   * mix - see stores/playback.ts's lockedNextIndex. */
  next_locked: boolean
  /** The songs that holds for, in the order they play: one whose server is
   * away is passed over, and with a very short one the song after it is
   * settled too. Absent from an older connect. */
  locked_song_ids?: string[]
  /** With transitions on: how the songs heard now blend into the next - see
   * stores/playback.ts's upcomingTransition. */
  transitions: MixTransition[]
  /** A preview over the queue (connect/core/mix_cast.py), which the
   * queue fields above do not show: the songs it plays, which of them now,
   * and where the queue's song goes back to. */
  preview: { song_ids: string[]; index: number; resume_at: number } | null
  elapsed: number
  /** Seconds until the song picked by hand, where the queue already stands,
   * fades in over current_song (connect/core/mix_cast.py's fade_to()).
   * Absent from an older connect. */
  starts_in?: number | null
  ended: boolean
  /** Songs begun from the start, seeks and resumes not counted - what tells
   * a repeat-one replay from the same song carrying on. */
  song_starts: number
  /** Whether current_song already counts as played: connect counts a cast
   * itself (connect/core/cast_plays.py). Absent from an older connect, which
   * leaves it to the windows. */
  play_counted?: boolean
  paused: boolean
  radio: { title: string; url: string } | null
  // True only while casting radio to a Chromecast/DLNA target whose own
  // position hasn't shown real movement yet — see
  // connect/core/radio_position.py. False for everything else (local
  // playback, Sonos/AirPlay, a track instead of radio, or nothing
  // playing) — same as before this field existed.
  radio_buffering: boolean
  streaming: boolean
  targets: ConnectStatusTarget[]
  total_songs: number
  // True only on the single status tick right after a takeover displaced
  // this session from its target — see connect/core/session.py's
  // displace_target(). Nothing here acts on it any more: a cast ending
  // never starts local playback by itself now, so "the user didn't ask to
  // stop casting" no longer needs telling apart (see
  // prepareLocalPlayback() in stores/playback.ts).
  displaced: boolean
  /** Set only on the single status tick fired when a device reported, on
   * its own event channel, that what it was given isn't playing and
   * Beacon had nothing left to try (see connect/routes/upnp.py). The one
   * failure with no request to answer — everything else surfaces as the
   * error body of whatever call caused it. Same shape as
   * DeliveryFailedError so it reads the same way. */
  delivery_error: DeliveryFailedError | null
  /** On a single broadcast: a linked media server that is off, or no longer
   * takes the login, and whose songs the queue goes past. */
  skipped_server?: { key: string; state: 'unreachable' | 'sign_in' | 'unknown' } | null
  /** Only in the party host's cast session, while connect holds the
   * wishes (see stores/party.ts's castRequests). */
  party_requests?: CastPartyRequest[]
  // True only on the single status tick fired when a cast device dropped its
  // connection and never came back — see connect/routes/stream.py's
  // _mark_disconnected_if_not_reconnected(). Distinct from `displaced`: this
  // one means nobody asked for the stop at all, which is why the frontend
  // offers to pick playback back up rather than deciding for the user.
  interrupted: boolean
  // True only on the single status tick fired when a station was given up
  // on because nothing had been listening to it for a minute and a half —
  // see connect/core/session.py's _radio_relay_orphaned(). Unread here for
  // the same reason as `displaced` above. Not `interrupted` either, whose
  // resume offer would have nothing left to act on.
  orphaned: boolean
}

// One GET /visualizer frame — see connect/core/audio_analysis.py. Only ever
// arrives while casting to a target analyzable at all (Sonos/DLNA/
// Chromecast/AirPlay for a queued track; radio too, while relayed through
// Beacon's own backend — see core/audio_analysis.py's own module
// docstring); NowPlayingView.vue's 'cast' mode is the only consumer.
export interface VisualizerFrame {
  bands: number[]
  /** Base64 of the frame's raw samples, as getByteTimeDomainData() would
   * give them - only on a connection that asked for it (Milkdrop). */
  waveform?: string
  // Debug-overlay data (VisualizerDebugOverlay.vue, gated on the account's log
  // level being DEBUG/TRACE) — both track and radio casts carry one, see
  // core/audio_analysis.py's AudioAnalyzer.last_release_debug for what
  // these two numbers are and why they're worth comparing. Absent until
  // the analyzer has actually released its first frame.
  debug?: {
    // What the visualizer's own clock believes it's currently showing —
    // seconds since this analyzer run started, not wall-clock time.
    visualizer: number
    // What the general cast-playback clock (the same one behind the
    // ordinary running-time display) believes, re-based to the same zero
    // point as `visualizer` above so the two are directly comparable.
    cast: number
    // Radio-relayed-Sonos only (core/audio_analysis.py's
    // AudioAnalyzer.last_release_lead) — the device-buffering estimate
    // baked into `visualizer` above, and whether it's a live measurement
    // (core/upnp_events.py's ICY round-trip) or still the fixed guess.
    // Absent for everything else: a track, or radio via Chromecast/DLNA/
    // direct-cast Sonos, none of which have a fixed/measured lead concept
    // — see that Python attribute's own docstring for why `visualizer`
    // vs. `cast` alone can't tell the two apart on its own for this one
    // case.
    lead?: {
      seconds: number
      measured: boolean
    }
  }
}

export interface PlayResponse {
  // 'superseded': the backend dropped this dispatch because a later one
  // (higher seq) already won — see routes/playback.py's play_lock/play_seq
  // and playback.ts's dispatchSeq. No stream_url in that case; callers don't
  // need to act on it, since whatever superseded this one already updated
  // state correctly.
  // 'paused': the dispatch was a reservation — the track is loaded and the
  // targets are claimed, but nothing is playing, because the caller asked
  // for that (see PlayOptions.paused and connect/routes/playback.py's
  // PlayRequest.paused). The next /resume is what actually starts it.
  status: 'playing' | 'paused' | 'superseded'
  stream_url?: string
  /** The song was not started but will fade in within the running stream,
   * in so many seconds. */
  fading?: boolean
  starts_in?: number | null
}

/** POST /queue's response — same `superseded` convention as PlayResponse
 * (see routes/playback.py's /queue, sharing session.play_seq's ordering). */
export interface QueueResponse {
  status: 'ok' | 'superseded'
}

export interface PairingStartResponse {
  device_provides_pin: boolean
  name: string
}

/** One /lyrics/search candidate. Connect only lists candidates whose sheet
 * has actual words, so isSync is known for each of them — except one whose
 * sheet could not be fetched during the search, which comes as null
 * ("unknown") and is settled once picked (see stores/lyrics.ts's
 * markCandidateSync). */
export interface LyricSearchResult {
  artist: string
  id: string
  isSync: boolean | null
  /** Timed word by word. Absent from an older connect. */
  hasWords?: boolean
  name: string
  source: string
  score: number
  // Seconds, already normalized across sources (NetEase's own API gives
  // milliseconds — converted backend-side). Absent if a source's API
  // didn't return one for a given result.
  duration: number | null
}

/** /lyrics/auto's best-match result — `lyrics` is one raw string, LRC-
 * formatted when synced lyrics were found, otherwise plain text. Nothing on
 * this response says which — see services/lyrics/parseLrc.ts. */
export interface AutoLyricsResult {
  artist: string
  id: string
  lyrics: string
  name: string
  source: string
  /** Whether a sheet with word times could not be looked for just now. */
  wordsUnknown?: boolean
}

/** How one song blends into the next in a mix (connect's
 * MixEngine.transitions()). In seconds of the song going out: `start` is
 * where the blend - or a beatmix's ease into the next tempo - begins to be
 * heard, `change` where the next song takes over. In seconds of the next
 * song: `end`, where the one going out has faded away. `bpm` is the tempo a
 * beatmix plays at; on a crossfade whose tempos were too far apart for one,
 * `bpm_out` and `bpm` are the two. `no_beatmix` says why a crossfade is not
 * a beatmix (connect's core/transition_planner.py). */
export type NoBeatmixReason =
  | 'no_analysis'
  | 'analysis_late'
  | 'no_beat'
  | 'unsure_beat'
  | 'tempo_apart'
  | 'no_room'
  | 'too_late'

export interface MixTransition {
  song_id: string
  queue_index: number | null
  kind: 'gapless' | 'crossfade' | 'beatmix'
  start: number
  change: number
  bpm: number | null
  bpm_out: number | null
  no_beatmix: NoBeatmixReason | null
  next_song_id: string
  next_queue_index: number | null
  end: number
  /** Stream time of the change, once it is rendered. */
  at?: number | null
  /** The change has been heard. In a local mix told by the tab, see
   * LocalMixPlayer.transitions. */
  passed?: boolean
}
