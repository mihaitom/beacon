# Plan: Tauri v2 proof of concept (desktop, iOS and Android)

Status: planned 2026-12-17, to be started the week after. Nothing built yet.
Branch when it starts: `feature/tauri-poc`, code under `tauri/`, Electron
stays untouched beside it.

## What it is for

The goal is a measured yes or no per platform, not a product. Three questions:

- **Desktop:** is Tauri a lighter shell than Electron without losing
  playback? Smaller installers and less memory over hours of playback are
  the gain; the cost is three web engines instead of one.
- **iOS:** does a native shell, sideloaded without the App Store, fix what
  the home screen web app cannot: playback stopping at the next song while
  the phone is locked (`docs/investigations/` has the case), and silence
  after pause and play from the lock screen.
- **Android:** is an APK worth having next to the web app? The known web
  app problems are all on the iPhone, so first find out whether the web app
  on Android plays through in the background; if it does, an APK is mostly
  convenience.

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
- Sideloading iOS without jailbreak, as of 2026-12 (from blogs, not checked
  against Apple's documentation):
  - SideStore / AltStore Classic, worldwide: the user signs the `.ipa`
    with their own Apple ID. Free Apple ID means re-signing every 7 days and
    at most 3 apps. The project needs no developer account.
  - AltStore PAL (EU, reportedly Japan and Brazil): no 7 days, but a paid
    developer account and Apple's notarization.
  - App Store / TestFlight remain possible; self-hosted music clients are
    allowed there.
- Building for iOS needs Xcode, so macOS. There is no Mac here. Options:
  a macOS VM (OSX-KVM runs on Linux; Apple's licence allows macOS only on
  Apple hardware, and Xcode in a VM is slow) or GitHub Actions macOS runners
  (free for public repositories, slow round trips).

- Android: Tauri v2 builds an APK from the same project, on Linux (Android
  SDK and NDK, no Mac). The Android web view is Chromium, so formats, Web
  Audio and Butterchurn should behave as in Electron. An APK can be offered
  as a download next to the desktop installers.
  - A web view in the background is throttled or ended by Android. Reliable
    playback with the screen off needs a foreground service with a media
    notification, which Tauri does not provide: a small Kotlin plugin,
    possibly with a native player (Media3/ExoPlayer).
  - Google announced developer verification for apps on certified devices,
    also outside the Play Store: some countries from 2026, worldwide from
    2027, with a way around it for experienced users. Not checked in
    detail; settle before publishing an APK.

## Phase 0 - setup (about 1-2 h)

- Rust toolchain and Tauri CLI v2; on Linux webkit2gtk-4.1 and the
  GStreamer plugins; Android SDK and NDK.
- Decide the Mac question: VM on the workstation or the server, or CI.

## Phase 1 - shared shell (about half a day)

- The Tauri project loads the existing renderer build. Build it into its
  own folder, never over `out/` while a dev session is running.
- A layer that provides `window.api` over `invoke()`: secureStorage
  (keyring plugin), appConfig, appLifecycle, appLog. The renderer stays
  unchanged.
- Updater and taskbar buttons are left out on purpose.

## Phase 2 - desktop (about half a day to a day)

- connect as a sidecar, port and token the way the Electron main does it.
- Checklist on Linux, Windows, and macOS if a Mac is available:
  - FLAC, Opus, MP3, AAC/ALAC play
  - gapless and crossfade, seek in transcodes
  - Butterchurn frame rate against Electron
  - media keys and the system's media controls
  - installer size, and memory after an hour of playback, against Electron
- Stop criterion: if Linux fails on formats or Web Audio, the desktop
  answer is no.

## Phase 3 - iOS step 1: web view shell (about half a day plus the Mac setup)

- Tauri's iOS target with `UIBackgroundModes: audio` and an audio session
  in the `playback` category.
- The app talks to connect on the server, as the web app does; no sidecar.
- Installed on one's own iPhone through SideStore with a free Apple ID.
- Measure: locked across several song changes, pause and play from the
  lock screen, sound after 30 minutes in the background.

## Phase 4 - iOS step 2: native player (only if step 1 fails, about 2-3 days)

- A Swift plugin around `AVQueuePlayer`: set the queue, play, pause, seek,
  next, position reported back to the app.
- Lock screen controls through `MPNowPlayingInfoCenter`.
- Write down what is lost on the phone then: crossfade, local mix and the
  visualizer would bypass the Web Audio engine. Casting is not affected.

## Phase 5 - Android (about half a day, plus 1-2 days for the service)

Needs no Mac, so it can run before or alongside the iOS phases.

- First, without Tauri: does the web app on Android keep playing with the
  screen off across several song changes and 30 minutes? The answer sets
  how much an APK is worth.
- Tauri's Android target with the shared shell, talking to connect on the
  server, installed as an APK.
- Same measurements as iOS step 1. If the web view is stopped in the
  background: a Kotlin plugin with a foreground service and a media
  notification, and if that is not enough, a native player as in phase 4.

## Wrapping up (about 1-2 h)

- The result as an entry in `docs/investigations/`, including the ways
  ruled out, and a decision: continue or leave it.

## Estimate

Phases 0 to 3 about two working days, with phase 4 about four to five.
Android adds about half a day, or two to three days with the foreground
service. The bottleneck is device testing and the Mac, not the code: every
iOS round needs a build on macOS and an install through SideStore on the
phone; Android rounds stay on this machine.
