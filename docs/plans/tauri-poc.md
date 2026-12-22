# Plan: Tauri v2 on the desktop, native shells on the phone

Status: **the desktop part is rejected (2026-12-22)** after phase 0, see
below; the desktop app stays on Electron. The phone part is open, nothing
built yet.

## Decision: no Tauri on the desktop

Hardly any gain, and several drawbacks. Measured on Linux, WebKitGTK (the
engine Tauri uses there) against Electron:

| | WebKitGTK | Electron |
| --- | --- | --- |
| FLAC, MP3, AAC, Opus | play | play |
| ALAC | no | no |
| Transcodes: start and seek | works | works |
| Gapless | no gap | no gap |
| Crossfade | 3.4 s overlap | 3.4 s overlap |
| Butterchurn at 2560x1440 | 60 fps | 60 fps |
| Media keys ("next" tried) | work | work |
| Memory shortly after the start | about 480 MB | about 480 MB |

The memory is a snapshot of a development build, on Linux only. The hour of
playback was not measured: a somewhat better number would not have changed
the decision. Windows and macOS were not measured either.

**For it:** a smaller installer. connect and ffmpeg are about 60 MB packed,
the installers are 146 to 226 MB (2.0.0).

**Against it:**

- No less memory seen, and playback at best as good as today.
- On Linux, playback would depend on the WebKitGTK and the GStreamer plugins
  the system has. Electron brings its own.
- macOS would get Safari's quirks, which the Electron app does not have.
- Updater, taskbar buttons and moving existing installations over would have
  to be built, for the smaller part of the users.

Worth another look only if Electron itself becomes a problem. The desktop
sections below stay as the record of what was planned and measured; phases
1 and 2 were not started.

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

The phone question reaches more people: Beacon is used far more from Docker
than as a desktop app. Its first check needs no code, so it does not wait
for the desktop.

## What counts as a yes on the desktop

Set before measuring, so the result is not argued into shape:

- No step back in playback: every format, gapless, crossfade and seek that
  works in Electron works there too.
- At least 30 % less memory after an hour of playback, summed over all
  processes of the app, connect not counted (it is the same in both).
- Butterchurn at a steady 60 frames per second on the real GPU.

Installer size is no criterion, because the answer is known: connect and
ffmpeg alone are about 60 MB packed, today's installers are 146 to 226 MB
(2.0.0). Smaller is certain, how much is written down along the way.

## What we know going in

- Tauri uses the system web view: WebView2 (Chromium) on Windows,
  WKWebView (Safari's engine) on macOS, WebKitGTK on Linux. Windows is
  expected to just work; **Linux decides first**.
  - macOS would get every WebKit quirk the Safari path already handles
    (transcodes over HLS, seek only after `canplay`). The Electron app on
    macOS does not have them today.
  - Linux plays audio through GStreamer: which formats play depends on the
    plugins the user has installed. The AppImage can carry them
    (`bundleMediaFramework`), a `.deb` has to name them as dependencies.
  - `prefersHls()` stays false there: WebKitGTK reports Apple as its vendor,
    but offers no HLS by default (see phase 0).
- **connect refuses the page's origin.** It allows `null` (Electron's
  `file://`) and `http://localhost`. A Tauri page comes from
  `tauri://localhost` (Linux, macOS) or `http://tauri.localhost`
  (Windows), so those have to be added in `connect/main.py`. Whether
  WKWebView lets such a page fetch from `http://localhost` at all is not
  confirmed.
- **connect does not fit Tauri's sidecar.** `externalBin` takes a single
  file, the PyInstaller build is a folder. It ships as a resource and is
  started from Rust.
- The bridge is thin: `secureStorage`, `appConfig`, `appLifecycle`,
  `appLog`, `updater`, `taskbar` in `src/preload/index.ts`. The Windows
  taskbar buttons would need Rust against the Windows API.

## macOS: built, not judged

No macOS VM. OSX-KVM is x86, the released app is arm64 only: connect and
ffmpeg would have to be built for x64 just for the VM, and what is measured
is a build nobody gets. GitHub Actions' macOS runners show whether it
builds and starts. Sound needs someone with an Apple Silicon Mac; until
then macOS stays "undecided" and keeps Electron.

## Phase 0 - the engine without Tauri (Linux)

WebKitGTK 4.1's own `MiniBrowser` is the engine Tauri uses. It opens
Beacon's web UI, no shell needed:

- `canPlayType` and real playback of FLAC, Opus, MP3, AAC, ALAC
- `navigator.vendor`, and so whether transcodes take the HLS path; seek in
  a transcode
- Web Audio: visualizer, equalizer, gapless and crossfade
- Butterchurn's frame rate against Electron
- MPRIS and media keys

**Stop criterion:** if formats or Web Audio fail here without a fix in
reach, the desktop answer for Linux is no, and phases 1 and 2 are only
worth it if a Windows-only Tauri app would be.

### Results, 2026-12-22

WebKitGTK 2.54.5 against the repo's Electron on the same machine (Arch,
Radeon, 144 Hz), with quiet test tones read back through Web Audio. The app
ran as the web build from the dev server, with a connect, data folder and
library of its own. Nobody listened to music yet.

- **Formats:** WAV, FLAC (also 96 kHz), MP3, AAC, Opus and Vorbis play and
  seek. ALAC does not, and neither does it in Electron. AAC works here
  through `gst-plugins-bad`; a system without that or `gst-libav` was not
  tried.
- **Transcodes** to MP3, AAC and Opus start, seek and start in the middle,
  over the plain stream.
- **HLS** is off in WebKitGTK unless `WEBKIT_GST_ENABLE_HLS_SUPPORT=1` is
  set. Leave it off: with it, single songs play but the mix's live playlist
  stops after about four seconds, so gapless and crossfade break.
- **Gapless and crossfade:** no silence at the song change, the crossfade
  overlaps for 3.4 s in both engines.
- **Butterchurn:** 60 frames per second at 2560x1440 in both, with the
  adaptive resolution off, four demanding presets and a light one.
- **MPRIS:** title, artist and album arrive, "next" comes back to the page.
  Not in a private window.
- **Memory:** no gain seen. About 480 MB (PSS, all processes) for both,
  seconds after a song started, in a development build. MiniBrowser's own
  window is 77 MB of it.
- Now and then the first song stayed silent right after the login, in both
  engines, sometimes with a 410 for the mix. The test signs in and plays
  within two seconds, on an account other windows share; cause not looked
  into.

Not checked: equalizer, radio, an hour of playback, and listening.

**Outcome:** Linux does not fail on the engine, but the reason to switch is
gone: without less memory only the smaller installer is left.

## Phase 1 - Tauri shell (rejected, not started)

- Rust toolchain and Tauri CLI v2.
- The Tauri project loads the existing renderer build. Build it into its
  own folder, never over `out/` while a dev session is running.
- A layer that provides `window.api` over `invoke()`: secureStorage
  (keyring), appConfig, appLifecycle, appLog. The renderer stays unchanged,
  connect gets the origins above.
- connect started from Rust with port, token and data folder the way the
  Electron main does it. A data folder of its own, never the installed
  app's.
- Quitting in the same order as today: the renderer stops the cast, then
  connect ends, then the app. No connect left behind after a crash of the
  shell either; Windows has no SIGTERM for this.
- Updater and taskbar buttons are left out on purpose.

## Phase 2 - desktop measurements (rejected, not started)

- Linux natively, Windows in a VM with audio passed through. connect and
  ffmpeg for Windows come out of the released installer, not from a build
  of our own.
- The phase 0 list again, now in the shell, plus:
  - memory after an hour of playback, against Electron, same songs
  - system media controls and media keys
  - quitting while casting, and killing the shell
  - installer size
- No GPU passthrough into the VM: WebView2 is Chromium, the engine Electron
  already renders Butterchurn with. There it only has to run.

## To answer before a yes becomes a product

Not built in the proof of concept, but a yes is worth nothing without it:

- How an installed Electron app gets to the Tauri one: electron-updater
  fetches from the releases and expects its own installers.
- What happens to the login (`safeStorage`) and to what the page keeps in
  localStorage and IndexedDB: another engine and another origin start
  empty.
- Two shells to maintain while macOS stays on Electron.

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

Also settle before publishing an APK: Google's developer verification for
apps on certified devices, also outside the Play Store. As of Google's blog
post of March 2026: a free account without ID covers up to 20 devices;
unverified apps can still be installed, but only after the user has gone
through a one-time release with a day's wait. A public APK would rather need
the full verification. Dates and requirements not checked further.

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

## Next

The phone's first check: the web app in the phone's browser, screen off, 30
minutes across several songs. Then, depending on it, the fork's Android app.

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
- Building needs Xcode, so a Mac or a macOS runner on GitHub Actions.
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
