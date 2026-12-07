# Plan: Beacon's own library, without a media server

Status: planned 2026-12-07, nothing built and no start date. What had to be
decided is decided, see the end.

## What it is for

Beacon needs a media server today. With this, mounting a music folder is
enough: Beacon scans it, keeps users, favourites, ratings and playlists,
scrobbles, and answers other Subsonic apps. It should be able to replace a
Navidrome, for every Beacon user, in Docker and in the desktop app. The few
things left out on purpose are listed under "Decided".

**Nothing existing changes.** Navidrome, other Subsonic servers, Jellyfin and
Plex stay as they are. The own library is a fourth server type next to them,
and without a configured music folder it does not show up.

## Where it docks on

The frontend only knows Subsonic calls through connect, and a bridge answers
them for Jellyfin and Plex. The own library is a third bridge that asks a
database instead of a remote server.

```
Beacon UI ---- /api/rest/* --> proxy.py --> library_bridge --+
                                                             +--> library/ --> library.db
other apps --- /rest/* ------> subsonic_server --------------+             --> music folder (read-only)
```

| New                                 | What it does                                               |
| ----------------------------------- | ---------------------------------------------------------- |
| `connect/library/`                  | schema, scanner, tags, artwork, queries, users, scrobbling |
| `connect/media/library_client.py`   | `MediaClient` for a session on the own library             |
| `connect/media/library_bridge.py`   | the calls Beacon's UI makes                                |
| `connect/routes/subsonic_server.py` | the public API for other apps, with its own auth           |

Both API surfaces use the same queries and the same song/album mapping.

**Every "else" means Subsonic today.** `server_type_name()`, `build_client()`
and `capture()` in `core/media_login.py`, `proxy.py`, `coverart.py`,
`party_library.py`, AudioMuse's `_COMPATIBLE_TYPES` and the cast permissions'
`_SUPPORTED_SERVER_TYPES` branch on the type, and most fall through to
Subsonic. A new type that is forgotten in one of them does not fail, it is
treated as a Navidrome. Go through all of them first, and the renderer's
`serverType` unions and `capabilities.ts` with them.

**Streams stay URLs.** Casting, transcoding, waveform, mixing and the party
all take `get_stream_url()` and hand it to ffmpeg. The client returns a signed
loopback URL that serves the file with Range support, so none of them changes.
Cover art for a cast device needs an address the speaker can reach instead.

## Feature parity with Navidrome

Taken from Navidrome's documentation for 0.65.

| Navidrome                                       | Beacon today                         | To build                                   | Phase |
| ----------------------------------------------- | ------------------------------------ | ------------------------------------------ | ----- |
| Scan, tags, compilations, multi-disc            | -                                    | scanner                                    | 1     |
| Browsing, search, artwork                       | UI                                   | bridge and queries                         | 1     |
| Streaming, transcoding                          | done                                 | file endpoint; per-app settings in phase 4 | 1, 4  |
| Embedded and sidecar lyrics                     | UI, online providers                 | read `.lrc` and the tags                   | 1     |
| Watching for changes, scheduled scans           | -                                    | watcher and schedule                       | 2     |
| Users, admin, login limits                      | verifies against the media server    | own accounts                               | 2     |
| Favourites, ratings, play counts, queue         | UI                                   | storage                                    | 2     |
| Playlists, `.m3u` import and sync               | UI                                   | storage, import                            | 2     |
| Internet radio                                  | done (`core/radio_stations.py`)      | reuse                                      | 2     |
| Several libraries with access per user          | UI (`multi-library.md`)              | storage, checks in every query             | 2     |
| Automated backup                                | -                                    | SQLite backup on a schedule                | 2     |
| Scrobbling to ListenBrainz, Maloja              | only reads ListenBrainz              | account linking, sending, retry queue      | 3     |
| Smart playlists, `.nsp` files                   | editor (`smart-playlist-builder.md`) | rule engine in SQL                         | 3     |
| Similar songs, artist and album info            | artist data from several sources     | map onto the library                       | 3     |
| Subsonic and OpenSubsonic API                   | only as a client                     | public server                              | 4     |
| Bookmarks                                       | -                                    | storage and API                            | 4     |
| Public share links                              | -                                    | page and API                               | 5     |
| External auth (`Remote-User`)                   | `core/trusted_proxies.py`            | login by trusted header                    | 5     |
| Prometheus metrics                              | -                                    | endpoint                                   | 5     |
| Scrobbling to Last.fm                           | only reads it                        | left out                                   | -     |
| Jukebox (sound card of the server)              | casting covers most of it            | left out                                   | -     |
| Plugins, Jellyfin-compatible API (experimental) | -                                    | left out                                   | -     |

Podcasts are not a gap: Navidrome does not have them either.

## The parts that are hard

### Ids that survive moving and re-tagging

Favourites, playlists and other apps' offline copies all hang on the song id.
An id from the path dies when a folder is renamed, one from the tags when a
typo is fixed.

So an id is random, assigned once, and the scanner re-recognises files. A
known path keeps its id. A file that went missing is matched to a new one by,
in this order: MusicBrainz track id, the same tags and length, the same path
without the extension (an MP3 replaced by a FLAC). Ambiguous matches are not
guessed. Missing songs are kept and marked, never deleted by a scan: **an
unmounted drive looks exactly like an emptied library.** A scan that finds
the root missing or empty stops before it changes anything.

### Albums and artists

Where a scanner shows its quality, and where users will compare. Needed:
several artists per song (`ARTISTS`, MusicBrainz ids, then separators),
album artist, compilations, editions of the same album, disc subtitles, sort
names, original against release date.

An album is its MusicBrainz release id, otherwise album artist + album +
version, which is Navidrome's default too. Beacon Folders groups by folder
instead. That is right for unsorted folders and wrong here, where an album
may be spread over several.

### Passwords and other apps

Subsonic's usual login sends `md5(password + salt)`. Checking that takes the
password itself, so a server that supports it cannot store only a hash.

- The account password is hashed (scrypt) and only used to sign in to Beacon.
- Every other app gets its own generated password, shown once, listed and
  revocable in Settings. These are stored encrypted. A leaked one is not the
  account password and opens only the Subsonic API.
- `apiKey` from OpenSubsonic works with the same entries.

The cost: the account password does not work in another app, unlike in
Navidrome. The login error and the help page have to say so.

### The public API's address

Apps append `/rest/` to the server address. `ng.conf.template` already has
`/rest/`, and **it injects connect's internal token**. The web UI goes through
`/api/rest/`, and a search of the renderer and the remote found no user of the
bare path. So `/rest/` becomes the public API: its own route in connect, the
token header emptied as for `/party/` and `/device-link/`. Confirm in nginx
logs that nothing uses it before switching.

The desktop app talks to connect's own `/rest/` directly, so the route inside
connect needs another name. The public API is always on its own account
system, never on a Beacon session. Like `/party/`, it has to be safe alone,
because a forward auth in front of Beacon must let it through.

### The first account

Whoever opens a fresh instance first must not become its admin, since it may
already be on the internet. The first account needs a setup code from the
container log, or comes from environment variables. The desktop app creates
one local account by itself and shows no login; its public API is off until
switched on.

### Database

SQLite in the data directory, as `play-history.db`. It holds what cannot be
recomputed (users, favourites, playlists, ids), so it gets migrations and
backups from the first version on. FTS5 for search.

`play-history.db` avoids WAL because data directories may be on a network
share. Here a long scan writes while people browse. Start with short write
batches without WAL and measure in phase 1 whether browsing stalls.

### Tags and file watching

mutagen reads the tags, as in Beacon Folders and beacon-tools. Its licence
fits Beacon's GPL-3.0. It does not cover every format the bundled ffmpeg
plays (Matroska, Shorten), so those fall back to what ffmpeg reports.

`watchfiles` is already installed through `fastapi[all]`. File events do not
arrive from NFS and SMB mounts, so the scheduled scan is the base and the
watcher only makes it faster.

### Scrobbling

Sent by connect, from one place, for Beacon and for other apps alike. Failed
sends are kept and retried. Plays from other apps then also land in the play
history, which they do not today.

Only for the own library: Navidrome scrobbles by itself, and sending from both
would count every play twice.

ListenBrainz needs only a user token, and Maloja works the same way through
its own address. Last.fm is left out (see "Decided").

## Moving over from Navidrome

An admin gives Beacon a copy of `navidrome.db`. The music folder is scanned
first, then the copy is matched by path, with tags as the fallback.

- **Taken over:** users, favourites, ratings, play counts and dates,
  playlists with their rules, radio stations, bookmarks.
- **Song, album and artist ids are kept** where they match, so the play
  history, queues and AudioMuse's analysis can stay valid.
- **Beacon's own data** (play history, settings, cast permissions) is filed
  under server type, address and user name. It moves to the new account.
- **Passwords are not taken over.** Each user gets a one-time link from the
  admin to set a new one.
- A dry run first shows what matches and lists what does not. Navidrome's
  file is only read, so going back stays possible.

The database format is internal to Navidrome and changes between versions:
check the schema version and refuse an unknown one.

Jellyfin and Plex could follow through their APIs. Not planned.

## Other services

- **AudioMuse** reads a library through the media server's API. With phase 4
  it may be able to use Beacon as a Navidrome. Untested; it may depend on
  Navidrome's native API.
- **beacon-tools** writes into the files, so it works unchanged. It should
  trigger a scan afterwards. It stays the only container with write access:
  Beacon mounts the music read-only.
- **device-link:** favourites and playlists are left out of the sync because
  they are on the media server. That holds for a desktop app signed in to a
  server's library, not for one with its own local folder.

## Phases

Each one ends in something usable and a decision whether to go on.

1. **Read-only prototype.** Schema, scanner, bridge for browsing, search,
   artwork, lyrics and playing, one account. The schema already has users,
   libraries and stable ids. Compared with Navidrome on the same real
   library: every album and artist that differs is explained, and first scan,
   rescan, memory and response times are measured.
   _Stop here if the grouping or the speed does not hold up._
2. **Daily use.** Accounts and their management, setup, favourites, ratings,
   playlists, queue, libraries per user, watcher, backup. Folder picker in the
   desktop app. First version that can be released, marked as beta.
3. **Listening.** Scrobbling, smart playlists, similar songs, artist info.
4. **Other apps.** The public Subsonic API with XML and JSON, app passwords,
   transcoding per app. Tried with real apps on Android and iOS, since each
   one leans on different corners of the API.
5. **Replacing Navidrome.** The import, share links, external auth, metrics.
   Only now does the README call it a replacement.

Rough size: 8,000 to 12,000 lines without tests, most of it in connect. For
comparison, connect has about 49,000 lines now. The bigger cost comes after
the release: unusual tags, odd file systems and other apps' quirks become
Beacon's bug reports.

## Testing

- The scanner against small generated files in every format, including
  moved, re-tagged, replaced and vanished ones, and an unmounted root.
- Access per user on **every** endpoint of both APIs, as a table over all
  routes, so a new endpoint without a check fails the suite.
- The public API against the OpenSubsonic schema, in XML and JSON.
- The import against databases of several Navidrome versions.
- A generated library of 100,000 songs for speed, run by hand.

## Decided (2026-12-07)

- **The library runs in connect**, not as a service of its own. Only then does
  it save a container and work in the desktop app. The scan runs in its own
  process, so it cannot interrupt a running cast.
- **Other apps get their own revocable passwords**, as described under
  "Passwords and other apps". Storing account passwords in a recoverable form
  would be as convenient as Navidrome, and less safe.
- **No scrobbling to Last.fm.** It needs an application key with its secret,
  and since 2026-12-01 creating one needs Last.fm Pro, so most users could not
  bring their own. One shipped with Beacon would be readable in the desktop
  app. What Beacon already reads from Last.fm is not affected.
- **No jukebox, no plugins, no Jellyfin-compatible API.** Casting covers most
  of the jukebox, a plugin system is a project of its own, and the Jellyfin
  API is experimental in Navidrome too.
