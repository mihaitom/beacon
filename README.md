<p align="center">
  <img src="src/renderer/public/favicon.ico" width="72" height="72" alt="Beacon icon: a lighthouse">
</p>

# Beacon

> A self-hosted music client for Navidrome, Subsonic / OpenSubsonic, Jellyfin and Plex - with built-in casting to Sonos, AirPlay, Chromecast, and DLNA/UPnP devices.

<p align="center"><sub>Yes, that's just <code>mdi-lighthouse-on</code> tinted amber. I write backend code for a living, not logos. This is as good as the branding gets.</sub></p>

<p align="center">
  <a href="https://github.com/mihaitom/beacon/actions/workflows/test-python.yml"><img src="https://img.shields.io/github/actions/workflow/status/mihaitom/beacon/test-python.yml?branch=main&style=flat-square&label=backend%20tests" alt="Backend tests"></a>
  <a href="https://codecov.io/gh/mihaitom/beacon?flags%5B0%5D=backend"><img src="https://img.shields.io/codecov/c/github/mihaitom/beacon?flag=backend&style=flat-square&label=backend%20coverage" alt="Backend coverage"></a>
  <a href="https://github.com/mihaitom/beacon/actions/workflows/test-frontend.yml"><img src="https://img.shields.io/github/actions/workflow/status/mihaitom/beacon/test-frontend.yml?branch=main&style=flat-square&label=frontend%20tests" alt="Frontend tests"></a>
  <a href="https://codecov.io/gh/mihaitom/beacon?flags%5B0%5D=frontend"><img src="https://img.shields.io/codecov/c/github/mihaitom/beacon?flag=frontend&style=flat-square&label=frontend%20coverage" alt="Frontend coverage"></a>
  <a href="https://github.com/mihaitom/beacon/actions/workflows/test-library.yml"><img src="https://img.shields.io/github/actions/workflow/status/mihaitom/beacon/test-library.yml?branch=main&style=flat-square&label=library%20tests" alt="Library tests"></a>
  <a href="https://codecov.io/gh/mihaitom/beacon?flags%5B0%5D=library"><img src="https://img.shields.io/codecov/c/github/mihaitom/beacon?flag=library&style=flat-square&label=library%20coverage" alt="Library coverage"></a>
  <a href="https://github.com/mihaitom/beacon/commits/main"><img src="https://img.shields.io/github/last-commit/mihaitom/beacon?style=flat-square&color=blue" alt="Last commit"></a>
  <a href="https://github.com/mihaitom/beacon/blob/main/LICENSE"><img src="https://img.shields.io/github/license/mihaitom/beacon?style=flat-square" alt="License"></a>
</p>

> **Development note:** This project is developed with AI assistance, and is covered by an extensive automated test suite. Issue reports are welcome.

---

## Screenshots

<p align="center">
  <img src="docs/screenshots/home.webp" width="800" alt="Home view">
  <br><em>Home</em>
</p>
<p align="center">
  <img src="docs/screenshots/now-playing.webp" width="800" alt="Fullscreen Now Playing view with lyrics and visualizer">
  <br><em>Now Playing</em>
</p>
<p align="center">
  <img src="docs/screenshots/artist.webp" width="800" alt="Artist page with a Fanart.tv background, the artist's albums and most played songs">
  <br><em>Artist</em>
</p>
<p align="center">
  <img src="docs/screenshots/remote.webp" width="260" alt="Remote Control: controlling Beacon's local playback from a phone">
  <img src="docs/screenshots/mobile-web.webp" width="260" alt="The Docker/web build's responsive mobile UI, open directly on a phone's browser">
  <br><em>Remote Control (Electron) and the responsive mobile web UI (Docker/web)</em>
</p>

---

## Features

**Casting is the point.** Beacon grew around a backend that talks to real speakers on its own, and the rest of the app is built on top of that.

- **Cast to Sonos, AirPlay, Chromecast and DLNA**, to several speakers at once, each with its own volume. Playback carries on with the app closed or the phone locked
- **Gapless playback and crossfades the way a DJ mixes:** tempo matched, beats lined up, the basses swapped on the downbeat, mixed on the server so every speaker hears the same
- **An equalizer for each speaker**, with presets of your own or a headphone profile from AutoEq, so the speaker without bass gets some and the others stay as they are
- **Room lights that play along:** Philips Hue lights flash on the beat and take their colours from the cover or artist picture
- **Party mode:** guests join with a QR code, wish for songs and vote to skip. As an online party, everyone hears the music in their own browser
- **Your phone as a remote** for the desktop app, or as the player itself in the web build
- **Discovery from what you actually play:** Rediscover and Discover shelves, Song and Artist Radio, Autoplay, a playlist builder fed by Deezer, Last.fm or ListenBrainz, two-minute previews of an album or playlist, and an artist's top tracks from Deezer to listen into
- **Music picked by how it sounds,** if you run AudioMuse-AI: radio and Autoplay by sound, a path from one song to another, search by sound or by what the lyrics are about, and mixes by mood
- **A Stats page for your whole listening history:** your year on a record that fills up with your plays, charts for any time, streaks and milestones, with your past from Last.fm or ListenBrainz
- **Internet radio** with a directory to find stations in and a running list of what each one played
- **Navidrome, Subsonic, Jellyfin and Plex, several servers at once:** their music shares one library, search and queue, and a picker sets which servers and libraries are shown. Smart playlists can be built for Navidrome
- **Works behind a login page:** Navidrome and Jellyfin behind Authentik, Authelia, Cloudflare Access or a proxy that asks for a client certificate, set up when signing in
- **External sources:** apps you run yourself bring songs your library does not have, each in a tab of its own, played and cast like everything else. Two examples come with it, one for music folders and one for an archive of live concerts
- **Desktop app and server together:** connect them once and they share your listening history, settings, themes and added servers
- **One Beacon for the household:** every account plays its own music on its own speakers, and an administrator decides who may cast
- **Home Assistant** finds Beacon on your network and gets playback, speakers and your library
- **Your own apps** can read your listening history, statistics, what is playing and its lyrics, and if you allow it steer playback and start music from your library, on a Beacon server or the desktop app

Everything you would expect is here too: a full library with filtering and search, a home page built from your own listening, synced lyrics, a fullscreen Now Playing with artist photos, a visualizer or Milkdrop presets, themes of your own, keyboard shortcuts (press `?` in the app for the list) and a UI in German, English, Spanish, French and Italian.

Each of these in detail, and what works differently on Jellyfin and Plex, is in [What Beacon can do](docs/help/features.md), which the app's help shows too.

---

## Why Beacon?

Beacon grew out of [Feishin Connect](https://github.com/mihaitom/feishin-connect), my own fork of [jeffvli/feishin](https://github.com/jeffvli/feishin) - a general-purpose Electron/React music player - that added a Python casting backend (`connect/`) as a feature bolted onto it (a button in the player bar). That backend, a real self-contained FastAPI service discovering cast devices, streaming to them, and tracking playback state on its own, turned out to be the part worth building on. But building on top of it meant building _around_ Feishin: every change had to fit inside an app and a codebase designed for a different purpose, and that got harder, not easier, the more `connect` grew into its own thing.

Beacon is `connect` as the actual foundation instead of an add-on - a frontend built specifically for it, not retrofitted onto one. Every playback action (local _and_ cast) goes through the same session, the same clock, the same auth token, instead of two loosely-connected halves of an app. The frontend is a from-scratch Vue 3 rebuild rather than carrying along Feishin's inherited React codebase and its full general-purpose feature surface. What that's bought so far: multi-user sessions where independent logins on the same deployment get independent playback to independent devices at the same time, a lyrics/visualizer sync calibrated against each cast device's own real position rather than a fixed guess, a login/session model that treats Jellyfin and Plex as first-class server types instead of an afterthought, and a phone that can either pair up as a dedicated remote for the desktop app or simply _be_ the player itself on the web build.

---

## Docker (recommended)

> **`network_mode: host` is required.** The Connect backend discovers Sonos, AirPlay, Chromecast, and DLNA devices via mDNS/SSDP multicast, which only works when the container shares the host's network stack. Without it, no devices will be found. Host networking is Linux-only - on Mac or Windows, run the backend natively instead.

> [!CAUTION]
> **Not designed to be exposed to the open internet on its own.** This deployment expects an authentication layer in front of it (e.g. Authentik, Authelia, or a reverse proxy with basic auth) if it's reachable from outside your local network. Your media server's own login is not a substitute for that.

```yaml
services:
  beacon:
    container_name: beacon
    image: ghcr.io/mihaitom/beacon:latest
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./data:/data
```

That's it - Beacon asks for your server URL, username, and password on first launch; nothing needs to be pre-configured. See the environment variables below for optional locking, LAN optimization, and SSO scenarios.

**Mount a volume at `/data`**, or everything Beacon remembers is gone with the next update of the container: your listening history, account settings and themes, AirPlay and Hue pairings, API keys, the keys of your own apps, external sources, the connection to a desktop app, added media servers, the casting allow-list, what each radio station played, the stations themselves on Jellyfin and Plex, and the server's log (`logs/connect.log`, two files of 10 MB at most). It also holds the logins of added media servers, so keep it private.

### Beacon's own library (beta)

No media server? Mount your music folder at `/music` (`- /srv/music:/music`, read-only with `:ro` if Beacon should never write to it) and Beacon plays it itself: a **Beacon** tile appears on the login page, and other apps reach it like a Navidrome, with app passwords made in Beacon's settings. The first start writes a setup code to the log for the first account. Measuring loudness and tempo into the tags, duplicates, missing and deleted songs are on its Tools page. See [Beacon's own library](docs/help/guides/own-library.md).

### Environment variables

| Variable                   | Default                | Description                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| -------------------------- | ---------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `WEB_PORT`                 | `7070`                 | Port nginx (the Beacon web UI) listens on. Change if `7070` is already taken on the host.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `PORT`                     | `7071`                 | Port the Connect API (Python backend) listens on. Change if `7071` is already in use - nginx still proxies `/api/` to whatever `PORT` is set to, no other change needed.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| `CONNECT_DATA_DIR`         | `/data` in Docker      | Directory persistent backend files are stored in - AirPlay 2 pairing credentials, the log-level setting, per-account settings, the recommendations cache, the Fanart.tv image cache, the API keys entered in Settings, resolved radio station logos, each account's radio title log, the casting allow-list, and (Jellyfin/Plex sessions only) internet radio stations. Docker already defaults this to `/data`; just mount a volume there. Running from source, it defaults to the per-user data folder (`~/.local/share/beacon-connect` on Linux), never the checkout itself.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `MEDIA_SERVER_CLIENT_CERT` | -                      | Path to a client certificate (PEM) that Beacon presents to the media server, for a reverse proxy in front of it that only lets clients with a certificate through (mTLS, e.g. nginx `ssl_verify_client`, Traefik `clientAuth`, Caddy `client_auth`). Works the same for Navidrome, Jellyfin and Plex. In Docker, mount the file into the container and give its path there. The file may hold the private key as well; otherwise set `MEDIA_SERVER_CLIENT_KEY`. The key must not be password-protected. If the proxy's own certificate comes from a private CA, set `SSL_CERT_FILE` to a bundle with that CA _and_ the usual public ones, since Beacon also reaches lyrics, artwork and radio sites with it. Cast devices that load cover art straight from the server cannot present a certificate: give them an address without mTLS as the internal address on the login page, or they play without a cover.                                                                                                                                                                                                                  |
| `MEDIA_SERVER_CLIENT_KEY`  | -                      | The private key for `MEDIA_SERVER_CLIENT_CERT`, when it is in a separate file.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `SERVER_URL`               | -                      | The server's public-facing identity. Used only for the `SERVER_LOCK` allow-list and to prefill the login screen - never proxied.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `SERVER_LOCK`              | `false`                | When `true`, the login screen shows only username/password - server URL and type are fixed to `SERVER_URL` and `SERVER_TYPE`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `SERVER_TYPE`              | `subsonic`             | What kind of server `SERVER_URL`/`SERVER_LOCK` point at - `subsonic` (covers Navidrome), `jellyfin`, or `plex`. Only meaningful together with `SERVER_LOCK=true`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `LINKED_SERVER_URLS`       | -                      | With `SERVER_LOCK=true`, the addresses (comma-separated) of further media servers that users may add to their library in Settings. Without it a locked Beacon allows none; without `SERVER_LOCK` any server can be added and this is not used.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `LOG_LEVEL`                | -                      | Startup log verbosity - `trace`, `debug`, `info`, `warning`, or `error` (case-insensitive). Prefer the log-level dropdown in Settings instead (same five levels, persisted, in effect immediately, no restart needed) - this is only the fallback for a deployment that never comes up far enough to reach it. `debug` covers Beacon's own code only; `trace` also turns on the third-party libraries underneath it (SoCo, pyatv, `httpx`/`httpcore`, `uvicorn.access`) for SOAP/HTTP-level detail - a lot of output, so reach for it only when actually troubleshooting one of those.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| `COVER_CACHE_MB`           | `128`                  | How much memory (in MB) Beacon may use to keep cover art and artist photos it has already fetched, so a second device, a browser reload or a view you come back to is answered without going to the music server again. Enough for roughly 5,000 albums at the default. Lower it on a small NAS, raise it for a very large library; the cache gives up whatever was looked at longest ago first, so a smaller value costs speed on old covers, never correctness. A value that isn't a number (or a variable left empty) falls back to the default instead of stopping the server, and anything below `1` is treated as `1`. See [Artwork caching](#artwork-caching) below for a recommendation by library size.                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `TRUSTED_PROXIES`          | `127.0.0.1/32,::1/128` | Reverse proxies whose `X-Forwarded-For`/`X-Forwarded-Proto` Beacon believes, as comma-separated addresses or networks. The default is the nginx inside the container. Behind Traefik or another proxy in front of the container, add the address it reaches Beacon from, or every client counts as that proxy. Party mode and desktop pairing act on it, to rate-limit each client by its own address, and so does the cast permission rule for outside the home network. See [Party mode over the internet](docs/help/guides/party-over-the-internet.md#client-addresses).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `LASTFM_API_KEY`           | -                      | A Last.fm application key, which adds Last.fm to the playlist builder: it fills a new playlist from Last.fm (country or global charts, a genre's top tracks, one artist's top tracks, tracks similar to a song of your own, or your own listening history) using the tracks your library actually has. Usually there is no need to set this - the key can be entered in Settings under Services, API keys, instead, which is the only way on a desktop install, and it is stored in `CONNECT_DATA_DIR`. This variable is the equivalent for a Docker deployment that would rather configure it up front; a key entered in Settings takes precedence over it. Request a key at `last.fm/api/account/create`; since 1 December 2026 Last.fm only answers the requests Beacon makes for a key whose account has a Last.fm Pro subscription. The key belongs to the Beacon installation rather than to each listener: one covers everyone using it, who then only enter their own Last.fm username for the history-based playlist. With no key from either source, the builder offers only Deezer and ListenBrainz, which need none. |
| `FANART_API_KEY`           | -                      | A personal Fanart.tv API key. Optional: Beacon ships its own project key, so the artist images work without it. A personal key is sent alongside it and is what Fanart.tv's terms ask each installation for; it can also be entered in Settings under Services, API keys, which takes precedence over this variable.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `AUDIOMUSE_URL`            | -                      | The address of an AudioMuse-AI (3.7.0 or newer) that has analysed the library, for example `http://audiomuse:8000`. With it and `AUDIOMUSE_API_KEY`, Autoplay, Song and Artist Radio pick by sound, song menus offer Discovery Radio and a path to a song, search also finds songs by sound and by lyrics, Home gets mixes by mood and lyric theme, and artist pages show similar-sounding artists; without them everything works as before. See [the FAQ](docs/help/faq/audiomuse.md). Both can be entered in Settings under Services instead, which takes precedence.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `AUDIOMUSE_API_KEY`        | -                      | AudioMuse-AI's `API_TOKEN`, set in its Setup Wizard. See `AUDIOMUSE_URL`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| `LIBRARY_METRICS_PASSWORD` | -                      | Switches on Prometheus metrics for the own library at `/metrics`, with the same names Navidrome uses, so Grafana dashboards made for Navidrome work unchanged. Prometheus signs in with user `beacon` and this password; without it there is no `/metrics`. See [Beacon's own library](docs/help/guides/own-library.md#prometheus-metrics).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `PUID`                     | -                      | With music mounted at `/music`: the user Beacon's own library writes into it as (measured tags, downloads, moved files). Set it to the owner of the music folder (`id -u` on the host) so files keep their owner and permissions count; without it the library writes as root. Connect itself stays root. At start the data folder and the library's files in it (`library*`) are handed to this user, and the `logs` folder to its group. See [Beacon's own library](docs/help/guides/own-library.md).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `PGID`                     | `PUID`                 | The group for `PUID` (`id -g` on the host).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |

### Requirements

- Navidrome, a Subsonic/OpenSubsonic-compatible server, or Jellyfin/Plex (see above for what differs)
- Sonos, AirPlay, Chromecast, and/or DLNA/UPnP devices on the same network as the Docker host, if you want to cast (other subnets and VLANs work too, see [docs/help/guides/networking.md](docs/help/guides/networking.md))
- Docker host on Linux (host networking is Linux-only)

---

## Electron (desktop app)

**Installing on macOS:** the app is not signed with an Apple Developer ID, so the first launch is blocked with "Apple could not verify Beacon is free of malware". Click Done, then open System Settings > Privacy & Security and choose "Open Anyway" next to the Beacon message. If macOS reports the app as damaged instead (versions up to 1.6.0), remove the download quarantine in the terminal: `xattr -dr com.apple.quarantine /Applications/Beacon.app`.

The Connect backend starts and stops automatically alongside the Electron app - no separate Python installation needed in the packaged build. Its port is selected dynamically at startup (from 7071), so it never conflicts with anything else already using that port.

**Development** (Node with pnpm, and Python with [uv](https://docs.astral.sh/uv/) for the backend):

```bash
pnpm install
pnpm run dev   # starts both the Connect backend (uv run python main.py) and Electron
```

**Packaging** (builds the Connect backend into a standalone binary via PyInstaller first, then the Electron app):

```bash
pnpm run package      # installers for the current platform
pnpm run package:dir  # just the unpacked app
```

**ffmpeg** is built and bundled with the app - nothing to install. The build runs as part of every `package`/`publish` script and is skipped when it is already up to date; see [build/ffmpeg/README.md](build/ffmpeg/README.md) for what it needs per platform. Setting `FFMPEG_PATH` points Beacon at your own build instead.

**Persistent backend data** (the same as in Docker's `/data` above) lives in Electron's standard per-user data directory, which survives app updates:

| Platform | Path                                   |
| -------- | -------------------------------------- |
| Windows  | `%APPDATA%\Beacon`                     |
| macOS    | `~/Library/Application Support/Beacon` |
| Linux    | `~/.config/Beacon`                     |

### Web build (no Electron)

```bash
pnpm run build:web   # or vite's own dev server for local development
```

The bare web build talks to a separately-running Connect backend (`cd connect && uv run python main.py`) - see `docker-compose.yaml`'s comments and `connect/.env.example` for the environment variables it reads.

---

## Artwork caching

Cover art is the one thing Beacon asks for by the hundred: a single library view coming to rest can put sixty covers on screen at once, and each of them would otherwise be a request that crosses your reverse proxy twice. Beacon therefore does two things with artwork - it asks for a whole screenful in one request instead of one request per image, and it keeps what it got.

There are three caches, in the order a cover is looked for:

| Cache                        | Size   | Kept for                                           | Adjustable       |
| ---------------------------- | ------ | -------------------------------------------------- | ---------------- |
| Browser, in memory           | 32 MB  | until the tab is closed                            | no               |
| Browser, on disk (IndexedDB) | 250 MB | 30 days                                            | no               |
| Beacon server, in memory     | 128 MB | 30 days (10 minutes for "this album has no cover") | `COVER_CACHE_MB` |

The server cache is shared by everyone using that Beacon instance, so a second person, a second device or a browser reload is answered from it without the music server being asked again. Artwork is requested at four fixed resolutions (64, 160, 320 and 640 pixels) rather than at each place's exact size, so one cover is stored once for a whole group of views instead of separately for each.

### How much memory to give the server cache

Roughly 25 MB holds a thousand albums' covers at the sizes normal browsing asks for. The table below sizes `COVER_CACHE_MB` so that an entire library fits, which is the comfortable case rather than the necessary one:

| Library                  | `COVER_CACHE_MB` |
| ------------------------ | ---------------- |
| up to ~2,000 albums      | `64`             |
| ~2,000 to ~5,000 albums  | `128` (default)  |
| ~5,000 to ~10,000 albums | `256`            |
| larger than that         | `512`            |
| small NAS, memory tight  | `32`             |

Two things to keep in mind when picking a number:

- **Too small only ever costs speed.** Whatever was looked at longest ago is dropped first, and a dropped cover is simply fetched again the next time it is shown. Half of the recommended value is a perfectly reasonable setting; it just means the covers you visit rarely come back over the network.
- **More people does not mean more memory.** A cover is the same picture whoever is logged in, so several people browsing the same library share one set of entries. Only browsing _different_ parts of a large library at the same time widens what has to be held at once.

### Things worth knowing

- **Re-tagged artwork catches up by itself, and does not wait for anything to expire.** A cover art identifier carries the version of the picture behind it: Navidrome does that on its own, and Beacon does the same for Jellyfin and Plex (taking it from the image tag and the artwork path respectively). Replacing a cover therefore produces a _different_ identifier, one no cache has ever seen, so the new picture is fetched the next time it is shown and the old entry is simply never asked for again. The 30 days above are the backstop for the case where that does not hold - a Subsonic-compatible server whose identifiers stay the same across a re-tag - not the mechanism.
- **Switching accounts clears the browser's caches** immediately, both the one in memory and the one on disk - cover identifiers are only unique within one music server.
- **A browser that allows nothing to be stored still works.** In private mode, or with site data blocked, Beacon falls back to its in-memory cache and the one on the Beacon server, and nothing breaks. The desktop app stores its copy like any browser does.
- **Nothing is written that says an image does not exist.** An album without a cover is remembered for the session and on the server for ten minutes, but never on disk, so artwork added by a later library scan shows up rather than being hidden behind a stale "there is none".

---

## Lyrics caching

Looking lyrics up is the most expensive thing Beacon does on someone else's behalf: up to three third-party providers get searched, and each search carries the song's title, artist, album and length off your server. So a lookup is made once and then remembered - by the Beacon server for everyone using it, and by each browser or app for itself.

| Cache                    | Kept for                                   |
| ------------------------ | ------------------------------------------ |
| Beacon server, in memory | 30 days (1 day for "no lyrics found")      |
| Browser/app, on disk     | indefinitely (1 day for "no lyrics found") |

Three things follow from that, all deliberate:

- **A song with no lyrics is remembered too, but only for a day.** It is the most repeated lookup there is, coming back around on every replay, so not remembering it would mean asking three providers again every time. A day, because a song missing from every provider today may well be added tomorrow.
- **A failed lookup is never remembered.** If a provider cannot be reached, Beacon says so rather than answering "this song has no lyrics" - an answer that would otherwise be stored on both sides and outlive the outage by a day.
- **Lyrics found at a provider are re-checked against your own files once a week.** Lyrics tagged into the file itself are always preferred, and someone tagging a library they have already listened to should not have to clear anything for that to take effect.

Where the browser keeps its copy depends on what it allows: normally IndexedDB, otherwise a bounded slice of local storage. Either way it is per account, it survives a restart, and Settings' "clear caches" empties it. If nothing can be stored at all - a browser in private mode, site data blocked - lyrics still work and are still cached by the Beacon server; only the per-device copy is missing.

---

## Navidrome/Jellyfin behind SSO (Authentik etc.)

**Not Plex.** Plex doesn't use a URL you type in at all - the server address comes from Plex's own account-based discovery (`list_resources()`), which already prefers a local, LAN-reachable connection over a remote one when it finds one.

The browser itself is never the problem: it always talks to Beacon's own Connect backend (`services/subsonic/client.ts` proxies every request), never to the media server directly, regardless of SSO. The actual issue is the _Connect backend's own_ outbound requests - if your Navidrome or Jellyfin is protected by an SSO layer (e.g. Authentik forward auth via Traefik/nginx), Connect's requests get intercepted and redirected to the SSO login page too, same as a browser's would be, since Connect only authenticates with your real Navidrome/Jellyfin credentials, not the SSO layer.

Two ways around it, both on Beacon's login page:

- **Through the login page:** an app password, a service token or headers of your own, entered under Advanced when signing in. Add the address where the server is reachable without SSO as the internal address, and the music comes from there. See [A media server behind a login page](docs/help/guides/networking.md#a-media-server-behind-a-login-page).
- **Past it:** enter the address where the server is reachable without SSO, e.g. `http://localhost:4533` on the same host (Docker Compose service names don't resolve with `network_mode: host`), as the server address itself.

**Note:** This isn't needed if the media server is already reachable from wherever you log in (publicly reachable, or on the same network as the browser). In that case, leave the internal-URL variable unset - Beacon just uses whatever URL you log in with.

---

## Help

Everything below is also the app's own help (the `?` in the party dialog, Settings > About Beacon > FAQ), with a search across all of it.

- **Frequently asked questions**, one page per topic: [Casting](docs/help/faq/casting.md), [Playback](docs/help/faq/playback.md), [Transitions](docs/help/faq/transitions.md), [Room lights](docs/help/faq/lights.md), [Equalizer](docs/help/faq/equalizer.md), [Your own apps](docs/help/faq/apps-and-api.md), [External sources](docs/help/faq/external-sources.md), [Formats and converting](docs/help/faq/formats.md), [What the library shows](docs/help/faq/library.md), [Privacy](docs/help/faq/privacy.md), [Reporting a problem](docs/help/faq/reporting.md)
- **Guides**: [Networking](docs/help/guides/networking.md), [Party mode](docs/help/guides/party-mode.md), [Party mode over the internet](docs/help/guides/party-over-the-internet.md), [Home automation](docs/help/guides/home-automation.md), [Desktop app and Beacon server](docs/help/guides/desktop-and-server.md), [Several media servers](docs/help/guides/several-servers.md), [Beacon's own library](docs/help/guides/own-library.md)
- **Background**: [What gets converted, and why](docs/help/reference/transcoding-decisions.md)

---

## Development

Built with Vue 3 (Options API) + Vuetify + Pinia on the frontend, and Python/FastAPI (`connect/`) on the backend. Uses [electron-vite](https://github.com/alex8088/electron-vite) and pnpm.

[CONTRIBUTING.md](CONTRIBUTING.md) has the setup, the checks and the conventions.

## Contributing

Bug reports and fixes are genuinely welcome, above all for servers, speakers and phones I have no way to test here. Beacon is deliberately opinionated about features, so please open an issue and let's talk an idea through before you build it. [CONTRIBUTING.md](CONTRIBUTING.md) says more about both.

## License

[GPL-3.0](LICENSE).
