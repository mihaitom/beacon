---
group: connecting
order: 1
---

# Desktop app and Beacon server

The desktop app brings its own small Beacon backend, so on its own it only
knows what was played on that computer. Connected to a Beacon server of
yours, both show the same listening history on the Stats page and follow the
same settings.

Playing never waits for the server. What you hear while it is away is kept on
the computer and sent when it can be reached again.

<!-- figure desktop-and-server -->

## What is shared

- **Your listening history**, in both directions as far as the Stats page is
  concerned: the desktop app sends its plays and reads the server's, including
  the charts when a time window is picked.
- **Settings that belong to you:** language, equalizer presets and each
  speaker's equalizer and format, gapless and crossfade, table columns, lyrics providers,
  your ListenBrainz name and the like.
- **Your own themes,** though which theme is on stays with each device.
- **Lyrics timing you corrected,** song by song.
- **Which speakers are in use.** A speaker the server or another connected
  desktop app is playing on shows as in use, with the name of whoever is
  listening, and playing to it asks first, as for a speaker in use on the
  same installation. Taking it over stops only that speaker on the other
  side. A desktop app that is closed mid-cast frees its speakers on the
  server after about a minute and a half.
- **The media servers you added,** but not their logins. A server added on the
  Beacon server shows up in the desktop app under Settings > Library, and
  you log in to it there once. If the computer reaches it at another address,
  change the address while logging in. What gets Beacon past a login page in
  front of it, or a client certificate, has to be entered again too, under
  Advanced. Servers added in the desktop app stay on
  the computer.
- **The Fanart and AudioMuse keys,** if you confirmed that when creating the
  key for this device. A key you entered in the desktop app stays in charge, and the
  server's keys stop being used when you disconnect.
- **External sources.** The server's sources show up in the desktop app as
  tabs of their own, and each side then connects to the app itself, so its
  address has to be one the computer can reach too (not a Docker container
  name, for example). Their tokens only come along if you confirmed that when
  creating the key; otherwise enter a source's token in the desktop app, where
  it stays. Only a key made by an administrator also sends the desktop app's
  own sources to the server and lets them be changed from there; with anyone
  else's, the server's sources are changed on the server and the desktop
  app's own stay on the computer. A source at `localhost` is never shared,
  since it means a different machine on each side.

Things that belong to one computer or one installation stay there: audio
quality, this device's own equalizer, Hue lights and casting permissions. Your queue, favourites and playlists already live on your media
server.

## Signing in to the server's own library

If the Beacon server plays your music folder itself, with no Navidrome,
Jellyfin or Plex behind it, the desktop app signs in to it directly: choose
**Beacon** on the login page, enter the server's address, and sign in with
your Beacon user name and password - the same ones as in the browser. Nothing
has to be set up for it on the server first. With **Also share listening
history and settings with this server** ticked, which it is unless you clear
it, the same sign-in also connects the two as described below, without a key.

The desktop app is a player, as it is for a Navidrome: you get the music and
smart playlists, and an administrator can rescan and manage radio stations.
What the library keeps for your account - your password, where you are signed
in, the passwords for other apps and where your plays are scrobbled to - stays
in the browser on the server, as does managing the library itself: its users,
its folders and the tools page. Settings says so at the top, with a link to the
server.

Ten wrong passwords in five minutes, from one address or for one account,
make the server stop checking for a few minutes.

## Connecting

Signed in to the server's own library, the login has done this already if the
box was ticked. The key it made is listed on the server under Settings >
Connections > Apps and devices, named after the computer. It gets
neither the server's Fanart and AudioMuse keys nor the external sources'
tokens: for those, connect with a key as below instead.

With a Navidrome, Jellyfin or Plex behind the server, or to decide what the
device gets:

1. Open Beacon on the server in a browser, signed in with your account, and
   go to Settings > Connections > Apps and devices.
2. Choose **Add** and **Beacon desktop app**, give it a name, decide whether
   this device also gets the server's Fanart and AudioMuse keys and the
   external sources' tokens, and create it. The key is shown once, and changing those decisions takes a new key.
3. In the desktop app, signed in with the same account, go to Settings >
   Connections > Sync with a Beacon server and enter the server's address and
   the key.

The first time, plays already on the computer are sent over, and the server's
settings replace the desktop app's wherever the server has one. A setting only
the desktop app has goes to the server. Settings are only shared when you
signed in on both sides with the name your media server knows you by. Signed
in under another name, such as an email address, the listening history still
connects and the settings stay separate.

A key belongs to exactly one account, and connecting with a key made for a
different account than the one signed in on the desktop is refused. Signed in
with a different account later, the desktop app keeps that account's plays to
itself and Settings says so. Each device should get its own key, so one can be
revoked without touching the others.

## Behind a login

If Beacon sits behind Authentik, Authelia or another forward-auth,
`/device-link/` has to be let through without it, the same way as `/party/` in
[Party mode over the internet](party-over-the-internet.md#example-setups). The
desktop app says so when a login page answers instead of Beacon.

Signed in to the server's own library, the desktop app also needs `/rest/`
and `/library/v1/` let through: the first is the music, the second signing
in, smart playlists and your account. Both check every request themselves.

With Traefik:

```yaml
labels:
  - traefik.http.routers.beacon-device-link.rule=Host(`beacon.example.com`) && (PathPrefix(`/device-link/`) || PathPrefix(`/rest/`) || PathPrefix(`/library/v1/`))
  - traefik.http.routers.beacon-device-link.priority=100
  - traefik.http.routers.beacon-device-link.service=beacon
```

Everything under that path needs a device key, and a key can only reach its
own account, and only what it was made for. Failed attempts are rate limited by
address, which needs `TRUSTED_PROXIES` set as described under
[Client addresses](party-over-the-internet.md#client-addresses).

A server on the internet has to be reached over https. Plain http is only
accepted for addresses on your own network or a private one like Tailscale.

## Disconnecting

Disconnecting in the desktop app leaves everything on the computer as it is,
external sources included, only tokens the server lent are removed.
Settings the server had already replaced do not come back. What only the
server has stays there: plays from other devices or imported on the server,
and settings, themes and lyrics corrections last changed there. Revoking the key on
the server stops the desktop app from sending, and it says so in Settings.

While connected, an import started on the desktop's Stats page runs on the
server, since that is the history being shown: fetching from ListenBrainz,
and a ListenBrainz export uploaded there, which the desktop
app hands on.
