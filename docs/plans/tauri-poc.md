# Plan: Tauri v2 on the desktop, native shells on the phone

Status: planned 2026-12-17, nothing built yet. Branch when it starts:
`feature/tauri-poc`, code under `tauri/`, Electron stays untouched beside
it.

## What it is for

The goal is a measured yes or no per platform, not a product. Two questions:

- **Desktop:** is Tauri a lighter shell than Electron without losing
  playback? Smaller installers and less memory over hours of playback are
  the gain; the cost is three web engines instead of one.
- **Phone:** is a native app worth having next to the web app, above all for
  playback with the screen off and the lock screen controls?

Tauri is only the answer for the desktop. On the phone the shape that fits
Beacon is a thin native shell whose web view loads the server's own UI and
hands playback to the platform's player (see "Android" below); Tauri adds
nothing there, because the page comes from the server and the audio does
not run in the web view.

## What we know going in

- Tauri uses the system web view: WebView2 (Chromium) on Windows,
  WKWebView (Safari's engine) on macOS, WebKitGTK on Linux. Windows is
  expected to just work; **Linux and macOS decide**.
  - macOS would get every WebKit quirk the Safari path already handles
    (transcodes over HLS, seek only after `canplay`). The Electron app on
    macOS does not have them today.
  - Linux plays audio through GStreamer: which formats play depends on the
    plugins the user has installed. Web Audio (gapless, crossfade, local
    mix), WebGL (Butterchurn) and the media keys (MPRIS from
    `mediaSession.ts`) are unknown there.
- The bridge is thin: `secureStorage`, `appConfig`, `appLifecycle`,
  `appLog`, `updater`, `taskbar` in `src/preload/index.ts`. All but the
  Windows taskbar buttons have a Tauri plugin counterpart; those would need
  Rust against the Windows API.
- The installers carry connect and the bundled ffmpeg either way, so the
  size gain is only Chromium's share.
- Windows and macOS are tested in VMs, Linux natively. macOS runs as
  OSX-KVM (Apple's licence allows macOS only on Apple hardware; a VM is
  slow). GitHub Actions macOS runners are the fallback for builds, not for
  listening.
- No GPU passthrough into the VMs. With a single GPU the host loses its
  display while the VM runs, IOMMU has to be switched on first, and macOS
  has no drivers for current AMD cards (support ended with RDNA2) nor for
  any NVIDIA card newer than Pascal (last driver for macOS 10.13) - so
  passthrough would help Windows at most. It is not needed there: WebView2
  is Chromium, the engine Electron already renders Butterchurn with. The
  frame rate that is actually in question is WebKitGTK's, and that is
  measured natively on Linux with the real GPU. In the macOS VM Butterchurn
  is only checked for running at all.

## Phase 0 - setup (about 1-2 h, plus the macOS VM)

- Rust toolchain and Tauri CLI v2; on Linux webkit2gtk-4.1 and the
  GStreamer plugins.
- Windows and macOS VMs with audio passed through, so playback can be
  heard, not only seen.

## Phase 1 - Tauri shell (about half a day)

- The Tauri project loads the existing renderer build. Build it into its
  own folder, never over `out/` while a dev session is running.
- A layer that provides `window.api` over `invoke()`: secureStorage
  (keyring plugin), appConfig, appLifecycle, appLog. The renderer stays
  unchanged.
- Updater and taskbar buttons are left out on purpose.

## Phase 2 - desktop measurements (about half a day to a day)

- connect as a sidecar, port and token the way the Electron main does it.
- Checklist on Linux, Windows (VM) and macOS (VM):
  - FLAC, Opus, MP3, AAC/ALAC play
  - gapless and crossfade, seek in transcodes
  - Butterchurn frame rate against Electron, on Linux; in the VMs only
    whether it runs
  - media keys and the system's media controls
  - installer size, and memory after an hour of playback, against Electron
- Stop criterion: if Linux fails on formats or Web Audio, the desktop
  answer is no.

## Android

A fork, [ugurcana/beacon](https://github.com/ugurcana/beacon), already
ships an Android app (`android/`, since its 1.14.9, signed APKs in its
releases). Read so far: its file list, `android/README.md`, the manifest,
two of its investigation entries; not the code itself. What it does:

- A Kotlin app, no Tauri. A web view loads the server's own web UI, so the
  app carries neither the frontend nor connect, and UI updates come with
  the server.
- Playback is native: ExoPlayer (Media3) in a `MediaSessionService`, so the
  notification, lock screen, Bluetooth buttons, audio focus and screen-off
  playback are Android's. The page keeps the queue and gets every button as
  an event through a JavaScript interface (`BeaconAndroid`).
- In the renderer: `services/playbackEngine.ts` as the common shape,
  `nativeAudioEngine.ts` beside `audioEngine.ts`, `platform.ts`,
  `nativeHttp.ts`, a larger `mediaSession.ts`, and changes in the playback
  stores (`transport.ts`, `lifecycle.ts`, `local.ts`, `radio.ts`).
- Left out on purpose: crossfade and gapless (local mix off in the app),
  equalizer, offline, Android Auto.
- Learned there: with the screen off, Android throttles the page's timers
  and holds back the answers to its network requests. Whatever has to stay
  current in the background goes through the app instead (native GETs,
  ticks from the native player).

Steps:

1. Read the fork's Android code and its renderer changes in full. Its
   frontend diff is mixed with features of its own (radio groups, Deezer
   covers, ...), 192 files against `main`; only the Android part is of
   interest.
2. Build the APK ourselves from that code, with our own key. Its published
   APK is signed by its author and not reviewed by us.
3. Decide how it would come in: ask the author for a pull request of the
   Android part, or take it out ourselves.
4. Weigh the cost: a second playback path that every future playback
   feature has to think of, and crossfade/gapless missing on the phone.

Also settle before publishing an APK: Google announced developer
verification for apps on certified devices, also outside the Play Store
(some countries from 2026, worldwide from 2027, with a way around it for
experienced users). Not checked in detail.

### Testing without a device at hand

Real devices are only available now and then, for a few minutes. So:

- Develop and check almost everything in the emulator. Doze and background
  killing can be forced through `adb` (`adb shell dumpsys deviceidle
  force-idle`), which shows whether playback survives. A real device then
  only confirms; vendors (Samsung, Xiaomi, ...) add their own killing, so it
  is still needed once.
- The test build logs for itself: when it went to the background, whether
  each song change happened, when sound stopped, sent to connect's log.
  Install it, let it be used normally, read the logs afterwards. No one has
  to run a test.
- First check, needing no code at all: does the web app in the phone's
  browser keep playing with the screen off across several song changes and
  30 minutes? If yes, an app is mostly convenience.

## Wrapping up (about 1-2 h)

- The result as an entry in `docs/investigations/`, including the ways
  ruled out, and a decision per platform: continue or leave it.

## Estimate

Desktop (phases 0 to 2): about one and a half working days, plus the time
the VMs take to set up. Android: reading and building the fork's app
about a day; taking it in depends on step 3. The bottleneck is device
testing, not the code.

## Later: iOS

Deferred 2026-12-17 for lack of an iOS test device. A company-managed
(MDM) iPhone does not count as one: MDM can block Developer Mode and VPN
profiles, sees installed apps, and its settings would muddy the
measurement. What it would answer: does a native app fix what the home
screen web app cannot, the stop at the next song while locked and the
silence after pause and play from the lock screen.

- Same shape as Android, no Tauri: a Swift app whose WKWebView loads the
  server's UI, with `UIBackgroundModes: audio`, an audio session in the
  `playback` category, and playback through `AVQueuePlayer` with lock
  screen controls through `MPNowPlayingInfoCenter`. The renderer side would
  reuse the Android work's `playbackEngine.ts`.
- Building needs Xcode, so the macOS VM from phase 0.
- Sideloading without jailbreak, as of 2026-12 (from blogs, not checked
  against Apple's documentation):
  - SideStore / AltStore Classic, worldwide: the user signs the `.ipa`
    with their own Apple ID. Free Apple ID means re-signing every 7 days and
    at most 3 apps. The project needs no developer account.
  - AltStore PAL (EU, reportedly Japan and Brazil): no 7 days, but a paid
    developer account and Apple's notarization.
  - App Store / TestFlight remain possible; self-hosted music clients are
    allowed there.
- Distribution: an `.ipa` as a release asset plus an AltStore-format
  source file (JSON with name, version and the `.ipa` link) in the repo.
  AltStore, SideStore, LiveContainer, Feather and others read that format,
  so one file serves them all.
