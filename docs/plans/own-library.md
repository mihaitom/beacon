# Plan: Beacon's own library, without a media server

Status: phases 1 to 8 built, released as a beta in 2.0.0 (2026-12-19). Phase 9,
tags and importing, has its own plan ([tagging.md](tagging.md)). Planned
2026-12-07, reworked 2026-12-11 into a service of its own in Go that measures
into the files. The "so far" sections are reports from the time each phase was
built; what was decided is at the end.

## What it is for

Beacon needs a media server today. With this, mounting a music folder into
the Docker image is enough: Beacon scans it, keeps users, favourites, ratings
and playlists, scrobbles, and answers other Subsonic apps as Navidrome does.
It should be able to replace a Navidrome for every Beacon user. The few things
left out on purpose are listed under "Decided".

**The main reason is measuring.** Beacon should offer BPM and ReplayGain
measurements, later tags from MusicBrainz too, written straight into the
files' tags. The library is what reads those files anyway, so it measures,
writes, and picks the new values up in the same step, without a separate
tool and without waiting for another server's rescan. Every app gets them
through the Subsonic API, and every other player that reads the files too.
See "Measuring" below.

**Nothing existing changes.** Navidrome, other Subsonic servers, Jellyfin and
Plex stay as they are. Without music mounted at `/music` the library does
not run at all.

## Where it docks on

The library is a service of its own, written in Go, in the same Docker image
as nginx and connect. **It is a Subsonic server**, and connect talks to it as
it talks to a Navidrome.

```
Beacon UI ---> connect (proxy, casting, party, ...) ---+
                                                       +--> library service --> library.db
other apps ---> nginx /rest/ --------------------------+    (Go, Subsonic)  --> music folder (read-write)
```

| New                | What it does                                                                    |
| ------------------ | ------------------------------------------------------------------------------- |
| `library/`         | the service: schema, scanner, tags, artwork, queries, accounts, scrobbling, API |
| `start.sh`, nginx  | start it as a third process when `/music` is mounted, route `/rest/` to it      |
| connect, renderer  | sign in to it, recognise it, offer its settings (accounts, scans, passwords)    |
| `test-library.yml` | its test suite in CI, watching `[main, development]` like the other two         |

Why a service of its own and not a part of connect:

- **Casting stays apart.** When AudioMuse downloads the whole library through
  `stream`, or ten apps sync at once, none of it runs through connect's event
  loop, which keeps the playback clock and the paced streams.
- **Almost nothing in connect changes.** No fourth server type, no bridge, no
  client: connect's Subsonic path already does everything. Every place that
  branches on the server type and falls through to Subsonic
  (`core/media_login.py`, `proxy.py`, `coverart.py`, `party_library.py`, the
  cast permissions) is right for it. Streams, covers for speakers,
  transcoding, waveform, mixing and the party work as with a Navidrome.
- **Other apps and Beacon ask the same API.** What the UI needs is tested by
  the UI, so the public API is not a second surface that drifts away.

Why Go: not for speed of the queries, Python would do there. It is a server
that runs for months on its own, and measuring decodes every file of the
library. Go gives one binary with little memory, real parallelism for many
apps and the measuring at once, and a stack Navidrome has proven over years:
SQLite, TagLib, a Subsonic API. Rust would gain nothing more here and cost
much more time to write. The price is a third language in the repository:
its own toolchain, CI workflow, Dependabot ecosystem and a build stage in
the Dockerfile, for amd64 and arm64 only. And the measuring has to be
written anew, since what exists is Python (see "Measuring").

### What connect and the renderer still need

- **Recognising it.** The service reports `type: "beacon"` in its OpenSubsonic
  answers. `capabilities.ts` switches the library's settings on by that, and
  AudioMuse's `_COMPATIBLE_TYPES` (`core/audiomuse.py`) maps it like
  `subsonic` to AudioMuse's "navidrome".
- **Signing in.** See "Accounts and passwords".
- **Navidrome's native API is not there.** Smart playlists and playlist
  owners go through it today (`routes/navidrome.py`, `proxy.py`'s
  catch-all). They are switched off through `capabilities.ts` until phase 3,
  when the service answers them through its own API.
- **Settings for the service:** accounts, libraries, app passwords, scan,
  scrobbling targets. connect forwards them to the service's own API, under
  the signed-in user.
- **Setting it up:** the login page's first-start form (see "The first
  account").

### Switched on by its mount

The library is a fourth kind of server on the login page, beside
Navidrome, Jellyfin and Plex, which stay open (decided 2026-12-13; it
used to lock the login to itself). Nothing in the environment switches it
on:

- **Music lives under `/music`.** One folder mounted there, or several at
  `/music/<name>`. The image has no `/music` of its own.
- **`start.sh` looks at the container's mounts** (`/proc/self/mountinfo`):
  a mount at `/music` or below it starts the library and tells connect
  where it is (`BEACON_OWN_LIBRARY`, `BEACON_LIBRARY_URL`). A folder that
  merely exists does not count, so an image built on Beacon's with a
  `/music` in it does not switch on by accident.
- **Only a login locked to another server holds it back** (`SERVER_LOCK`
  true): that promises one server only, and the log says why the library
  does not start. A server merely named in the compose file
  (`SERVER_URL`, `NAVIDROME_INTERNAL_URL`, `JELLYFIN_INTERNAL_URL`) runs
  beside it; its internal address is never used for the library.
- **Libraries are made in Beacon's settings**, by the admin: a name and a
  folder, picked from the folders under `/music`, never above it. Two
  libraries may not overlap (one inside the other), since a song would then
  be in both. Which user sees which library is set there too.
- **Mounted read-only, it still works**, without measuring and tagging; see
  "Writing files safely".

The environment variables of the prototype (`LIBRARY_MUSIC_FOLDER`,
`LIBRARY_USER`, `LIBRARY_PASSWORD`, `LIBRARY_NAME`) went with phase 3. An
account fixed in the compose file could only be changed through Docker, and
one folder there could only ever be one library.

## Not in the desktop app

The library runs only in Docker. The desktop app can sign in to a server's
library like to any Navidrome, with the account password and its smart
playlists (see "Phase 6 so far"), but it has no library of its own. A local
folder on a desktop is what Beacon Folders, an external source, is for.

That saves a folder picker, an automatic local account, a public API on a
laptop, and builds of the service for four platforms.

## Feature parity with Navidrome

Taken from Navidrome's documentation for 0.65.

| Navidrome                                       | Beacon today                         | To build in the service               | Phase |
| ----------------------------------------------- | ------------------------------------ | ------------------------------------- | ----- |
| Scan, tags, compilations, multi-disc            | -                                    | scanner                               | 1     |
| Browsing, search, artwork                       | UI                                   | queries, artwork                      | 1     |
| Streaming, transcoding                          | connect transcodes for Beacon        | file with Range; per-app transcoding  | 1, 6  |
| Embedded and sidecar lyrics                     | UI, online providers                 | read `.lrc` and the tags              | 1     |
| Watching for changes, scheduled scans           | -                                    | watcher and schedule                  | 3     |
| Users, admin, login limits                      | verifies against the media server    | own accounts                          | 3     |
| Favourites, ratings, play counts, queue         | UI                                   | storage                               | 3, 5  |
| Playlists                                       | UI                                   | storage                               | 3     |
| `.m3u` import and sync                          | -                                    | not yet, see "Decided"                | -     |
| Internet radio stations for other apps          | connect's radio, for Beacon itself   | stations in the Subsonic API          | 3     |
| Several libraries with access per user          | UI (`multi-library.md`)              | storage, checks in every query        | 3     |
| Automated backup                                | -                                    | SQLite backup on a schedule           | 3     |
| Missing files: listed, removed for good         | -                                    | admin view, purge                     | 5     |
| Scrobbling to ListenBrainz, Maloja              | only reads ListenBrainz              | account linking, sending, retry queue | 5     |
| Smart playlists (`.nsp` files left out)         | editor (`smart-playlist-builder.md`) | rule engine in SQL                    | 5     |
| Similar songs, artist and album info            | artist data from several sources     | map onto the library                  | 5     |
| Subsonic and OpenSubsonic API for other apps    | only as a client                     | opened to them, app passwords, XML    | 6     |
| Bookmarks                                       | -                                    | storage and API                       | 6     |
| Downloads allowed or not (`EnableDownloads`)    | -                                    | per account, a switch in its form     | 7     |
| External auth (`Remote-User`)                   | -                                    | not yet, see "Decided"                | -     |
| Prometheus metrics                              | -                                    | endpoint                              | 7     |
| Scrobbling to Last.fm                           | only reads it                        | left out                              | -     |
| Jukebox (sound card of the server)              | casting covers most of it            | left out                              | -     |
| Public share links                              | -                                    | left out, see "Decided"               | -     |
| Plugins, Jellyfin-compatible API (experimental) | -                                    | left out                              | -     |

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

Paths are compared in Unicode NFC. A share from macOS, or over SMB, may hand
the same name over decomposed (NFD), and without that the same file would
count as moved.

### Albums and artists

Where a scanner shows its quality, and where users will compare. Needed:
several artists per song (`ARTISTS`, MusicBrainz ids, then separators),
album artist, compilations, editions of the same album, disc subtitles, sort
names, original against release date.

An album is its MusicBrainz release id, otherwise album artist + album +
version, which is Navidrome's default too. Beacon Folders groups by folder
instead. That is right for unsorted folders and wrong here, where an album
may be spread over several.

### Accounts and passwords

Subsonic's usual login sends `md5(password + salt)`. Checking that takes the
password itself, so a server that supports it cannot store only a hash.

- The account password is hashed (scrypt) and only used to sign in to Beacon.
- Every other app gets its own generated password, shown once, listed and
  revocable in Beacon's settings. These are stored encrypted. A leaked one is
  not the account password and opens only the Subsonic API.
- `apiKey` from OpenSubsonic works with the same entries: an app password
  sent on its own is the key (phase 6, built 2026-12-14).
- **Beacon itself signs in the same way.** At login connect hands the account
  password once to the service's own API and gets a generated password for
  this sign-in back, listed as such and revoked at logout. With it connect
  builds the Subsonic credential exactly as for a Navidrome, so its Subsonic
  client does not change.

The cost: the account password does not work in another app, unlike in
Navidrome. The login error and the help page have to say so.

### Downloads per account

Navidrome allows or forbids downloads for the whole server
(`EnableDownloads`). Here it is per account, as Subsonic's
`downloadRole` is (asked for 2026-12-14, phase 7):

- **A switch in the account's form**, beside Administrator, when it is
  made and when it is changed; on for a new account, and for every
  account there is when it comes, so nothing changes for anyone. The
  account's menu entry for its libraries becomes the form for the whole
  account (libraries and downloads; the password stays its own dialog).
- **Off means:** `download` is refused (Subsonic error 50, not
  authorized) and `getUser` says `downloadRole` false, which apps take
  as no offline copies. An administrator's own switch counts too.
- **Not a lock on the files:** `stream` with `format=raw` sends the same
  file and stays open, or playing would break, as in Navidrome. The
  help page says so, so nobody takes it for more.

On the login page the library is the "Beacon" tile, first where it runs
and chosen unless the last sign-in on that device was elsewhere: only user
name and password, no address (it is 127.0.0.1) and nothing under
Advanced. Its setup and a reset come up in that tile only. Both can be
changed in Beacon's settings, the user name too.

### The public API's address

**Other apps must work with Beacon as they do with Navidrome**: the server's
address, `/rest/` appended, the same calls. nginx routes `/rest/` straight to
the service, past connect. The service answers:

- every method with and without `.view`, by GET and by POST form;
- XML and JSON;
- `u` with `p` (plain or `enc:`), `u` with `t` and `s`, and `apiKey`
  (from phase 6);
- the OpenSubsonic extensions Navidrome announces, through
  `getOpenSubsonicExtensions`.

It reports itself as Beacon, not as Navidrome. Whether an app misses
something because of that shows in phase 4.

Navidrome's native API (`/auth/login`, `/api/*`) is not rebuilt: it is
undocumented and changes between versions. An app that uses it, such as
Feishin with the server type "Navidrome", is switched once to its Subsonic
mode.

**The web UI has moved off the bare `/rest/`** (2026-12-12). It used that
path before: the Subsonic client took `connectUrl`, `""` in the web build, so
the browser asked `/rest/` and nginx injected connect's token. That route is
connect's proxy, Subsonic with Beacon's additions and tied to one session
(Jellyfin and Plex bridges, the external sources' `ext:` ids, linked
servers), and it has to stay out of the way of the public one.

- **Web build:** the Subsonic client takes `apiUrl` (`/api`) instead, the
  base every other call to connect already uses, so the UI asks
  `/api/rest/`, which nginx hands to connect's `/rest/` with the prefix
  stripped. `__CONNECT_URL_BASE__` stays `""`: `connectUrl` is now only the
  external sources' `/external-ui/` pages, which must not get the injected
  token and which a forward auth lets past at the root. connect and its
  tests are unchanged.
- **nginx:** a location for `/api/rest/` with what `/rest/` had and `/api/`
  lacks: `Host` passed on and the 300-second read timeout. The bare
  `/rest/`, `/auth/` and `/stream` locations are gone; their few browser
  calls (`/stream/local/*`) go through `/api/` like the rest. `/rest/` is now
  the SPA fallback until the service takes it: while the library runs it
  goes to the service without connect's token, otherwise `start.sh` leaves
  the location out.
- **Desktop app:** not affected, it talks to connect directly.
- **Reverse proxy:** a forward auth in front of Beacon has to let `/rest/`
  through (and `/library/v1/` for the desktop app), while `/api/` stays
  behind it. So the service has to be safe
  alone, as `/party/` is.

**Nothing outside the UI used Beacon's `/rest/`** (checked 2026-12-11):
speakers get `/stream` from connect's own port and their own cover route,
linked servers and the login check ask the media server's `/rest/`, not
Beacon's, and device-link, the remote and the Home Assistant integration
have their own paths. What does break is the moment of the update: a tab or
home-screen app still running the old code asks the old path, so the next
song or cover fails until it reloads. The reload hint (`build.json`) covers
that.

### Transcoding for other apps

Beacon transcodes in connect and never asks the library to. Other apps
ask the library itself (phase 6, planned 2026-12-14):

- **`stream`** reads `format` (`mp3`, `opus`, `aac`, `flac`, or `raw` for
  the file), `maxBitRate` (kbps), `timeOffset` (seconds, OpenSubsonic
  `transcodeOffset`) and `estimateContentLength`. `download` always sends
  the file.
- **The decision, as Navidrome's:** `raw` is the file. Otherwise the
  format asked for, else the app's own setting, else, when the bit rate
  allowed is below the file's, the default (`opus`). The bit rate allowed
  is the lower of the request's and the app's. A target that is the
  file's own format within the bit rate is the file. No format and no
  limit is always the file: AudioMuse saves what `stream` sends under the
  song's suffix.
- **Per app, on its app password.** Every app has a password of its own
  already, so its format and highest bit rate are set there in the
  settings, instead of a list of players by name as in Navidrome.
  Beacon's own sign-ins have none.
- **ffmpeg** is the one the library already uses (`FFMPEG_PATH`), and
  its recipe has every encoder needed (`libmp3lame`, `libopus` in ogg,
  `aac` in adts, `flac`). A transcode is not seekable by Range; seeking is
  `timeOffset`. Defaults per format as Navidrome's: mp3 192, opus 128,
  aac 256 kbps, flac lossless. Transcodes are not cached.
- **OpenSubsonic `transcoding`** (`getTranscodeDecision`,
  `getTranscodeStream`) rests on the same formats: the app's profiles
  are matched against the file, and the answer carries a signed token
  for the stream, bound to the file as it is.

### Running in the image

- **Listening on 127.0.0.1 only.** Beacon runs on the host network for
  casting, and connect listens on every address. The library must not: it
  is reached through nginx and connect, never directly from the network.
- **A crash restarts the library, not the container.** `start.sh` stops the
  container today as soon as connect or nginx exits, which is right for
  those two. A file that crashes the scanner must not end every running
  cast, so `start.sh` restarts the library on its own, with a pause that
  grows after repeated crashes. A configuration error (exit code 78: the
  data directory not writable, a database newer than the code) is not
  retried and ends the container: a login pointing at a library that is not
  there would otherwise look healthy. Docker's restart policy starts it
  again, so it shows as restarting, with the error in the log each time.
- **Guessing passwords** from outside is stopped per address, and the
  account password per account too (built 2026-12-14, see "Phase 6 so
  far"). Failed logins
  are logged in a fixed form with the address, for CrowdSec or fail2ban
  to act on.
- **A newer database than the code** (an image downgraded) makes the
  library refuse to start, with a clear log line, instead of writing into
  a schema it does not know.
- **Small machines.** How many cores measuring and fingerprinting may use
  is a setting, defaulting to half of them.

### Artwork

The library extracts covers from the tags and from image files next to the
music, scales them to the size asked, and keeps the scaled ones in a cache
on disk, as Navidrome does. Other apps fetch thousands of covers at once
when they sync, so that cache is needed.

This is not a fourth caching layer: Beacon's three (in memory, IndexedDB,
connect's server cache) sit in front of the media server today, and
Navidrome has the same cache of its own behind them. The library takes
Navidrome's place, not a new one.

**Cover ids carry a version**, as Navidrome's do (the album id plus the time
the cover last changed). A new cover, from a scan or from MusicBrainz, gets a
new id, so every cache on the way, Beacon's and other apps', simply asks for
the new one, and none has to be told to forget anything.

### The first account

Whoever opens a fresh instance first must not become its admin, since it may
already be on the internet. Fixed, documented first credentials that must be
changed after the first login do not help: bots try exactly those, and
whoever is first takes the instance before its owner can change anything.

- **A setup code in the container log.** While the library has no account,
  it writes a one-time code to the log at every start, a new one each time.
  Long and random, and guessing is slowed down like a login.
- **Beacon's login page sets it up.** As long as there is no account, it
  shows a first-start form instead of the login: the code, then user name
  and password of the admin, then the first libraries (one per folder
  mounted below `/music`, the whole of it, or a folder below it). The scan starts right after.
- **Lost the admin password:** the same way back. A command in the
  container (`docker exec ... beacon-library setup-code`) writes a new
  setup code to that terminal, and the form sets a new password for the
  admin.
  Nothing in the environment, nothing over the network.

### Database

SQLite in the data directory, as `library/library.db`
(`docs/plans/data-directory.md`). It holds what cannot be recomputed (users, favourites,
playlists, ids), so it gets migrations and backups from the first version
on. A backup takes `library-secret.key` along: without it every generated
password in a restored `library.db` is dead (the start logs how many). FTS5 for search. A pure-Go driver (`modernc.org/sqlite`, FTS5 included)
keeps the build free of cgo.

`play-history.db` avoids WAL because data directories may be on a network
share. Here a long scan writes while people browse. Start with short write
batches without WAL and measure in phase 1 whether browsing stalls.

### Tags and file watching

TagLib reads and writes the tags, through go-taglib (TagLib compiled to
WebAssembly, no cgo), which Navidrome uses for reading. Before the first
line: its licence against Beacon's GPL-3.0, and whether its writing covers
what measuring needs in every format (ID3 `TXXX`, MP4 freeform atoms,
Vorbis comments, Opus' `R128_*` tags). Formats it does not cover fall back to
what the bundled ffmpeg reports, and are not written.

fsnotify watches the folder. File events do not arrive from NFS and SMB
mounts, so the scheduled scan is the base and the watcher only makes it
faster.

### Scrobbling and play history

The service scrobbles, as Navidrome does: every play reaches it through
Subsonic's `scrobble`, Beacon's and other apps' alike. Failed sends are kept
and retried. ListenBrainz needs only a user token, and Maloja works the same
way through its own address. Last.fm is left out (see "Decided").

Plays from other apps also go into Beacon's play history, which they do not
today: the service reports them to connect over an internal address with a
token of its own. Beacon's own plays are already there and are not reported
twice.

## Measuring

### BPM and ReplayGain

- **Written into the file's tags**: ReplayGain 2.0 track and album gain with
  their peaks, and `BPM`. Opus gets its `R128_TRACK_GAIN` and
  `R128_ALBUM_GAIN`, which count against -23 LUFS, not -18. An existing value
  is kept unless the admin asks to overwrite.
- **Served as any server serves them**: OpenSubsonic's `replayGain` and
  `bpm` on every song, read back from the tags like any other. Beacon
  already reads both (`replayGain` in playback, `bpm` in song columns, smart
  playlists, local mixes, as the beat analysis' tempo hint), so nothing
  changes in the UI.
- **Album gain over the library's albums**, not by folder: the library knows
  which songs make an album, also one spread across folders.
- **Only ever started by the admin**, on the tools page, for everything
  not yet measured or for a selection; never by a scan, since it changes
  files (decided 2026-12-12). It waits while a scan runs, runs in the
  background at low priority, so browsing and casts on the same machine
  stay smooth, and can be paused.
- **Its own writes do not count as changes.** After writing, the library
  reads the file again and stores it with its new modification time, so
  the next scan neither re-reads nor re-measures it. A file changed by someone else is
  measured again only if its values are missing.
- **Shown on the tools page** (`/tools`, built on `feature/tools`): it talks
  to the library instead of the unreleased beacon-tools, which this
  replaces. connect's passthrough with the admin check stays.

### Writing files safely

The library mounts the music read-write for this, so writing gets rules of
its own:

- **Only measuring, tagging, resolving duplicates and taking music in
  write**, never the scan. The first two only into tags, never the audio;
  the third only moves files; the fourth only adds new ones, never over an
  existing file.
- **Patched in place when it fits, through a copy otherwise**, with a
  journal; see "How a value gets into the file" below.
- **Nobody else's change is overwritten.** Before measuring, the file has
  to be as the scan stored it; right before writing, its modification time
  (to the nanosecond) and size are compared with what was measured. If
  another tagger changed it in between, the file is skipped and read again.
- **Hardlinked files are not written** by default, and are listed instead.
  A file a download client still seeds is often a hardlink to the one in
  the library: written in place it breaks the torrent, written as a new
  file it doubles the space. A setting allows it.
- **Ownership, permissions and extended attributes stay** as they were, and
  the library runs as the user the files belong to (`PUID`/`PGID`, since
  2026-12-15; root without them, as before). Only the library: connect,
  which never writes into the music, stays root. `start.sh` hands the
  library its files in `/data` (everything named `library*`, a cache or
  backup folder linked to another volume included, and the folder itself
  for the database's journal) and the log folder to its group,
  and starts connect with umask 002 so the log it rotates stays writable
  for the library. A value that is not a number stops the container
  rather than leave the library writing as root.
- **A read-only mount switches writing off**, and the tools page says why
  instead of failing on the first file.

### How a value gets into the file

- The new tags are first written into a copy. If the copy has the same size
  and differs from the original only inside the tag area, the tag fits the
  space the file has kept free for it. That is the usual case: ReplayGain
  and BPM take a few hundred bytes, and most taggers and encoders leave
  kilobytes free (`flac` leaves 8 KB).
- **It fits:** only those bytes are written into the original, in place.
  The original's bytes of that range go into the library's database first,
  as a journal; after a crash in that moment, the next start puts them
  back, and a write that fails halfway (a full copy-on-write disk, a share
  gone) puts them back at once: a FLAC whose comment had moved into the
  padding would otherwise have no tags until the next start. Everything
  else about the file stays: its inode, so hardlinks and snapshots share
  all but one block with the old version, its extended attributes, its
  creation time.
- **It does not fit:** the copy replaces the original by rename. Safe, but
  a new file: a snapshot keeps the old one in full, and
  a backup that compares by inode or blocks sends all of it again.
- **Never renamed onto a file** (since 2026-12-13): the original first
  steps aside to `.beacon-write-*.old`, the copy takes the free name, and
  the backup goes last; the journal entry names the copy, the backup is
  beside it, and the next start keeps whichever file holds the name or
  puts the original back. Over SMB the server refuses to replace a name in
  use, and the Linux client then deletes the target before trying again:
  when that second try failed, the old code cleared the copy away too, and
  a measuring run on a CIFS share lost ten Opus files that way. Moving
  duplicates back uses the no-replace rename as well. A rename the server
  reports as failed although it was made (a timeout) counts as made, for
  every move (`internal/fsmove`): the trash, the duplicates and downloads
  would otherwise forget a file in its new place. Made means the source,
  there before, is gone, and the target, free before, is the same file
  (kind, size, modification time); a file somebody else put there is
  never taken for ours.
- **The journal waits for the music** (since 2026-12-15). A start right
  after a power cut often comes before the share is mounted, and finds
  the library's folder empty or gone. A file missing there is not known to
  be gone, so its journal entry stays (the tag writes', the trash's and
  the duplicates' alike) and is tried again: tag writes before the next
  measuring, moves at the day's emptying of the trash, ten minutes later
  while a folder is still out of reach, and every one at the next start.
  Measuring leaves a file alone whose write is still not finished, and
  does not start when the journal cannot be read.
  Before, such an entry was dropped: a file torn in place stayed torn, and
  an original stepped aside stayed hidden as `.beacon-write-*.old`.
- **The copy is checked before the original steps aside** (since
  2026-12-15): its length, as the file system reports it, has to be the
  planned one. A share that took the bytes and kept fewer leaves the
  original as it was.
- **Read back and compared** (since 2026-12-15): after a write, measuring
  reads the file as the scan does and compares every value it wrote and
  the file did not keep, gains to 1/256 dB since Opus holds them as R128.
  A difference is listed on the tools page; the library holds what the
  file says.

Copying every time would be simpler, and measuring a whole library would
then cost as much space in every snapshot as the library itself.

### The methods, in Go

What exists is Python: the loudness measurement in `connect/core/loudness.py`
(numpy) and BPM by essentia's beat tracker in the unreleased beacon-tools.
Both are written anew in Go, with the audio decoded to PCM by the bundled
ffmpeg:

- **ReplayGain**: BS.1770 (K-weighting, 400 ms blocks, absolute and relative
  gate) against -18 LUFS, plus the true peak. Well described and small; the
  numpy version is the reference its results are checked against.
- **BPM**: onset strength, then the tempo from its autocorrelation over the
  middle of the song, folded by octaves into 70 to 180. There is no mature
  Go library for it, so this is the risky part. Before it ships, it is
  compared with essentia's values on the same few hundred songs of several
  genres; where it is clearly worse, it does not ship. The essentia values
  exist already, from the earlier tools' runs over a real library, so the
  comparison needs no Python in the build.

### Tags from MusicBrainz (later)

Planned in `tagging.md`, with editing by hand, renaming and an import folder.
What holds from here: nothing is written without a look at old and new values,
matching goes by album, and a song keeps its id, since the id does not depend
on the tags.

## Duplicates

Taken over from beacon-tools, whose page on `feature/tools` already shows
them. The library makes the hard part easier: it holds every account's
listening itself, so nothing has to be looked up through the Subsonic API
or guessed from a path.

- **Four kinds**: the same file (hash), the same recording (audio
  fingerprint), the same song by its tags (artist and title, with the
  same length or audio, an edit included), and the same sound under other
  names (below).
  Fingerprints come from chromaprint: the bundled ffmpeg's `chromaprint`
  muxer. An AcoustID key is optional and only adds the
  AcoustID ids.
- **Find, then decide.** The search only groups; nothing moves until the
  admin resolves a group, on the library's suggestion or another copy.
  Twenty groups at a time, filtered by kind and by words, since a first
  search over a large library finds thousands.
- **The better file is suggested** (format, bitrate, a remaster, not a
  "(1)" copy, size), as the history goes with whichever copy is kept. The
  copy with history was to be suggested while only part of it could be
  carried over the Subsonic API.
- **History goes with the kept song, for every account**: favourites,
  ratings, play counts and dates, playlist entries in their place, the
  play history in connect. One transaction in the database, so a failure
  carries nothing and moves nothing. Over the Subsonic API only the
  signed-in account's favourites and own playlists could be carried, and no
  plays; here all of it can.
- **Moved first, deleted after 30 days**, into a duplicates folder
  outside the scanned folders, so a wrong call is undone by moving the
  file back, and a later scan sees the file again. Emptied by the same
  rules as deleted songs (decided and built 2026-12-14: see "Deleting
  songs").
- **Each library on its own, or all together** (asked for and built
  2026-12-14). A
  copy in a second library is often there on purpose, as libraries are
  how songs are given to some accounts and not others. So libraries are kept
  apart unless the admin says otherwise (2026-12-29, `libraries_apart`, a
  switch beside the libraries, shown from two on; before, each search asked).
  It holds for the search, for the groups of an earlier one, for the other
  files of a song with wrong tags and for what is suggested for a missing
  song, and the library refuses to sort a file out for one of another
  library. When starting a search the admin picks which libraries it takes in
  (all by default); that is remembered for the next search and stored with its
  groups, so the listing says what they came from. Groups can be filtered by
  library. A group across libraries says, before a copy is kept, which
  accounts cannot reach the kept copy: their favourites, ratings and
  playlist entries would move to a song they cannot see, so for them the
  song is gone. Kept apart marks stay as they are, whichever way the
  next search runs. Accepting all suggestions leaves such a group out
  and says how many are left to decide by hand. Searched within each
  library, the libraries are searched one after the other, and the
  progress says which. Picking every library means all of them, those
  added later included. A search of some libraries keeps the
  fingerprints of the others, which take long to compute again. If the
  libraries last searched were deleted since, none is picked rather
  than all of them, and the tidy steps lead to that choice.
  The library filter offers the libraries the last search took in.

## Deleting songs

Like everything that manages the music (measuring, duplicates, missing
files, deleting), it is not in the phone shell (decided 2026-12-14):
maybe once it stands on firm ground, and whether there at all is open.

Asked for and built 2026-12-14 (`internal/trash`, the tools page's
"Deleted" tab, `DeleteSongsDialog.vue`). Navidrome cannot delete a file;
the own library can, the way it puts duplicates aside: moved first, gone
only later.

- **Who and where:** administrators of the own library, for songs and
  whole albums (all their songs), in a library mounted writable; from the
  song and album menus and on several selected songs, in the desktop
  shell only. Not over the Subsonic API, which has no call for it. A confirmation names how many
  songs and what hangs on them (favourites, plays, playlists), as the
  missing files list does, and refuses a library mounted read-only before
  anything moves. Songs of a linked server or an external source are
  never offered.
- **Moved into `.beacon-deleted/`** at the top of the song's library, at
  the same path, with the duplicates' rules: the no-replace rename, a
  taken name getting `_1`, a journal written before the move so a crash
  puts the files back (`internal/fsmove`, shared with the duplicates). The
  scan never enters it, as no folder starting with a dot. Side files
  beside the song with its name (an `.lrc`) go with it; an album folder
  left with nothing but side files goes whole, never the library's own
  folder. Side files are a list (since 2026-12-15): covers and scans,
  lyrics, notes and booklets (`.txt`, `.nfo`, `.pdf`), what a rip leaves
  (`.cue`, `.log`, checksums, playlists) and what systems leave
  (`.DS_Store`, `Thumbs.db`, `._*`). Anything else keeps the folder where
  it is: before, everything not read by the scanner went, so DSD's `.dff`
  or a `.tak` beside the last song deleted were emptied with the trash 30
  days later. A folder in it keeps it too, and so does any other hidden
  file, such as a tag write's `.beacon-write-*.old`. Several songs go as one: if one file cannot
  be moved, the ones moved already come back and nothing is deleted. An
  album left without songs drops out of the listings at once; the rest
  of the regrouping follows at the scan a minute later. Song tables take
  the deleted rows out straight away. A selection holding a song of a
  linked server is not offered for deleting.
- **The song stays, marked deleted**, with all its history, and drops out
  of everything as a missing song does. It is not in the missing files
  list but in a list of its own on the tools page, with the date it goes
  for good, and can be put back from there: the file returns to its old
  place (refused if a new file is there), the mark goes, and everything
  is as before; the next scan reads it in again. A song kept only for
  its plays after its file was emptied cannot be put back, and the list
  says so. Side files whose place
  was taken meanwhile stay in the trash. Refused while a scan, a
  measuring, a duplicate search or decision runs, like resolving. A
  deleted song is never taken for a moved file by the scan; its file put
  back by hand brings it back as a returning missing song.
- **Emptied after 30 days**, counted from the move as recorded in the
  database, not from the file's dates: checked at start and once a day.
  Only files the database recorded as moved there are deleted, never
  whatever else lies in the folder. A file not found in a library whose
  folder is empty or gone (not mounted) stays on record for a later try,
  and so does one recorded outside the trash, which is not deleted. The song is then removed for good as
  a missing one is, and like there a song whose plays still wait for
  connect or a scrobbling service waits too. "Empty now" on the list,
  after a confirmation, does it earlier.
- **`.beacon-duplicates/` is emptied the same way** (decided and built
  2026-12-14). A duplicate's history went to the kept copy, so
  only the file goes, and the empty entry with it. Until then the entry is
  marked missing but not listed under Missing files. That needs the move
  recorded with its date, as the journal record is gone once a decision
  commits; files moved there before stay until removed by hand, since only recorded moves are
  deleted. Until then a resolved duplicate can be fetched back from the
  folder by hand. The duplicates page shows how many files wait
  there and when the next go.

## Downloading from other servers

Asked for 2026-12-14. Friends who share their music servers with each
other get a simple way to take music from a friend's server into their
own library. With several servers in Beacon (`multi-server.md`),
music that sits on a linked Navidrome, Jellyfin or Plex can be downloaded
into the own library as files: an artist (all its albums), an album, or
a song, with a download button where they are shown. Not a whole server:
that is moving over (see "Moving over from another server"). What arrives is the server's
original file, never a transcode, and from then on it is the library's
like any other.

- **Only where the other server allows it**, asked of the server, not
  assumed, and the action is not offered otherwise:
  - Subsonic and Navidrome: `download`, which the account may only use
    with `downloadRole` (`getUser`); Navidrome also has to have downloads
    switched on.
  - Jellyfin: `/Items/{id}/Download`, with the user policy's
    `EnableContentDownloading`.
  - Plex: the media part's file, which a shared user only gets with
    downloads allowed (`allowSync`); the owner always.
  A server that hands out only transcodes is not offered as a source. The
  Jellyfin and Plex bridges need a `download` that returns the original,
  checked against each server as for every Subsonic call they answer.
- **Not into a folder out of reach** (since 2026-12-15): a library whose
  folder is gone, or empty although it has known a song (missing and
  deleted ones count), is a share not mounted.
  Written there, the files land on the disk beneath the mount point and
  disappear under the share once it is mounted, and the next scan, seeing
  them, takes every other song for gone. Refused when asked, and checked
  again before each song, which is tried once more a little later, as a
  share may be back.
- **Who:** administrators of the own library only (decided 2026-12-14),
  into a library they choose that is mounted writable. Whether a friend
  allows it is the friend's setting on their own server.
- **connect fetches, the library writes.** connect holds the linked
  servers' logins, the library alone writes into the music. connect
  streams each file to a new route of the library's own API, which writes
  it into a temporary file beside its place and renames it there, after
  reading its tags back. Never over an existing file: on SMB a rename over
  an open file has lost files before (see "Writing files safely").
- **Where it goes:** a folder per album artist and album, named from the
  file's own tags (`Album Artist/Album (Year)/Disc-Track Title.ext`), the
  server's names only where a tag is missing. The cover comes along as
  `cover.jpg` when the album folder has none, and so do lyrics the server
  has as a file.
- **What is there already is not taken twice.** Before a file is written,
  it is compared with the library as the duplicate search does: the same
  recording id, the same artist, title and length, or after the download
  the same audio. Such a song is reported as there, not written. An album
  partly there gets only its missing songs.
- **In the background, kept simple** (decided 2026-12-15, after a first
  version with a queue in `library.db`, a tools tab, stopping and carrying
  on after a restart had grown far beyond what a song, an album or an
  artist needs). The library fetches one download after the other, held
  in memory; a restart drops what was still to come, and downloading the
  same again fetches only what is not there yet. Nothing on the tools
  page or in the settings: a toast says when a download starts and what
  came of it. Space is checked before it starts. Every file is checked
  when it arrives (its length as announced, its tags readable); one that
  fails is fetched again once, then named in the toast.
- **The scan follows** for the folders written, as after any change on
  disk; the songs show up with new ids of the own library.
- **A missing song fetched back** (maybe, asked for 2026-12-14): the
  missing files list offers to take a song in again from a linked server
  that has it and allows downloads, found by the same comparison as
  above. It arrives at its old path where that is free, and the scan
  finds it there with its history, as a file put back from a backup.
- **History stays where it is** (decided 2026-12-14). Plays, favourites
  and ratings on the other server are that server's: the file taken in is
  a new song in the own library and starts without any.

## Moving over from another server

Reworked 2026-12-14: not from a copy of `navidrome.db`, but per account
from a server linked to it, of any type. That file's format is
Navidrome's own and changes between versions, it would have had to get
into the library somehow, and it would have served Navidrome alone.
connect already speaks Subsonic to every linked server, Jellyfin and
Plex through their bridges, so one way covers all of them.

**How it goes:** the account links the old server as another music
server (as it would anyway) and presses "Move over" there. The library
first matches without writing and the question shows the result: what
is new to the library, to choose from, and which songs were not found.
Confirmed, what is chosen is added in one transaction; the songs not found
stay listed afterwards. Until 2026-12-15 a move replaced everything the
account had in the library, which forced a hard cut: whatever was played on
the old server afterwards was lost. Now it only adds, and can be repeated
(see "Moving over, again and by choice" below).

**What is taken, per account:**

| What                                         | From                                                       |
| -------------------------------------------- | ---------------------------------------------------------- |
| Favourites, with their dates                 | `getStarred2`                                              |
| Ratings, play counts, last played            | `search3` page by page (`userRating`, `playCount`, `played`) |
| Playlists                                    | `getPlaylists`, `getPlaylist`                              |
| A Navidrome smart playlist's rules           | Navidrome's own API, as the smart playlist editor reaches it |
| Bookmarks, play queue                        | `getBookmarks`, `getPlayQueue`                             |
| Radio stations (an administrator moving)     | `getInternetRadioStations`                                 |
| Beacon's own data (play history, lyrics timing, Milkdrop presets, settings, cast permissions) | connect itself: filed under server type, address and user name, copied from the old server's to the library's |

What a bridge does not deliver (a Jellyfin has no star ratings) is left
as the library has it, and the question says what will not come along.

**Built as** a route of the library's own API: connect reads the old
server and sends what it read, each song with what identifies it
(MusicBrainz id, ISRC, artist, album, title, disc, track, length, the
path where the server sends a real one), and the library matches, as it
matches a missing song's successor. Through the Subsonic API it could
not be done: play counts cannot be set there. Paths are no help with a
Navidrome that does not report real ones (it makes them up from the
tags), so the tags decide.

**Left out on purpose:**

- **Song ids are not taken over.** AudioMuse keeps its analysis by the
  songs' content, not by a server's ids, and moves it over itself (its
  Provider Migration, or the library added as another server there, where
  songs it already knows are only mapped); see the AudioMuse FAQ. Ids
  rewritten for one account would change them for all.
- **Accounts and passwords:** each account is made in the library first
  (by an administrator, or its setup) and moves its own data over.
- **Downloads allowed or not:** the administrator's decision in the
  library, not carried from the old server.

Going back stays possible: the old server is only read.

## Other services

- **AudioMuse** works with Beacon as with a Navidrome, set up there with the
  server type "Navidrome" and Beacon's address. Its Navidrome provider
  (`tasks/mediaserver/navidrome.py`, read 2026-12-11) uses only the Subsonic
  API, twelve calls: `getMusicFolders`, `getAlbumList2`, `getAlbum`,
  `getSong`, `search3`, `stream`, `getLyricsBySongId`, `getPlaylists`,
  `getPlaylist`, `createPlaylist`, `updatePlaylist`, `deletePlaylist`, in JSON
  with `.view`, authenticated by `apiKey` or `u`/`t`/`s`. What it relies on:
  - `stream` without `format`, saved under the song's `suffix`: an app's
    default has to be the untouched file, never a transcode.
  - `played` on a song (OpenSubsonic) for its most played songs.
  - Libraries matched by name through `getMusicFolders`.
  - Its analysis hangs on its own content ids, not on the server's, so
    it moves over to the library by itself (decided 2026-12-14).

  Beacon's own AudioMuse integration finds the matching server in AudioMuse
  by type and address (`docs/plans/audiomuse.md`). The address compared is
  the public one. AudioMuse's Navidrome plugin is not needed, since Beacon
  talks to AudioMuse itself.

- **beacon-tools**, never released, is replaced: its measuring and its
  duplicate search move into the library.

## Phases

Each one ends in something usable and a decision whether to go on.

1. **Read-only prototype.** The service with schema, scanner, and the Subsonic
   calls Beacon's UI makes for browsing, search, artwork, lyrics and playing,
   one account from environment variables. Started by `start.sh`, signed in
   to by connect as a Subsonic server. The schema already has users,
   libraries and stable ids. Compared with Navidrome on the same real
   library: every album and artist that differs is explained, and first scan,
   rescan, memory and response times are measured.
   _Stop here if the grouping or the speed does not hold up._
2. **Measuring.** ReplayGain and BPM in Go, written into the files by the
   rules above, on the tools page. Right after the prototype, since it is
   the reason for all of it. ReplayGain checked against the numpy version,
   BPM against essentia's values on the same files.
   _BPM does not ship if it is clearly worse._
3. **Daily use.** Switched on by the `/music` mount, setup by the code in
   the log, accounts and their management in Beacon's settings (user name
   and password changeable), libraries made from folders under `/music`
   and given to users, sign-in passwords, favourites, ratings, playlists,
   queue, radio stations, watcher, backup. The prototype's environment
   variables go. First version that can be released, marked as beta, with
   measuring in it, and the first live test in the image.
4. **Duplicates.** The search, the page, carrying history over for every
   account, the duplicates folder. After daily use, since only then is
   there history to carry. Searching each library on its own or all
   together built 2026-12-14 (see "Duplicates"). Deleting
   songs into `.beacon-deleted/`, emptied after 30 days like
   `.beacon-duplicates/`, built 2026-12-14 (see "Deleting songs").
5. **Listening.** Scrobbling, play history from other apps, smart playlists,
   similar songs, artist info. And missing files, as Navidrome's admin page
   has them (found missing 2026-12-14, built the same day): a song gone
   from disk is kept and marked, so its marks come back with it; an
   administrator's list on the tools page removes one or all for good,
   never by itself. Since the same day the list says what hangs on each
   song and is filtered by library, and a song's history can be handed to
   a new file, with a suggestion which one (see "Phase 5 so far").
6. **Other apps.** `/rest/` opened in nginx, with wrong passwords from
   outside stopped per address (built 2026-12-14), app passwords, `apiKey`, XML, transcoding per
   app. The desktop app too: it signs in to a Docker Beacon's library
   with the account password (built 2026-12-14, see "Phase 6 so far"). AudioMuse first: its calls are known and few, and it is the
   one that has to work. Then real apps on Android and iOS, since each one
   leans on different corners of the API. iOS: Amperfy tested 2026-12-14,
   everything worked; every Subsonic call it makes is built, podcasts
   aside, which it asks for and leaves out when refused.
   Missing calls, found comparing with Navidrome's routes (2026-12-14), to
   build before the app tests:
   - **AudioMuse for other apps:** `getSonicSimilarTracks` (`id`, `count`
     default 10) and `findSonicPath` (`startSongId`, `endSongId`, `count`
     default 25), answered as Navidrome does through its AudioMuse plugin:
     a `sonicMatch` list, each a song with its `similarity`; 404 without an
     AudioMuse. Beacon itself does not need them (connect asks AudioMuse
     directly), other apps do. AudioMuse's address and key come from
     connect's settings (`AUDIOMUSE_URL`, `audiomuse_api_key.txt`), not
     entered a second time (decided 2026-12-14). Built the same day, see
     "Phase 6 so far".
7. **Replacing Navidrome.** Moving over from another server (see "Moving
   over from another server"), downloads allowed
   per account (see "Downloads per account"), metrics.
   Only now does the README call it a replacement.
8. **Music from other servers.** An artist, album or song on a linked
   server, downloaded into the own library as files, where that server
   allows downloads (see "Downloading from other servers", asked for
   2026-12-14).
9. **Tags from MusicBrainz.** Proposals per album, written into the files,
   then renaming and importing; see `tagging.md`.

### Phase 1 so far

Built on `feature/own-library`, 2026-12-12: the service in `library/`, its
start in `start.sh` and the image, `test-library.yml`, Dependabot for Go.

- **Settings** (the prototype's, replaced in phase 3, see "Switched on by
  its mount"): `LIBRARY_MUSIC_FOLDER` switches it on, `LIBRARY_USER` and
  `LIBRARY_PASSWORD` are the one account, `LIBRARY_PORT` (7072),
  `LIBRARY_NAME`, `LIBRARY_SCAN_WORKERS` (16). The data goes to
  `CONNECT_DATA_DIR`. With a music folder, `start.sh` points
  `NAVIDROME_INTERNAL_URL` at the library and sets `SERVER_LOCK`, unless
  either is set already; connect needed no change.
- **Answered:** ping, extensions, music folders, artists, artist, album,
  song, genres, album lists, random songs, songs by genre, search3, stream
  and download (the file, with Range), covers, lyrics (`.lrc`, `.txt`, the
  tag), user, users, scan status and start. Similar songs answer empty,
  `scrobble` is accepted and not kept: those are phase 5. Favourites,
  playlists, the queue and radio stations came with phase 3. JSON and XML.
- **Checked against go-taglib before the first line:** LGPL-2.1 (wazero:
  Apache-2.0), both fine under GPL-3.0. Writing ReplayGain, `BPM` and Opus'
  `R128_*` lands where it belongs in MP3, FLAC, M4A, Opus and Ogg (ID3
  `TXXX`/`TBPM`, MP4 freeform/`tmpo`, Vorbis comments), read back by mutagen.
  It changes more than that, though, so it only reads; see "Phase 2 so far".
- **Compared with Navidrome 0.65** over the same 19,736 files (2026-12-12):
  the same 12,613 albums; 14 of them named differently, 6,047 artists
  against 6,014. What it found and changed here:
  - MusicBrainz' release comment arrives from ID3 as
    `MUSICBRAINZ ALBUM COMMENT`, spaces and all; it is read now. Albums carry it as their
    version and are named with it, "Duran Duran (debut album)", as
    Navidrome does by default: two albums of one name stay apart in every
    app.
  - "feat" and "ft" split a credit without their dot and in any case
    ("Feat."), Navidrome's full set.
  - When an album's songs disagree on its name, artist or version, most of
    them win, the first track among equals; an artist with one MBID is
    named as most of its credits spell it.
  - `[Various Artists]` stays as tagged: Picard's own setting, chosen on
    purpose.
  - A library read with an older tag reader (`tags.ReadVersion`) has every
    file read again on its next scan; this is how the fixes above reached an
    existing library, and every album id survived it.
- **Left different on purpose**, each seen in the comparison:
  - Without an album artist, a song's first artist stands in, not its whole
    credit: "A" and "A feat. B" stay one album. Navidrome splits them.
  - One artist per MBID: "Michael Mittermeier & Friends" with Michael
    Mittermeier's MBID is Michael Mittermeier. Navidrome lists both names.
  - A stray `ALBUM ARTIST` tag (with a space, next to a proper
    `ALBUMARTIST`) is ignored; Navidrome adds it, "Avicii • Various
    Artists".
  - Where an album's songs disagree, the majority decides, Navidrome takes
    the last file by path: the remaining 14 album names, all mixed tags.
  - Navidrome's album list counts gone files ("Harvest Moon", 2 songs, of
    which `getAlbum` returns 1); here a gone song is not counted.
  - A song's cover is its album's cover (`al-` id), not one per song
    (`mf-`): one picture per album for every cache on the way.
- **Measured** on a real library of 19,736 files over SMB from a workstation
  (the worst case; in the image the music is usually local):

  | What                               | Result                                                                                       |
  | ---------------------------------- | -------------------------------------------------------------------------------------------- |
  | First scan                         | 12 min 22 s, ~28 files/s; reading every file again 10 min 30 s                               |
  | Rescan, nothing changed            | 16 s, nearly all of it listing the share                                                     |
  | Memory                             | ~140 MB                                                                                      |
  | Album list, 100 albums             | 9 ms                                                                                         |
  | All songs, a page of 100 (search3) | 50 ms                                                                                        |
  | Search for a word                  | 29 ms                                                                                        |
  | getArtists (6,045 artists)         | 75 ms                                                                                        |
  | Browsing during the scan's writes  | 60-130 ms, no stalls (~60 ms of it was then hashing the password on each call, since cached) |

  The share is the limit: 8 and 16 readers read equally fast, and TagLib
  needs 0.5 ms of CPU a file. Without WAL, browsing did not stall while the
  scan wrote (writes come in batches of 200), so it stays without.

- **Signed in to through Beacon's UI** (2026-12-12), with connect and the
  web UI from the working tree in place of the image: the login is fixed to
  the library, Home, an album page and playing a song work, the waveform
  included. That showed "Recently added" as the whole library in name
  order, since the first scan stamped every song with its own time: on the
  first scan (also one cut short, or one that found nothing because the
  share was not mounted yet) a song now counts as added when its file was
  last modified, and an album as added with its earliest song, also when it
  gets a new id.
  Left for the first live test after phase 3: `start.sh` starting it in
  the image.

### Phase 2 so far

- **ReplayGain measured in Go** (`library/internal/loudness`), not yet
  written anywhere: BS.1770 at the file's own rate (the K-weighting
  computed for any rate, as libebur128 does, instead of resampling to
  48 kHz), album gain gated over all of the album's blocks, true peak by
  libebur128's 4x interpolation. Decoded to 32-bit float, so the bundled
  ffmpeg gained the `f32le` muxer and `pcm_f32le` encoder. Mono counts as
  the two equal channels it plays on ("dual mono", r128gain's default; what
  rsgain does is not documented), so it is not turned up 3 dB too far.
- **Checked against ffmpeg's `ebur128` filter** in the suite (FLAC, MP3,
  Opus, mono: within 0.1 LU and 0.15 dB of true peak), and **against the
  ReplayGain already in a real library's tags**, 258 songs over SMB:

  | What                  | Difference to the tags (ours - theirs)                  |
  | --------------------- | ------------------------------------------------------- |
  | MP3 track gain, n=163 | mean -0.05 dB, mean absolute 0.07 dB                    |
  | FLAC track gain, n=64 | mean -0.09 dB; `ebur128` agreed with ours on one        |
  | Album gain, 12 albums | mean -0.06 dB, all within 0.14 dB                       |
  | Mono track gain, n=11 | -3 dB: the tags count mono once, we twice               |
  | Peak                  | higher: the tags hold sample peaks, ours are true peaks |

  The few larger differences are files whose tags have a peak of 0, written
  by something else.

- **Speed:** ~500x real time per core for the meter itself (a 2.5 min FLAC
  in 0.3 s, decoding included), after skipping the interpolation where no
  sample nearby comes close to the peak so far. Over SMB with 8 at a time,
  258 songs took under 4 minutes.
- **BPM measured in Go** (`library/internal/tempo`), not yet written
  anywhere: connect's beat analysis (spectral flux at 11025 Hz, the
  autocorrelation scored with its multiples, the period refined by how
  sharply the onsets fold onto it), over the middle 120 s, folded into 70
  to 180. **A song it is not sure of gets no value**: too little beat
  (confidence under 0.3), or a related tempo nearly as likely (the double
  or half, 3:2, 4:3, within a margin of 1.1). Compared with essentia's
  values in the tags, chosen on ~630 songs of 16 genres and checked on
  another ~630:

  | Rule                              | Songs with a value | Of them as essentia | An octave off | Otherwise off |
  | --------------------------------- | ------------------ | ------------------- | ------------- | ------------- |
  | Every song                        | 99%                | 88%                 | 7%            | 4-5%          |
  | Confidence 0.3, margin 1.1 (used) | 83-84%             | 94.5-94.8%          | 2.7-3%        | 2.5%          |
  | Confidence 0.5, margin 1.15       | 70-75%             | 95.8-96.8%          | 1.6-2.3%      | 1.6-1.9%      |

  Agreement with essentia is not accuracy: essentia is often an octave off
  itself. In a blind test of 26 disagreements (clicks at both tempos over
  the song), ours fitted 9 times, essentia's 5, neither 12, with the
  listener often unsure. So BPM is not clearly worse, and ships. Most of
  what remained off before the margin covered 4:3 was the beat counted in
  triplets (Flo Rida's "Whistle" at 139 instead of 104). The rest is
  octaves people disagree on too, and 2-4% from live tempo drift or from
  measuring only the middle. ~400 songs a minute over SMB.

- **After the review (2026-12-12):** sharpness alone was sure of a beat
  in one hit or a few irregular ones (any period folds them sharply). Now
  a beat also has to be played on a quarter of its grid's beats, and the
  two halves of the onsets must not put it a third of a beat apart.
  Measured again on the same ~1,260 songs:

  | Rule                                      | Songs with a value | Of them as essentia | An octave off | Otherwise off |
  | ----------------------------------------- | ------------------ | ------------------- | ------------- | ------------- |
  | Confidence 0.3, margin 1.1 (above)        | 83-84%             | 95.3-96.6%          | 1.9-2.4%      | 1.5-2.3%      |
  | Halves within 25 ms (connect's check)     | 69-72%             | 96.7-97.7%          | 2.1-2.4%      | 0.2-0.9%      |
  | Halves not a third of a beat apart (used) | 81-83%             | 96.7-97.6%          | 2.0-2.5%      | 0.4-0.8%      |

  (The first row differs a little from the table above, which classed
  "an octave off" and "otherwise" with another tolerance.) The 25 ms check
  dropped 147 songs essentia agrees with for 17 wrong ones: in most of them
  the halves sat half a beat apart, the offbeat taking over in one half
  (the snare on 2 and 4), with the tempo right. The wrong tempi sat within
  0.02 of a third of a beat, a triplet grid. Coverage rejected none of the
  real songs; it is there for the sparse cases of the suite.

- **Writing into the files** (`library/internal/tagwrite`). TagLib's own write, as go-taglib calls it, was tried
  first and dropped: it makes every ID3v2.3 tag a v2.4 one, adds an ID3v1
  tag to every MP3, and lays the whole tag out anew, cover included (on
  real files, 18 MB rewritten for five values). So the two formats that
  are 98% of a real library get writers of their own that touch only the
  frames and comments written, and so does every other format the
  scanner reads but raw AAC (no tags TagLib reads). Shorten and DSDIFF
  (`.shn`, `.dff`) are not read at all; they come when somebody has
  them (decided 2026-12-12).
  - **MP3, ID3v2.3 and 2.4:** a value is replaced in its frame, in that
    frame's encoding and with its terminator, so a value of the same
    length keeps the frame's length and nothing after it moves. A new one
    goes at the end, into the padding. The version stays, an ID3v1 or APE
    tag at the end is not touched. Left alone (not written): v2.2, a tag
    unsynchronised as a whole, compressed or encrypted frames among those
    written, a CRC, a footer, and v2.3's extended header, past which TagLib
    reads no tags at all, so the library would never see the value.
  - **FLAC:** the Vorbis comment takes its room from a padding block.
    When a cover sits between the two, the old comment becomes padding
    and the new one goes where the padding was, instead of the cover
    moving.
  - **Ogg Vorbis and Opus** (`.ogg`, `.oga`, `.opus`): the comment
    header's pages are laid out again, as many as before when the packet
    fits, so the audio pages keep their numbers; otherwise every later
    page of the stream is numbered again, its checksum with it. Opus gets
    R128 gains (1/256 dB against -23 LUFS) and no peaks, as RFC 7845
    asks, unless the file already has ReplayGain's keys; its padding, when
    it has some, gives way. FLAC in Ogg, Speex and files of several
    streams are left alone.
  - **MP4** (`.m4a`, `.m4b`, `.mp4`, `.alac`): freeform items
    (`----:com.apple.iTunes:replaygain_track_gain`) and `tmpo`, in
    moov/udta/meta/ilst. A movie box that changes length takes the room
    from a free box in meta or right after it; failing that, with the
    audio after it, every chunk offset moves along. Fragmented files are
    left alone.
  - **WavPack, Monkey's Audio, Musepack:** the APEv2 tag at the end,
    before an ID3v1 tag. It has no room to spare, so a value of a new
    length goes by copy. APEv1 is left alone.
  - **WAV and AIFF:** the ID3 chunk, where TagLib reads these formats'
    tags, and the form's size. TagLib reads a WAV's ID3 tag instead of
    its INFO list, not besides, so a new tag takes the list's fields
    along; a field it cannot carry, or a file whose chunks do not add up
    (three of three real WAVs, each with a DivX trailer), is left alone.
  - **DSF:** the ID3v2 tag at the end, and the header's file size and
    pointer to it.
  - **WMA:** the extended content description, the header's padding
    object giving way. TagLib reads the tempo there but no ReplayGain at
    all, so the gains go in foobar2000's spelling (`replaygain_track_gain`),
    which the players that read them in WMA read, and the scanner reads
    them itself. A value kept in the header extension's metadata objects
    leaves the file alone.
  - **In place or by copy:** when every changed stretch keeps its length,
    only the bytes that differ are written, after the journal (in
    `library.db`) has them old and new. A restart after a crash puts back
    the old bytes of a write cut short, all of its stretches or none,
    keeps one that got through, and leaves alone one someone else has
    written over since. Otherwise, and when more than 1 MB would change (a
    value of a new length before a big cover), a copy with the new head
    and the untouched audio replaces the file by rename, with owner,
    permissions and extended attributes, or not at all.
  - **Checked** on copies of 12 real files (6 MP3, 6 FLAC, covers up to
    18 MB), every value overwritten: 11 written in place, 17 to 2,100
    bytes changed where the new values were as long as the old; the one
    whose shorter value would have moved an 18 MB cover went by copy. The
    decoded audio identical (MD5), the values read back by TagLib and
    mutagen, ID3v2.4 and the covers kept. The other formats on copies of
    the real library's few (3 Opus, 3 M4A, 3 WMA): all written, the audio
    packets identical, every other tag TagLib read still there, every
    second write in place; the WMAs and one M4A changed up to 230 KB in
    place, a cover sitting between the values and the room taken.

- **The measuring job** (`library/internal/measure`). Started by hand
  only, for everything not yet measured, a selection of albums, or with
  overwriting for every album, from the tools page (phase 3).
  - **Album by album**, so the album gain is over all of its songs, a song
    in a format not written included. It gets one only when every song
    could be decoded (a song too short for a gain of its own still
    counts, its blocks and peak are part of the album), and only where none of its songs has one yet (or
    when overwriting): a new value next to old ones would make the
    album's songs disagree, and the run lists the album instead.
  - **What is measured:** a song is skipped when it changed since the
    last scan (the next scan reads it first). After a write the file is
    read again and stored with its new modification time, so the next
    scan does not read it. Each song keeps the file state it was measured
    at, so a song with no tempo to be sure of, or too short for a
    loudness, is not decoded again on every run.
  - **In the background:** two songs at a time, the decode at a lower
    priority (Linux gives it the disk's lower priority with it); it waits
    while a scan runs and can be paused and stopped between songs. A
    hardlinked song still counts for its album's gain, and is listed. A
    library mounted read-only is left out and named.
  - **Its API** (`library/internal/api`), the service's first own one:
    JSON under `/library/v1/` (the service's info with each library's
    writability, the run's status, start, pause, resume, stop). Signed in
    to the Subsonic way, so connect passes on the session's own
    credential, and an admin's only, so it is safe without connect in
    front. connect forwards it as `/own-library/*`, only for a session
    signed in to the own library and only for its admins; the service's
    refusals keep their key (`{"error": "running"}` becomes the detail),
    and a refused credential there is a 502, not a sign-out. A problem
    is a key (`changed`, `hardlinked`, `unsupported`, `mixed_album_gain`,
    `unreadable`, `failed`) for the page to word, and a library is named,
    never its path in the container.
  - **Checked** on copies of three real albums (27 songs, MP3 and FLAC),
    every value overwritten: 17 s, the gains within 0.1 dB of the tags'
    (different taggers, see the table above), the next scan read none of
    the files, the decoded audio identical.

### Phase 3 so far

- **What each account keeps** (migration `0004_user_data.sql`):
  favourites (the time first starred is kept when starred again) and
  ratings for songs, albums and artists, on every song, album and artist
  an answer lists; `getStarred2`, and the album lists `starred` and
  `highest`. Playlists with Navidrome's rules: one's own and everyone's
  public ones are listed, only the owner changes or deletes, someone
  else's private one is not there at all. The queue per account, by id or
  by index (`indexBasedQueue`), the same song twice included. Radio
  stations shared by everyone, changed by an administrator only, as on
  Navidrome.
- **A song gone missing or out of an account's reach** drops out of what a
  playlist or the queue shows and keeps its place: it is back when the
  file is. `songIndexToRemove` counts the songs shown, so a client removes
  what it sees. The marks stay too, named by the song's id.
- **In the renderer** `capabilities.ts` keeps only similar songs and the
  play statistics off for the own library, until phase 5.
- **Accounts and passwords** (migration `0005_app_passwords.sql`, as in
  "Accounts and passwords" above): `/rest/` takes generated passwords
  only, by `p` or by token, never the account password. They are sealed
  with AES-GCM under `library-secret.key` in the data folder, made on the
  first start; the row's id goes in as additional data, so a sealed value
  copied onto another row opens nowhere. `POST /library/v1/sign-in` is the
  one route open to anyone: account password in, a password for this
  sign-in out, named after the browser and system ("Beacon, Firefox on
  Linux"). connect's `POST /own-library/sign-in` asks first, without a
  login, whether the server is the own library at all, so the password
  never goes anywhere else; anything that does not answer that way (a
  login page in front, a certificate) is left to `/config`. Logout revokes
  the sign-in's password; an app's survives its sign-out. The account
  changes its own password with the current one; an administrator makes,
  deletes, promotes and gives new passwords to accounts, never taking the
  last administrator away and never deleting itself. Every route below
  `/library/v1/` says who may call it in the access table of
  `api_test.go`, and connect leaves that decision to the library. In
  Settings: the password under General's account with "Where you are
  signed in" below it, "Music apps" (the app passwords) on Connections,
  "Accounts" on General for administrators. Split on 2026-12-14: one
  section for both read as a second kind of the device keys beside it. A
  paired desktop's password is left out of Music apps; it goes with its
  key.
- **Not renamed (decided 2026-12-13).** connect and the renderer keep
  settings, play history, paired devices and some forty local settings by
  user name, and would lose them. The rename comes as a step of its own
  that moves all of that along; until then the API refuses a new name too
  (the store's `ChangeUser` can already do it, in one transaction with the
  other fields). The environment's account is only made at the first
  start, so what the settings change about it survives a restart.
- **Kept in check:** an account keeps its 20 most recently used sign-ins,
  for browsers that never log out. connect stops asking the library after
  10 wrong passwords in 5 minutes per address and per account, and passes
  the client's address on, so the library's log line works for CrowdSec or
  fail2ban. `/rest/`'s refusal tells another app to use an app password.
- **Setup code** (migration `0006_setup_code.sql`): while there is no
  account, every start writes a new code to the log; only its hash is
  kept. On an instance locked to the library, the login page asks connect
  (`/own-library/setup`, without a session, sent only to the locked
  address) and shows the first-start form instead of the login: the code
  first, which unlocks the folders below the music root, then
  administrator, password, library name and folder. Administrator and
  library are made in one transaction, and the answer is a sign-in, so
  the form logs straight in. The code stands framed
  and in colour below the log line (`NO_COLOR` turns the colour off). Where
  a first scan has pushed it out of sight, `beacon-library setup-code`
  gives a new one in its place. With an
  account, `setup-code` writes a reset code that lasts an hour; while it waits, the login page offers "Reset
  administrator password". A wrong code costs a second in the library and
  counts against the address in connect (10 in 5 minutes). connect sends the setup only to a locked server
  that answers as Beacon's library, at `NAVIDROME_INTERNAL_URL` if set:
  start.sh has to point that at the library, since nginx passes only
  `/rest/` on.
- **Libraries** (Settings, Library, for administrators): a name, a folder
  right below the music root (or all of it), and the accounts that see
  it, all of them ticked for a new one. The same choice the other way
  round is with the account (Settings, General), as Navidrome's account
  form has it: a new account sees every library unless unticked, and an
  account's menu changes them later (`libraries` in `POST`/`PATCH
  /users`, in one transaction with the rest; left out of a `POST`, the
  account sees none, left out of a `PATCH`, its libraries stay). A library
  or account deleted while the other's form is open is refused under
  `unknown_library` / `unknown_user`, and the form loads the list again. The two sections tell each
  other, since both are mounted at once. Overlapping folders are refused,
  and the folder is chosen once: another folder is another library. A new
  library is read right away, after the running scan if there is one.
  Deleting one takes its songs and what accounts kept about them
  (favourites, ratings, playlist and queue entries), since a song's id is
  new when its folder comes back; it waits for no scan but holds them
  off while it runs (`Scanner.WhileIdle`), and is refused while a scan or
  a measuring run is going. The files are never touched. Folders are the
  music root or a folder right below it, no deeper, and no symlink, which
  the scanner would not follow.
- **The first libraries follow the mounts** (`/proc/self/mountinfo`):
  folders below `/music` mounted on their own (`/nas/music:/music/music`,
  `/nas/import:/music/import`) are offered as a library each, named after
  the folder, and that is the default from two of them on; a collection
  mounted at `/music` itself is one library, with no folder asked, as its
  folders are artists. Anything else offers the folders as before.
- **Other servers beside it:** signed in to directly from the login page,
  or linked (`docs/plans/multi-server.md`), as on any Beacon without a
  lock.
- **The last administrator stays one:** the library refuses it, and the
  settings do not offer it.
- **No settings in the environment** (point 6): `LIBRARY_MUSIC_FOLDER`,
  `LIBRARY_USER`, `LIBRARY_PASSWORD`, `LIBRARY_NAME`, `LIBRARY_PORT`,
  `LIBRARY_DATA_DIR`, `LIBRARY_ADDRESS` and `LIBRARY_SCAN_WORKERS` are
  gone. The music is `/music`, the data `CONNECT_DATA_DIR` (else `/data`,
  which `docker exec ... beacon-library setup-code` needs, as it does not see what
  start.sh exported), 16 readers. `LIBRARY_PORT` stays (7072, on
  127.0.0.1): Beacon runs on the host network, so another service on the
  host may hold the port, and Docker cannot move it. Flags
  (`-music`, `-data`, `-listen`) are for running it outside the image.
  An installation of the prototype keeps its account and its library;
  a library whose folder was not `/music` points at nothing until it is
  deleted and made again from `/music` in the settings. With the library,
  `start.sh` sets `BEACON_OWN_LIBRARY`, and the login page and the
  settings name it instead of showing 127.0.0.1. connect asks for the
  setup only then, so no other server that is slow or down holds up the
  login page. A library whose folder the last scan could not read
  says "folder not found" in the settings instead of "being read".
- **Switched on by the mount** (`start.sh`): a mount at `/music` or below
  it in `/proc/self/mountinfo` starts the library, unless the compose file locks the
  login to another server (`SERVER_LOCK` true), which the log then says.
  The decisions sit in `start-library.sh`, tested by
  `connect/tests/test_start_library.py`. With the library on, `start.sh`
  sets `BEACON_OWN_LIBRARY` and `BEACON_LIBRARY_URL` (until 2026-12-13
  it pointed `NAVIDROME_INTERNAL_URL` at it and set `SERVER_LOCK`), and
  includes
  `ng.library.conf.template`: `/rest/` to the library, without connect's
  token, with the client's address as `X-Real-IP`, taken from
  `X-Forwarded-For` only behind the proxies in `TRUSTED_PROXIES`. Without
  the library the include folder is empty. Checked with `nginx -t` both
  ways and a request through it; not yet in the image.
- **Watcher and schedule:** every library is scanned hourly, the base,
  since NFS, SMB and FUSE send no file events; a scan with nothing changed
  only lists the folders. Local folders are also watched (fsnotify, every
  folder below the library, new ones as they appear): a scan follows five
  seconds after the changes stop, at the latest a minute into a long copy.
  Network folders are not watched at all, which spares walking them;
  mode changes and hidden files count for nothing; at the kernel's watch
  limit the rest is left to the schedule, with a warning. While measuring
  runs, neither the watcher nor the schedule starts a scan: its own writes
  would start scan after scan, each of which measuring waits for, and a
  scan between the two renames of a write by copy takes the song for gone.
- **Backup:** `library/backups/`, next to `library.db`, daily, made at the
  start when the newest is a day old, the last 7 kept, by `VACUUM INTO`
  (consistent while in use), with `library-secret.key` beside them. A
  different key there is the one the earlier backups need, and the key in
  use was made anew (the data folder restored without it): the old one
  stays as `library-secret.until-<date>.key` instead of being overwritten
  (since 2026-12-15).
  Before a newer version changes the schema it copies the database as
  `library-schema-N.db`, never pruned, so the older image can be gone back
  to. They help against a mistake or a broken update, not against losing
  the data folder. Restoring: stop the container, put the copy in place of
  `library.db` (and the key in place of `library-secret.key`), start it.
- **Paired devices.** A device key seals the login of the session that
  made it (`core/media_login.py`), which on the own library would be a
  sign-in password, revoked when that browser logs out. A key with the
  library right gets an app password of its own instead ("Beacon key:
  ..."), whose id connect keeps beside the key and revokes with it.

- **The tools page** (`/tools`, `views/ToolsView.vue`): for the own
  library's administrators, beside Settings in the rail, as it is work on
  the files rather than a place to listen; the duplicates join it in
  phase 4. Measuring there: per library how many songs have ReplayGain
  (both gains) and BPM, how many a run would take on, how many got a
  track gain but no album gain, how many got no value, and how many are
  in formats not written (`GET /library/v1`, `store.Coverage`, each song
  in one of them); a read-only mount is said so, and nothing can be
  started where no song is in a format written. The bars are over every
  song, those not written too. The counts are a pass over every song
  (0.2 s at 100,000), so a run refreshes them every 30 s.
  A run is started for what is missing or everything again, hardlinks
  only when ticked, then followed every two seconds with pause and stop.
  What it left alone is listed, the first 500 there and every one in the
  log. Albums are not picked one by one yet; the API can.

### Phase 4 so far

- **The search** (`library/internal/duplicates`, migration
  `0007_duplicates.sql`), started by the admin, in the background, one
  at a time: the passes of "Duplicates" above, the first three taken over from
  beacon-tools with its thresholds. The same file is the same bytes:
  only files of a size another one has too are read and hashed, so a
  library without such copies is barely touched, and a hardlink of a file
  already read is the same file, not a copy. The tags pass compares whole
  titles, so a remaster or a radio mix joins the original only by its
  recording id, and "Song (Part 2)" never joins "Song". Its groups
  replace the last search's in the database; a group with fewer than two
  copies left since is not listed.
- **Resolving a group** keeps one copy: every account's favourites (the
  earlier one where both were) and ratings (the kept copy's where both
  were) go to it, and an album's marks when it loses its last song to
  this and the kept copy has an album (otherwise they stay, as with any
  song gone missing). In a playlist the kept copy takes the other's
  place, and a playlist holding both keeps one entry; each one changed
  counts as changed, which clients cache by. A queue keeps both entries,
  as the song twice: it is an order of play, not a set. The others are
  marked missing, their files moved into `.beacon-duplicates/` of their
  library at the same path, a taken name getting `_1`, never overwritten
  (`RENAME_NOREPLACE`, looked at first where the file system lacks it).
  Refused while a search, another decision, a scan or a measuring runs,
  and when a copy changed since the scan; a search is refused while a
  decision is made. A scan follows once no decision came for a minute,
  and not while measuring, which regroups the albums: one right away
  would refuse the next. A group whose suggested copy went with another
  group suggests the best copy still there.
- **Safe to cut short** (migration `0008_duplicate_journal.sql`): each
  move is written down with its exact target before any is made, and the
  transaction that carries the history removes that record. A move that
  fails puts back those done; a crash between the moves and the commit
  leaves the record, and the next start puts the files back, since the
  history never moved. A file that cannot go back keeps its record and
  is tried again at the next start; one whose old place holds a new file
  stays in the duplicates folder. "Cut short" means the process stopping:
  neither the record nor the renames are flushed to disk on their own,
  so a power cut can still reorder them (the files stay in the duplicates
  folder either way, nothing is lost).
- **connect** carries its own plays of the moved copies to the kept one,
  with all it shows of it: title, artist, album, length, cover, artist
  link and genre, since the charts count by name
  (`play_history.carry_songs`, migration `0009`). The library keeps every decision
  until connect acknowledges it, and connect catches up after every
  decision and every listing, so a lost answer costs a later pass, never
  the plays; a decision that fails does not hold up the others. Plays
  are found by the account's server address, which for
  the own library is the locked one of every session. Lyrics offsets
  stay with their copy: they correct one file's timing, and another
  file's silence differs.
- **API:** `GET /duplicates` (kind, words, a page of 20), `GET`/`POST
  /duplicates/search`, `POST /duplicates/search/stop`, `POST
  /duplicates/{id}/resolve` with the copy to keep, `GET
  /duplicates/resolutions` and `DELETE /duplicates/resolutions/{id}` for
  connect. connect's pass-through hands a call's query on without
  Subsonic's own parameters, so a query can neither replace the
  credential nor bring a password beside the token.
- **Fingerprints** (`duplicates/fingerprint.go`) decide every two copies
  more than 2 s apart: chromaprint's raw fingerprint from the bundled
  ffmpeg's `chromaprint` muxer. Two ways to match:
  - **The same audio**, compared bit by bit at every alignment the
    difference in length allows, under 15 % of bits differing (one
    recording 5 s later and re-encoded: about 5 %, another tune: about
    46 %). An alignment has to overlap 80 % of the shorter copy: with
    lengths far apart, a shift leaving a value or two would match by
    chance (one random pair in about 200,000).
  - **An edit** (a radio edit against the album version, a longer intro,
    a cut verse), which no single alignment fits: the shorter copy is
    found in the longer in pieces of 32 values (about 4 s), each at
    whatever offset fits it under 20 % of bits differing, and has to be
    found to 80 %.

  beacon-tools asked fingerprints only up to 15 s (5 %) apart, which
  missed every radio edit. Lengths alone cannot decide either: files
  tagged with one recording id are often different songs, up to ten at
  a time ("Song (1)" ... "Song (10)" from a tagger's name clash).
  Measured 2026-12-13 on the test library (19,700 songs), over the
  1,110 pairs of the same tags or recording id more than 2 s apart:
  685 found to 0 %, 26 to under 20 % (different songs, the mistagged
  sets among them), 78 between 20 and 80 %, 321 above (the radio edits
  of the three examples reported: 92-100 %). The old rule matched 12 of
  them. With 25 % per piece, songs that matched nothing before start to
  reach 80 %; 20 % keeps them under 20 %. The pairs between stay apart:
  other masterings or recordings that cannot be told from different
  songs without listening. All 1,110 pairs take 13 s; fingerprinting
  the 1,760 files over SMB takes far longer.

  A fingerprint has to cover 90 % of the song, allowing for the first
  2.6 s, which chromaprint spends as a run-up. Kept per song for as long
  as the service runs. An ffmpeg without the muxer is said once in the
  log, and lengths more than 2 s apart stay apart. chromaprint 1.6.2 is
  built from source with its own KissFFT in all three ffmpeg builds
  (`build/ffmpeg/`), statically; checked in a throwaway Alpine container
  with the Dockerfile's steps, macOS and Windows not built yet.
- **Tools page** (`components/tools/DuplicatesSection.vue`, its controls
  on the left under the measuring, its groups on the right): a search
  started and stopped by hand, followed with its phase; the last search's
  groups twenty at a time, by kind and words; per group artist and title,
  then each copy by format, bitrate and length, plus whatever else sets
  the copies apart (sample rate, bit depth, album, library), what differs
  marked; path and size below, and how many favourites, ratings and
  playlists each has; the suggested one
  chosen until another is. Keeping one lists the page again; a group gone
  meanwhile drops out without a word, a refusal (changed, busy, running,
  move failed) says why. Functional only; the polish comes once the
  feature stands.
- **The same sound under other names** (kind `sound`, migration 0050): a
  fourth pass over the best copy of each set so far and the songs without
  tags. It groups by the AcoustID the sound check or the tagging stored
  (`song_sound`, only the sure ones) and asks AcoustID nothing. AcoustID
  files two songs under one id now and then, so the fingerprints of the
  files themselves always decide, also at the same length; without them
  nothing is grouped. Another version in the title keeps songs apart as
  everywhere. The copy kept keeps its tags, and the better file may be the
  one with the wrong name: so the card shows each copy's name, marks the
  one the sound check heard as another song and leads to its tags.
  "Accept all suggestions" takes these groups too (first left out, changed
  2026-12-25): a misnamed copy that stays is still on the sound check's list,
  so its tags can be corrected afterwards. The question before it lists the
  kinds with their number, and each can be left out.
- **Not duplicates:** a group can be kept apart instead (`POST
  /duplicates/{id}/apart`). Its copies that are there are stored as pairs
  (`duplicate_apart`, migration 0010), and a search leaves out a group whose
  copies are all apart, read in the same transaction that stores the
  search, so one kept apart while it ran does not come back with it. A copy
  that is not joins, or a missing one returns, and the group shows again.
  "Search again with the groups kept apart" (`DELETE /duplicates/apart`)
  forgets every mark and starts a search, since the groups were never in
  the list; the listing says whether there are any. Marks of songs gone
  with their library go with the next search. Left as they are: a copy
  missing when the group was kept apart is not marked (nobody saw it), a
  mark outlives resolving an overlapping group (the button clears it),
  and the marks are pairs, n(n-1)/2 for a group of n, all read by each
  search, which is nothing at a few copies a group.

### Phase 5 so far

- **Plays** (migration `0011_plays.sql`), as Navidrome keeps them:
  `scrobble` with `submission` (the default) counts a play of the song
  and of its album per account, and moves their latest play to its time
  unless a later one is there (an app sending what it kept offline). A
  `time` ahead of the clock counts as now. Songs and albums carry
  `playCount` and `played`, `getAlbumList2` answers `recent` and
  `frequent`, and resolving duplicates adds the copies' plays up. Every
  play is also logged (`play`): the counts can be rebuilt from it, and it
  is the outbox below. Artists are not counted: no answer shows it, and
  the log keeps it possible.
- **Now playing:** `scrobble` with `submission=false` lists the song for
  that player (account, `c` and user agent) until it is over, five
  seconds past its end, as Navidrome does; in memory only.
  `getNowPlaying` lists every account's songs the asker may see, the
  latest first, with Navidrome's fields.
- **Other apps' plays in Beacon's play history:** Beacon writes its own
  there itself, so only plays signed in with an app password (another app,
  a paired desktop) are handed on, by the library to connect's
  `POST /library-plays` (`internal/playreport`), filed under the account
  of that name at the library's address. A play stays marked until
  connect took it, sent at once, again every ten minutes, and after a
  failure at a growing interval. connect stores a play it already has
  from another path once (a paired desktop syncs its own log too). The
  route sits beside CONNECT_TOKEN, which nginx adds to every request from
  outside: start.sh hands both processes a token of their own,
  `BEACON_LIBRARY_TOKEN`, and the library connect's address by `-connect`.
- **Scrobbling** (`internal/scrobbling`, migration `0012`): an account
  adds ListenBrainz (a user token) or another service with ListenBrainz's
  API at an address of its own (Maloja at `/apis/listenbrainz` with an API
  key, Koito, ...), in Settings > Services. The token is checked with the
  service before it is kept, sealed like app passwords. Every play from
  then on, Beacon's and other apps' alike, waits per service in
  `scrobble_queue` and goes in batches of 100, oldest first, with what
  Navidrome sends (the MusicBrainz ids among it). What is playing goes
  once, without a second try. A service that is away or busy is tried
  again at a growing interval, or when it says (`X-RateLimit-Reset-In`).
  The token is checked with `validate-token`; where that answers a page
  instead of JSON, as ListenBrainz now does for GETs, by submitting an
  empty import, which the service refuses only after the token passed.
  Only ListenBrainz's own JSON answer counts ("ok", or a 400 complaint not
  about the token), so a page that takes every POST is not taken for it.
  The cloud metadata addresses are never dialled, link-local or not.
  Unlike Navidrome, a token that stopped working keeps the plays: the
  settings say so, and the same address with a new token sends them. Only
  a play the service refuses to read (400, 413, 422) is dropped, found by
  sending the batch again play by play. A batch that stays in the queue
  after it went is a failure, not a loop that sends it again.
- **Any address, within limits:** every account may name an address,
  plain `http://` in the house included, so the server sends where an
  account says. It follows no redirect and never dials a link-local
  address (a cloud host's metadata service). A token that no longer opens
  (a database moved without `library-secret.key`) shows as a token problem
  instead of a silent wait. What is playing goes one request at a time per
  account; a player reporting faster only moves the latest song up.
- **Similar songs, top songs, similar artists, artist pictures**
  (`internal/similar`, migration `0014`), as Navidrome with its default
  sources (Deezer, ListenBrainz, then the library itself), no key needed:
  - *Sources.* ListenBrainz by MusicBrainz id: similar recordings and
    similar artists (its labs API, Navidrome's algorithm). Deezer by name:
    the artist (an exact name match, most fans first), related artists,
    top tracks, the picture. Last.fm is left out (it needs a key), and so
    are biographies: Deezer has them only behind an undocumented anonymous
    login (decided 2026-12-14). Beacon shows biographies through connect
    anyway. ListenBrainz's main API answers anonymous GETs with a page
    that verifies a browser (measured 2026-12-14; its labs API and POSTs
    are not affected), so an artist's top recordings came from Deezer
    alone. It answered plain GETs again on 2026-12-21, and with Deezer's
    public API possibly ending in January 2027 (a community manager's
    word, not confirmed by Deezer) LB Radio is now asked
    where Deezer has none: once per answer, a mix's artists together,
    since it takes seconds. Should the page come back, it is as before.
  - *Matching* what they name onto the library: the recording id first,
    then title and artist folded, with additions that name no other
    recording left out ("(Remastered 2011)", "- Radio Edit", "feat. ...";
    "(Live)", "(Part 2)" or "- Remix" stay); among several copies the one
    on the named album, then one not on a compilation. Only songs the
    account's libraries hold.
  - *Similar to a song:* ListenBrainz's similar recordings, topped up from
    the similar artists' top songs (weighted exactly as Navidrome: weight
    `perArtist*(4+bonus)` less 4 per rank, bonus 10 for the artist
    itself, so its list barely falls off and outweighs the others), then
    from songs sharing
    a genre. Navidrome goes to the genre before the similar artists; the
    artists sound closer. *To an album:* five of its songs as seeds,
    merged and shuffled. *To an artist:* the weighted top songs of it and
    its similar artists, then its own songs as seeds.
  - *Kept:* per artist, Deezer's id, the picture's address, similar
    artists (name and id), refreshed after a week in the background; a
    request never waits for one that is stale, only for one never asked.
    A service busy, failing on its side or too slow: nothing kept, asked
    again soon; the background pass goes on with the next artist and
    pauses only when told to come back later. While Deezer is away,
    ListenBrainz's similar artists are used all the same, by the
    MusicBrainz id connect finds for the exact name where the files have
    none (one request a second, so only where Deezer names nobody). An answer not
    understood or a refusal (401, 403, 404, an error object) leaves
    Deezer's part as it was kept before until the refresh a week later, so
    one artist never holds up the rest and a Deezer that closes its API
    (possibly in January 2027) takes no picture away. The picture's
    check failing leaves the one known, else the album's cover.
    Similar recordings and top songs are kept in memory for an hour, since
    Beacon asks again whenever its queue runs low.
  - *Pictures:* an artist Deezer has a picture of gets it as its cover
    (`ar-<id>_<hash of the address>`, so a new picture is a new id),
    fetched once into the cover cache on disk (no new cache), only from
    Deezer's image host; else an album's cover as before, also when the
    picture cannot be fetched. An artist Deezer has none of gets
    Fanart.tv's `artistthumb` (`fanart.go`, table `artist_fanart`,
    2026-12-21), found by a background pass of its own through connect's
    `GET /library-artist-picture`, which has the keys and looks up a
    missing MusicBrainz id by the exact name. An artist Deezer has not
    answered about within an hour is asked about too, so new artists get
    pictures should Deezer's API go. When to ask again is kept with the
    answer (`ask_at`, migration `0030`): a month after a picture, a week
    without one, three months for a name MusicBrainz does not know, an
    hour when nobody answered. A busy MusicBrainz is left alone for three
    minutes; artists with an id in their files go on meanwhile.
    Where Fanart.tv has none, connect takes the photo Wikidata names for
    the MusicBrainz id, from Wikimedia Commons (`core/commons.py`,
    2026-12-22). Its author and licence are kept with the address
    (migration `0029`) and answered as `pictureCredit` in
    `getArtistInfo2`; Beacon's large picture view shows them.
    Deezer's pictures are downloaded ahead of time by a background pass
    (`internal/artwork/keep.go`), about 150 KB an artist, since an address
    alone is worth nothing once Deezer takes the pictures down. A search
    that no longer finds an artist it once knew leaves the picture too.
    Deezer's placeholder for an artist without
    a picture is recognised and not used. `artist.jpg` in the folders is
    not read yet. Visible by the rule the artist is: album artist of a
    present album or credited on a present song. `getArtistInfo`'s image
    addresses point at Deezer's host directly (Navidrome serves its own;
    left for later): a client gets them only while
    the switch is on, and the cover id is there for one that would rather
    ask the library.
  - *Switch:* on unless an administrator turns it off (Settings >
    Library, `PATCH /library/v1/settings`); off, everything above comes
    from the library alone (genre, plays, favourites), no name leaves the
    server, and artists have their album covers again. On by default was
    the user's call (2026-12-14): radio and pictures are what most expect.
  - *Covers in general:* nothing over 40 megapixels is decoded to be
    scaled; one load serves everyone waiting for the same cover and is
    not given up when the first of them leaves.
  - *Waiting:* the services' share of one answer is held to 20 seconds;
    what came by then is used, the library tops up the rest. Requests are
    spaced (Deezer allows 50 in 5 seconds), and a background pass looks
    up every artist a few at a time, so the first radio rarely waits.
  - Song radio is on for the own library in Beacon again.
  - Answered: `getSimilarSongs`, `getSimilarSongs2`, `getTopSongs`,
    `getArtistInfo`, `getArtistInfo2` (similar artists in the library,
    with `includeNotPresent` the others by name, picture addresses, the
    MusicBrainz id), `getAlbumInfo(2)` as before.
- **Smart playlists** (`internal/smart`, migration `0015`), built
  2026-12-14: Navidrome's rules JSON, kept as it came, so Beacon's editor
  (`smart-playlist-builder.md`) works unchanged through the library's
  `GET`/`POST`/`PATCH /library/v1/playlists` (in Navidrome's shape, no
  password needed), and the rules moved over from a Navidrome (phase 7)
  read the same. As Navidrome:
  - *Fields:* its names the library has a column for (tags, file
    properties, dates, the owner's marks and plays of the song, its album
    and its first artist; artist plays are not counted, so there are
    none), the aliases (`albumtype`, `label`, `replaygain_*`). A field or
    operator it cannot run is refused on saving, with why: connect passes
    the library's reason on, and the editor shows it after its own words.
    Rules that choose by nothing (`{"all": []}`) are refused; an empty
    group inside them is true under `all` and false under `any`.
  - *Operators* as Navidrome builds them: `notInTheLast` includes never,
    `inTheLast` counts from local midnight, a list (genres, artists,
    moods) matches when one value does and `isNot` when none does,
    `isNot` on a date leaves out what never happened, `isMissing` and
    `isPresent` only where Navidrome allows them and only with `true` or
    `false` (`isMissing: false` is present). Days are whole numbers.
    `inPlaylist` only names a public playlist or one of the owner's.
  - *Sort and size:* a comma list with `+`/`-`, `order: desc` flipping
    every field, unknown fields skipped, title when none is left, ties by
    id; `limit` over `limitPercent` (at least one song), `offset`.
  - *Worked out* when made (a playlist whose first working out fails is
    not kept), when its rules change, and when its owner opens
    it and the last time is 5 seconds ago (Navidrome's default) or the
    rules' `refreshDelay` (`1d`, `2w`, ...); against the owner's marks,
    plays and libraries; a smart playlist it names, of the same owner,
    first. Anyone else sees what the owner's last look left, through their
    own libraries. The songs are kept in `playlist_song` like any
    playlist's; the playlist counts as changed only when they differ.
  - *To other apps* read-only with `validUntil`, as Navidrome's (always
    there for a smart playlist, since apps, Beacon among them, tell one by
    it; due now if never worked out); changing
    its songs is refused, its name and description are not. A playlist of
    chosen songs cannot be given rules.
  - Differs: text `is`/`isNot` ignore case (Navidrome's are exact), as the
    editor's preview does, which counts days from local midnight as the
    library does; an admin's `inPlaylist` sees no more than
    anyone's. `.nsp` files in the music folder are not read, and will not
    be (decided 2026-12-14): a smart playlist is set up in Beacon's editor,
    which is simpler than writing the file.
- **Missing files** (`store/missing.go`, `GET /missing` and
  `POST /missing/remove`, admins only): a section on the tools page lists
  the songs a scan no longer found, longest gone first, with path,
  library and since when. Removing one, or all after a confirmation,
  forgets them for good: marks, plays, playlist places (the playlist
  counts as changed, which other apps cache by) and queue places (the
  current song stays the same, or the next one takes its place from its
  start), an
  album or artist left with no song at all, and duplicate groups that
  fall below two copies or lose the suggested one. All is asked for by
  name; an empty list removes nothing. It waits for a running scan, and
  leaves a song whose plays are still to go to connect or a scrobbling
  service: removed, they would arrive without a title; the confirmation
  counts them out. A removal that takes in a copy the duplicates resolver
  is in the middle of moving is refused like one during a scan.
- **Missing files, more of Navidrome's list** (asked for and built
  2026-12-14):
  - **Size and library** per song, the library on its own line beside
    the size, not in the "since" line. With more than one library a
    picker above the list shows one of them, and "remove all" then takes
    only that one's.
  - **What hangs on it**, per song: favourites, ratings, plays (the
    accounts' play counts added up) and playlists, the same line the
    duplicate cards now show. The list's answer counts the same over all
    songs "remove all" would take (`removable`, the waiting ones left
    out; a playlist holding several of them counts once), and its
    confirmation names them.
  - **Taken over by a new file** (`POST /missing/{id}/successor`,
    `store.TakeOver`): the admin picks a present song, and everything
    goes over in one transaction as when a duplicate is resolved, with
    the same code (`carrySong`): every account's favourites, ratings,
    plays, bookmarks, playlist and queue places, an album's marks where
    the missing song's album has no song there any more; then the
    missing song is removed. The decision is kept in
    `duplicate_resolution` like a resolved duplicate's, so connect
    carries its play history the same way (its route for the takeover
    catches up afterwards, as the resolve route does). Refused while a
    scan, a measuring or another decision runs, or the duplicates
    resolver moves either song; a successor gone meanwhile is
    `successor_gone`, a missing song back or removed `not_found`. It runs
    as a decision of the duplicates job (`Job.Decide`), so not beside a
    resolve or a search either. Unlike removing, it does not wait for
    plays still to be sent: they go over with the rest and are sent as
    plays of the new file, with its tags, as a resolved duplicate's are
    (decided 2026-12-14).
  - **A suggestion for it** (`GET /missing/{id}/successors`,
    `duplicates.Successors`): the songs first scanned since a day before
    it went missing (the new file and the old one's leaving are often
    seen by different scans, either way round), matched by the duplicate
    search's rules: the same recording id, the same artist and title
    within 2 s, or, for a song re-tagged as well, the fingerprint, when
    the fingerprint cache still holds the missing file's (kept across
    searches for missing songs now, gone with a restart; nothing is
    computed for a file that is not there, and only the 20 new songs
    closest in length are fingerprinted; the fingerprint only decides
    within 2 s of length, unlike in the search, where it decides the
    pairs further apart: a file re-encoded keeps its length, and a
    different edit is a different file, not this one's). Best first, by reason and then
    the duplicates' "better copy"; the dialog picks the first. With words
    it searches every present song instead and picks nothing. Each song
    names the accounts that see the missing song's library but not its:
    for them what they had is out of reach afterwards. Never taken over
    by itself.
- **Frontend:** the Stats page, its entry and Home's shelves built on
  plays are on for the own library, and so are song radio and the smart
  playlist editor, whose wording no longer names Navidrome.

### Phase 6 so far

- **API keys** (OpenSubsonic `apiKeyAuthentication`, migration `0016`):
  any generated password sent alone as `apiKey` signs in as its account,
  and `tokenInfo` says whose it is. `u`, `p`, `t` or `s` sent with it,
  in the query or the form, is refused with 43; an unknown key with 44,
  logged as a failed login. A key carries no user name, so each password
  has a SHA-256 of itself (`key_hash`) that finds its row; the sealed
  password still decides. The start fills it in for passwords made
  before. The settings say an app password works as a key too.
- **Browsing by folder** (Subsonic v1): `getIndexes` (with
  `ifModifiedSince`), `getMusicDirectory`, `getAlbumList`, `search2`,
  `getStarred`, as Navidrome answers them: its "folders" are artists and
  albums, an artist's directory holds its albums as entries with
  `isDir`, an album's its songs; a song is no directory. The same queries
  as the v2 calls, in the older shapes, with the account's marks.
- **Bookmarks** (migration `0017`): `createBookmark` (milliseconds, a new
  one replacing the old), `getBookmarks` (latest changed first, songs the
  account may see), `deleteBookmark`; every song in an answer carries
  `bookmarkPosition`. Per account. Resolving duplicates carries a
  bookmark to the kept copy unless the account has one there; removing a
  missing song or a library takes its bookmarks along.
- **Playback reports** (OpenSubsonic `playbackReport`): `reportPlayback`
  lists a song as playing per player with its position and rate,
  `paused` holds the position (listed as long as a song of unknown
  length), `stopped` takes it off and counts a play from half the song or
  four minutes, unless `ignoreScrobble`; Navidrome's rules. The
  scrobbling services hear of a song once, not at every report.
  `getNowPlaying` shows the state and moves a playing position at its
  rate.
- **Transcoding** in `stream` (`format`, `maxBitRate`, `timeOffset`,
  `estimateContentLength`) and per app on its password, chosen under
  Settings beside the password: see "Transcoding for other apps". Not
  for a device key's password, which connect marks as a paired Beacon's
  (`for_beacon`): Beacon transcodes itself and always gets the file. A
  bit rate is held to what the format's encoder takes. With
  `estimateContentLength` the transcode runs at a constant bit rate and
  is sent at exactly the length told, filled with zeros or, past the
  measured overhead, cut with a warning.
- **OpenSubsonic `transcoding`:** `getTranscodeDecision` (POST only)
  matches the app's direct play profiles, then its transcoding profiles
  in order, against the file, with the required codec limitations and
  the lowest of the app's and its password's bit rates. A file that
  plays as it is offers no transcode, as Navidrome answers.
  LessThanEqual and Equals limitations are met by bringing the value to
  them, the others only checked; a lossless target under a required bit
  rate is passed over, unknown limitations refused. The target is told
  as the encoder makes it (mp3 at most stereo and 48 kHz); an .ogg is
  looked into for Opus. Over http only
  (no HLS), to mp3, opus in ogg, aac in adts or flac; an aac in mp4 is
  passed over. The ticket (`transcodeParams`) is signed with a key
  derived from `library-secret.key`, so it survives a restart, and bound
  to the account, the song and the file's size, for 48 hours as
  Navidrome's. `getTranscodeStream` answers in HTTP statuses: 400 for a
  ticket not its own, 404 for a song not there, 410 for one expired or a
  file changed since.
- **Wrong passwords from outside** (`internal/loginlimit`): nginx marks
  what it passes in (`X-Beacon-Outside`), and only that is counted. What
  connect asks comes from one address for everyone and is limited in
  connect: counted here, one stale session would lock out every account.
  Inside is only an unmarked request from loopback: anything reaching the
  library's port from another machine (a `-listen` changed) is outside
  too, so the trust does not rest on a header missing alone.
  - On `/rest/` 10 wrong passwords, tokens or `apiKey`s in 5 minutes per
    address stop the next ones unchecked (the own API's generated
    passwords counted apart, and answered 429 `too_many_tries`, so a
    desktop app's stale sign-in does not keep the address's apps out), the right password too, with
    error 40 "too many wrong passwords". Not per account: only generated
    passwords sign in there (100 bits), and an account's limit would let
    anyone keep its apps out. A request missing a password, or mixing ways
    to sign in, is no guess.
  - The sign-in with the account password (`/library/v1/sign-in`), chosen
    by a person, 10 in 5 minutes per address and per account (any case of
    its name), answered 429 `too_many_tries`; connect says "too many
    tries". The current password asked when changing it counts the same,
    through connect too by the account, since connect limits only its
    sign-in.
  - The refusals do not count, or a guesser would never be let go; they
    are logged as failed logins all the same. In memory: a restart forgets
    them, and at most 10,000 keys are kept, the one hit longest ago going
    first.
- **The desktop app** signs in to a Beacon server's library from afar
  (built 2026-12-14): a "Beacon" tile on its login page with the server's
  address, user name and account password, a Subsonic login underneath.
  Its connect trades the password at the server's `/library/v1/sign-in`,
  which nginx now passes in, and sends what the library's own API serves
  there too. The library answers from outside only signing in and out,
  the account's settings, app passwords, scrobbling and smart playlists
  (`fromOutside` in `internal/api`, each written down in a test), and
  only to a sign-in's password, never an app password, from outside or
  through connect (`forApps`, security review 2026-12-15); the
  setup, the administration and the tools 404, and the desktop app does
  not offer them (`administersOwnLibrary`). Rescanning and radio
  stations are Subsonic's, on `/rest/`, and stay, as with a Navidrome. It is also how the desktop
  app gets signed in before it is paired with the server.
- **`getAvatar`:** the same placeholder for everyone, as Navidrome without
  Gravatar; Beacon keeps no pictures of people.
- **OpenSubsonic `sonicSimilarity`** (2026-12-14, `internal/audiomuse`):
  `getSonicSimilarTracks` and `findSonicPath`, announced and answered
  only while AudioMuse is set up in Beacon, a bare 404 otherwise, as
  Navidrome without its plugin. The library asks connect for address and
  key at `/library-audiomuse` with `BEACON_LIBRARY_TOKEN`, once a minute
  at most; connect away counts as not set up, asked again after thirty
  seconds. Which of AudioMuse's Navidrome servers is the library is found
  as connect finds a session's, a few of its songs looked up here by id
  and title, kept five minutes (thirty seconds after a miss). Unlike
  connect, every Navidrome server is tried, the default first: the
  library does not know the address AudioMuse reaches it at, so it cannot
  put the likely one first. Both fetches run once for all requests waiting
  on them and apart from the request that started them, so an app hanging
  up leaves nothing behind; a search begun under settings changed since is
  not kept. A missing `/api/servers` says AudioMuse is too old (3.7.0). The questions are the
  plugin's by default: `similar_tracks` with `eliminate_duplicates` and
  `radius_similarity`, similarity one minus the distance; `find_path`
  with `max_steps` the whole count, similarity -1 for every step, as the
  plugin sends. Songs of libraries the account may not see, or gone
  since the analysis, are left out: similar songs are asked with ten to
  spare, and where that leaves too few, again for twice as many (up to
  2,000) until AudioMuse has no more; a path begins with the start song and ends with the end
  song, as the extension asks, even where AudioMuse left one out.
  AudioMuse's own failures (not analysed, not reachable, key refused,
  no server of this library) answer error 0 with the reason, logged at
  info, not as the library's error. `getSimilarSongs` stays with Deezer
  and ListenBrainz: Navidrome hands it to AudioMuse only when its agent
  list says so.
- **`getOpenSubsonicExtensions` without a login** (2026-12-14), as
  Navidrome answers it: apps ask what the server can do before they sign
  in. It was behind the login before, with nothing in the plan for it.
  Since a JSONP callback is now written out without a login, it has to
  be a JavaScript name, on every route.

Rough size: 12,000 to 17,000 lines of Go without tests, measuring
included, and a few hundred in connect and the renderer. MusicBrainz is
extra. The bigger cost
comes after the release: unusual tags, odd file systems and other apps'
quirks become Beacon's bug reports.

### Phase 7 so far

- **Downloads per account** (2026-12-14, migration `0024`): built as
  described under "Downloads per account". The account's menu entry "Edit account"
  holds its libraries and the switch; `download` in `POST`/`PATCH
  /users`, allowed when left out of a `POST`.
- **Prometheus metrics** (2026-12-15, `internal/metrics`): Navidrome's
  names and labels, with the client library at Navidrome's version, so its
  dashboards read them unchanged: `navidrome_info`, `db_model_totals`
  (counted at each scrape), `media_scans`, `media_scan_last`,
  `http_request_count`, `http_request_latency` (ms), and the Go and process
  metrics. Plugin metrics left out. Only with `LIBRARY_METRICS_PASSWORD`,
  behind basic auth as `beacon`, where Navidrome's also runs without a
  password: Beacon is often reachable from outside. nginx passes
  `/metrics` only then. Two deliberate differences in the labels: a method
  that does not exist counts as `/rest/` with its HTTP status (anyone can
  make up paths), and `client` is only filled in once a request signed in.
- **Moving over, the marks** (2026-12-14, migration `0025`): built as
  described under "Moving over from another server"; Beacon's own data in
  connect came a day later (next entry).
  - Library: `POST /library/v1/account/move-in/check` and `.../move-in`
    take what connect read (only songs with a mark or named by a playlist,
    bookmark or the queue; up to 64 MiB), match and, for the second,
    add to the account's annotations, own playlists, bookmarks and queue
    in one transaction. Matching (`store/movein.go`): MusicBrainz
    recording, then ISRC, then the real path's end, then folded artist and
    title, then album and title; each narrowed by length (3 seconds),
    album, disc and track; by tags alone several only on one album (the
    same song kept twice), present before missing. Two of the other
    server's songs found as one join their marks. Albums by MusicBrainz id
    or album artist and name, artists by MusicBrainz id or name, among what
    the account sees. Smart rules naming another playlist get its new id;
    rules the library refuses come as the songs they had. Radio stations
    only from an administrator, only new addresses. The plays log (`play`)
    is left alone: it is what other apps reported here. The report of the
    last move is kept (`GET .../move-in`), the mapping of the other
    server's song ids, with the songs they became, only answered, for
    connect's own data.
  - connect (`core/move_in.py`, `/own-library/move-in`): reads through
    Subsonic, Jellyfin and Plex through their bridges; search3 walked page
    by page per kind, the account's own playlists, bookmarks, queue and
    stations where the server answers them. A Navidrome's smart rules with
    the account password, asked for in the dialog and never kept. Runs in
    the background per session and is asked after (`/move-in/state`):
    reading and matching a large server takes longer than nginx and a
    proxy in front (Cloudflare, 100 seconds) wait; reading is given up
    after 10 minutes. A confirmation sends exactly what the check showed,
    kept 15 minutes; later, or for another server, it is refused and the
    dialog checks again. Only the account's own playlists (Jellyfin's
    bridge names no owner: the ones the account may not delete stay); one
    that cannot be read is left out. Jellyfin gives songs, albums and
    artists their MusicBrainz ids since search3 asks for `ProviderIds`
    (the recording from `MusicBrainzRecording`, 10.9 on), has no star
    ratings, and dates no favourite (they get the day of the move).
  - Renderer: "Move into the library" in a linked server's menu, while
    signed in to the library (`MoveInDialog.vue`).
- **Moving over, again and by choice** (2026-12-15,
  `store/movein_new.go`, migration 0026): the library keeps per account and
  linked server what it took, by that server's ids (`move_in_taken`), and
  the next move brings the difference.
  - **Plays:** what the count there has risen by is added here. The kept
    count never falls, or one that drops and recovers would come twice.
  - **Favourites:** those set there since; one taken and removed here stays
    removed. **Ratings:** those that changed there, unless the one here is
    the account's own, which is so when it differs from the one taken.
  - **Playlists:** once taken (or here already by name and songs) never
    again, whatever happened to them since. **Bookmarks:** moved on there
    since and not newer here. **Queue:** only into an empty one.
  - **Choice** (`take`): what is unticked is not noted as taken either, so
    it is offered again. A smart playlist whose rules name a playlist left
    behind comes as its songs.
  - **Ids the old server changed:** a song whose old id is no longer sent
    hands what was taken to the new one.
  - **Moves from before this** left no note (connect knows of them by
    `moved_in`, sent as `movedBefore`): the counts there at the next move
    become the start, with nothing added. Plays in between are lost, which
    the dialog says. Adding them would mean counting all plays again.
  - **Stats** (`services/library/statsCopies.ts`): the app takes off each
    linked song's count what the library took over
    (`GET .../move-in/plays`), then counts a song that several servers have
    (artist, album, title, length within 3 seconds) once, with the plays of
    all. Two songs of one server are never joined. A server moved from
    without a note is left out whole, as before.
- **Moving over, Beacon's own data** (2026-12-15,
  `connect/core/move_in_beacon.py`): after the library has moved the
  marks, connect copies what it keeps for the account on the old server.
  - **Copied, not moved**: the old account keeps everything, so going back
    stays possible. A copied play's id is made from the original's, so a
    second move doubles nothing and only fills in songs found since.
  - **Whose it is, the old server says.** A play history is private, and
    the name typed when linking proves nothing: Subsonic is asked about the
    name in the login itself (an administrator may ask about anyone),
    Jellyfin names the token's account, and a Plex token is known from its
    login at plex.tv. Without an answer nothing is taken. Nor is it when the
    session belongs to someone else by the time of the confirmation.
  - **Found by address.** Type, address (without scheme, as the cast rules
    compare it) and user name have to match. A server linked at another
    address than it was signed in to has no history; the check says so and
    how to get it.
  - **Play history:** every song the history names is sent to the library
    for matching, marked or not. A play takes on what the library shows of
    its song, so the charts see one song; one not found keeps its names and
    loses its ids. Plays made through the linked server while signed in to
    the library are the library's from then on. Imports keep to the time
    before Beacon's first own play, and milestones are not celebrated again.
  - **Lyrics timing** follows the song; one set in the library stays.
    **Milkdrop presets**: the newer one wins. **Settings** only fill what
    the account has not set in the library, speakers' equalizers and
    formats, themes and presets joined one by one; left out are the choice
    of libraries (folders of the old server) and the release notes seen.
  - **Cast permissions** belong to everyone: taken only by an administrator
    of both servers, and only while the library has no rules.
  - **Not taken:** device keys, since a paired device holds a login for the
    old server, and the old account's own linked servers.
  - **On a desktop paired with a server**, what came along is sent there
    like anything new, and a play whose song a later move found is sent
    again: the server takes the song for a play it had without one or by a
    linked server's id, and never renames any other. Imported plays stay on
    the desktop, as they do in any pairing.
  - Should this part fail, the marks have moved all the same; the dialog
    says so, and moving in again brings it.

### Phase 8 so far

Built 2026-12-15 on `feature/library-take-in`, made lean the same day.
Not yet tried against a live Jellyfin or Plex.

- **The library pulls, connect hands out**, unlike the plan above, where
  connect streamed to the library. connect reads what was asked for on the
  linked server and hands its songs to the library
  (`POST /own-library/take-in`); the library fetches each file itself
  from connect's `/library-take-in/song` (and `/cover`), with the token
  it already lends connect (`X-Library-Token`). connect passes on only
  audio (images for covers), follows no redirect (the login headers would
  go along), and turns the server's refusal into 403 and a missing song
  into 404, which end that song at once; anything else is tried once
  more ten seconds on.
- **Whether a server hands out files** is asked with `getUser`'s
  `downloadRole`, which the bridges now answer too: Jellyfin from the
  policy's `EnableContentDownloading`, Plex for the owner always and for a
  shared user from `allowSync` on the server's root. The buttons and
  menus are offered only for those (`/downloads/sources`, asked
  again after five minutes); connect asks again before a download and
  before every file, since Plex hands a shared user the part's file
  whether downloads are allowed or not. A yes is held a minute; a no is
  not, as the library takes a refusal as final. Their `download` is
  `/Items/{id}/Download` and the part's file, the originals the stream
  already used.
- **Called "Add to library" in the app**, since "Download" reads as the
  browser's. That one exists too, for any server that allows downloads and
  any account (`routes/downloads.py`): one song as its file, several as a
  ZIP written while it is sent, the originals either way.
- **Downloads in memory** (`internal/takein`): one after the other, each
  answered by id (`GET /own-library/take-in/{id}`: waiting, running,
  finished, with how many came, were there and failed, and why) until 50
  newer ones are through. A restart drops what was still to come; the
  next start empties `.beacon-take-in/`, and a file already moved in
  place is read by the first scan.
- **"Already there"** is the move-in matcher (MusicBrainz id, ISRC, path,
  artist and title, album and title, with the length), over the songs
  present (a missing one is no copy) and the files downloaded since the
  library started (by their own tags and the server's id), while the file
  is still there (found by its composed name, `ondisk`). Asked when the
  download is asked for, from the server's values, and again after the
  file came, from its own tags. A song on its way in an earlier download
  is not asked for twice. Plex lists an album's songs without MusicBrainz
  id or path, so for Plex the first check has the names and lengths
  only. The comparison by audio is not built: the second match catches
  what a server named differently, and a fingerprint would have to be
  computed for the whole library first.
- **Each file** goes into `.beacon-take-in/` of its library, at most as
  large as announced, as the disk has room for and 8 GiB, and given up
  when no byte comes for two minutes. It is read back with the scanner's
  reader (its length within 3 seconds of the server's, else it was likely
  transcoded), and moved to its free name, never over a file. The cover
  comes along as `cover.jpg` where the folder has none; lyrics do not (no
  bridge hands out a lyrics file). A scan is started when a download is
  through, before it says so (measuring waits for it), and the app reads
  the library again after it.
- **Limits:** 5000 songs at a time, space for all songs on their way plus
  256 MiB, a library mounted writable.
- **Renderer:** a download button on a linked server's album and artist
  page (its entry on a server that allows it, for a merged artist) and in
  its song rows, and "Download to library" in their menus
  (`stores/takeIn.ts`). With one writable library it starts at once,
  with several `TakeInDialog.vue` asks which. A toast says how many songs
  come, or that the library has them; another when the download is
  through, with how many came, were there and failed (the first with
  why). The button spins while its download runs.
- **Not built:** a missing song fetched back from a linked server (the
  "maybe" above), stopping a download.

## Around it

- **Repository:** `CLAUDE.md` gets the third half (`library/`), its
  commands and conventions. `test-library.yml` by the workflow rules, and
  Dependabot for Go modules.
- **Releases:** the library reports Beacon's version and joins the files
  changed when the version is raised.
- **README:** mounting the music at `/music` (read-write for measuring,
  `PUID`/`PGID`), where the setup code is found, and a compose example. No
  new environment variables besides `PUID`/`PGID`.
- **README and help (first version 2026-12-14):** a short section in the
  README's Docker part and `docs/help/guides/own-library.md`; in English
  only, as the rest of the help.
- **Help pages:** setting up the library (the code in the log, the first
  library), several libraries and who sees them, a lost admin password, letting `/rest/` past a forward
  auth, app passwords, switching an app like Feishin to Subsonic, measuring
  and what it changes in the files, the duplicates folder, and that other
  apps get AudioMuse's sonic similarity once it is set up in Beacon (add
  the library there as a Navidrome server).
- **All new text in the five languages.**
- **The data directory** gets tidied with one migration
  (`data-directory.md`): the library's files move into `library/` and its
  cover cache into `cache/library/`, moved by the library itself on its
  start.

## Testing

`go test` in `library/`, run by its own workflow.

- The scanner against small generated files in every format, including
  moved, re-tagged, replaced and vanished ones, and an unmounted root.
- Access per user on **every** endpoint, Subsonic and the service's own, as a
  table over all routes, so a new endpoint without a check fails the suite.
- Beacon's own Subsonic calls and AudioMuse's, as each makes them,
  parameters and auth included, so a change that breaks either fails the
  suite.
- connect's sign-in against a running service, in pytest.
- The import against databases of several Navidrome versions.
- Measuring against generated tones of known loudness and click tracks of
  known tempo, and against the numpy loudness on real files.
- Writing in every format: the values read back by TagLib and by mutagen,
  the audio untouched, an existing value kept without overwrite, an
  interrupted write leaving the original intact, the library's own write
  not measured again.
- A file changed by another tagger between scan and write left alone, a
  hardlinked file skipped, and a crash in the middle of an in-place write
  repaired from the journal on the next start.
- Duplicates: each kind found, nothing moved before a decision, every
  account's history on the kept song after one, none of it when the move
  fails.
- A generated library of 100,000 songs for speed, run by hand.

### Compatibility with Navidrome

"Works like Navidrome" is checked in four layers, from the cheapest to the
one that settles it. What was found where (looked at 2026-12-11):

1. **Schema.** OpenSubsonic publishes its API as OpenAPI
   (`opensubsonic/open-subsonic-api`, folder `openapi/`, one file per
   endpoint, Apache-2.0). Every JSON answer of the suite is validated
   against it: names, types, required fields.
2. **Format.** Navidrome keeps a snapshot of every response type in JSON
   and XML (`server/subsonic/responses/.snapshots/`, about 120 files). They
   answer what the schema leaves open: attribute or element in XML, empty
   lists sent or left out, number or string. Taken over as golden files.
   Navidrome is GPL-3.0 like Beacon, so they may be copied; their origin
   and licence go into a note in the folder they are copied to.
3. **Behaviour.** Navidrome's end-to-end suite (`server/subsonic/e2e/`,
   about twenty files by area: browsing, search, playlists, annotation,
   streaming, transcoding, multiple users and libraries, API keys, ...)
   runs inside Navidrome against its own internals, so it cannot be pointed
   at another server. Its cases and its small test library (tags as
   templates) are a good catalogue, and are written again as tests over
   HTTP.
4. **The same answers as a real Navidrome.** A pinned Navidrome version in
   a container and the library scan the same generated folder. A corpus of
   requests goes to both, and the answers are compared after normalising
   what may differ: ids (matched by path), dates of the scan, the server's
   type and version, order where the API leaves it open. The corpus: the
   cases of layer 3, Beacon's own calls, AudioMuse's twelve, and real apps'
   traffic recorded once through a logging proxy in front of Navidrome.
   Every difference is either fixed or listed as deliberate, with its
   reason; the list is part of the suite. Raising the pinned version is a
   change of its own, and shows what Navidrome changed.

Layer 4 runs locally, when asked (`BEACON_COMPARE_NAVIDROME=1 go test
./internal/compat/`, Docker needed), not in CI: Navidrome's answers change
only when the pinned version is raised, and the library's own are held by
layers 1 to 3 on every push. It is run when the version goes up, when the
answers or the scanner are reworked, and when an app shows a difference. It
is what "100 %" can mean: the same answers to every call that is known to
be made. Calls nobody records stay untested, so phase 6's real apps still
get tried by hand.

Not compared: how albums and artists are grouped. That is the scanner's
quality, judged once on a real library in phase 1, not an API question.

#### Layers 1 to 3 so far (2026-12-14)

All in `library/internal/subsonic`, against OpenSubsonic at `c980eb6` and
Navidrome v0.65.0; the copied files sit in `testdata/` with their origin
and licence.

- **Layer 1** (`schema_test.go`): every JSON answer the suite gets is
  checked, so a new test checks its answer's shape without asking for it.
  `TestEveryMethodHasASchema` fails for a route without one. Kept on
  purpose: an unrated album sends `userRating` 0 (the schema's minimum is
  1, Navidrome sends 0), and an empty `nowPlaying` is `{}` (the schema
  wants `entry`, Navidrome sends `{}`).
- **Layer 2** (`snapshot_test.go`): each snapshot read into the library's
  types and written again, JSON and XML. It needed the types built as
  Navidrome builds them: the OpenSubsonic fields of a song, album, artist
  and playlist in their own structs, lists always `[]` in JSON, an empty
  `replayGain` and empty dates left out in XML, `getArtistInfo`'s similar
  artists in Subsonic v1's shape (`ArtistInfo` against `ArtistInfo2`), an
  empty queue with the zero time as `changed`, and the fields the library
  had not had: album info's notes, Last.fm address and pictures, a song's
  `contributors`, `groupings`, `works`, `movements`, `transcoded*`,
  `replayGain` base and fallback gain, an album's `discTitles`, a user's
  `email`. Share snapshots are skipped: share links are not built.
- **Legacy and minimal apps** (`clients.go`), found through layer 2:
  Navidrome answers DSub without the OpenSubsonic fields and SubMusic (a
  watch) with songs and playlists cut to what it needs, by the name sent
  as `c`. The library does the same, on the finished answer. Navidrome's
  lists are settings; here they are fixed to its defaults.
- **Layer 3** (`navidrome_e2e_test.go`): Navidrome's end-to-end cases over
  HTTP, with its test library rebuilt (7 artists, 8 albums, 20 songs).
  Left out: shares and jukebox (not in the library), artwork caching and
  the API key (the library's own tests have them), and the stream cases
  that only spy on Navidrome's streamer, whose decisions are
  `transcode`'s table. What it found, fixed:
  - An artist tagged with an MBID on one album and without on another
    became two artists; a credit without one now joins the one artist of
    its name that has one. Two MBIDs of one name stay two artists.
  - `search3` by a MusicBrainz id (recording, release track, release,
    release group, artist), as Navidrome.
  - `reportPlayback`'s `starting` is listed as such, not as playing, and
    a late `starting` does not hold up a song already playing.
  - `getTopSongs` by `id` (`topSongsByArtistId`); `transcodeOffset`
    announced, which the library already did.
  - `stream` with a format the library cannot make, or a lossless one
    with a bit rate, falls back to the default (opus), as Navidrome 0.65;
    it sent the file before.
  Kept on purpose: `getUsers` lists every account to an administrator, as
  Subsonic describes it; Navidrome 0.65 lists only the one asking.
- **Not yet announced**: `songLyrics` version 2 (word-level lyrics);
  Navidrome has it.
- **Lyrics from online (2027-01-01)**: Navidrome has them through plugins. Here
  another app gets what the account sees in Beacon, asked of connect
  (`/library-lyrics`): a match picked by hand, else the file's, else the
  lyrics services. The timing correction is put into the lines, as many apps
  ignore the offset; the file's `[offset:]` is then left out, as the correction
  was made without it. Where the services cannot be reached the app gets an
  error, not an empty answer it would keep. Beacon itself gets the file's only:
  it looks for others by its own means and would take these for the file's.

#### Layer 4 so far (2026-12-14)

`internal/compat`: Navidrome in Docker (0.66.0 since 2026-12-23, with no
new difference) and the library scan
`testmusic.NavidromeLibrary` (layer 3's library) and `SplitCredits` (an
album artist who sings on none of the songs, a guest) and get about a
hundred requests: browsing, lists, search, lyrics, the empty states,
errors. The comparing itself is unit-tested without Docker
(`compare_test.go`), since it runs only when asked. Ids
are replaced by names, lists compared item by item and their order once;
`ignored` holds what differs between any two servers (picture ids and
addresses, scan times, paths, error wording), `deliberate` the differences
kept, each with its reason. Every answer is now the same. What it found,
fixed, each also in layer 3's `TestWhatARealNavidromeAnswersToo` so the
everyday suite holds it:

- `sortName` is the order name (lowercase, without a leading article),
  as Navidrome sends it by default, not the sort tag.
- An artist's `roles` are worked out (`albumartist`, `artist`,
  `maincredit`) instead of always `albumartist`, from the libraries the
  account may see, as Navidrome.
- Search finds every artist with something in the account's libraries, a
  guest too, not only album artists; the index stays album artists only.
  An album is found by its sort name, version and every artist its songs
  credit (migration 0022 keeps that text to tell when to index again).
- Index headings in Navidrome's default groups: A to W, `X-Z`, and `#`
  first for everything else (Japanese names among it).
- `getGenres` lists the most used genre first; `alphabeticalByArtist`
  orders an artist's albums by name, not by year.
- An album as a directory entry carries `name`; lyrics without their own
  artist and title carry the song's; `scrobblingEnabled` is true for every
  account.
- Folding a name for keys and sorting stripped the marks of Japanese kana
  (プ became フ), so two Japanese albums differing only there could be
  grouped as one; marks now go only from Latin, Greek and Cyrillic
  letters. `tags.ReadVersion` 2 has every file read again once so song
  order titles follow.

Kept on purpose: search and `getSongsByGenre` are ordered by name
(Navidrome's order is its internal ids), `getSong` without an id is a
missing parameter, an administrator may ask `getUser` about any account,
no `shareRole` (share links are not built), `bitDepth` 0 for AAC (Navidrome's TagLib
fork says 16). Not compared yet: the AudioMuse and recorded-app parts of
the corpus.

Changes, compared since 2026-12-14: after the reads both servers get the
same sequence of stars, ratings, plays, playlists (made, renamed, songs
added and removed, replaced, deleted), the queue both ways, bookmarks and
radio stations, each answer compared and read back, partly from a second,
regular account (its ratings, stars and plays against the
administrator's). A playlist or station
made there is named by its name; times each server takes from its own
clock (`starred`, `played`, `changed`) count only as there or not. What
it found, fixed and held in the everyday suite:

- `averageRating` on songs, albums and artists: every account's rating
  averaged to two places, a 0 being none, as Navidrome sends it by
  default. The smart playlist field `averagerating` reads the same. An
  item's marks are read through `annotation_by_item` (migration 0023),
  since the primary key starts with the account; a test holds the query
  plan.
- `star` and `unstar` pass over an id that is gone or not the account's,
  and take any id in any of `id`, `albumId`, `artistId`, as Navidrome
  (an app's offline copy may hold a stale one).
- `setRating` out of range is error 0, without a rating 10.
- `createBookmark` without a position, or with one that is no number,
  marks the start.

Kept on purpose: `createPlaylist` without a name is a missing parameter
(Navidrome answers 0), bookmarks listed in the order they were made
(Navidrome's is its internal ids), a bookmark's `position` sent when it is
0 (OpenSubsonic requires it, Navidrome leaves it out), and `positionMs` in
`getNowPlaying`,
which goes on with the clock between the two requests.

Open, found on the way: Navidrome 0.65's smart playlist rules know 21
fields the library refuses; see
`docs/backlog/library/smart-playlist-fields-navidrome-has.md`.

## Decided

2026-12-07:

- **Other apps get their own revocable passwords**, as described under
  "Accounts and passwords". Storing account passwords in a recoverable form
  would be as convenient as Navidrome, and less safe.
- **No scrobbling to Last.fm.** It needs an application key with its secret,
  and since 2026-12-01 creating one needs Last.fm Pro, so most users could not
  bring their own. One shipped with Beacon would be readable by anyone with
  the image. What Beacon already reads from Last.fm is not affected.
- **No jukebox, no plugins, no Jellyfin-compatible API.** Casting covers most
  of the jukebox, a plugin system is a project of its own, and the Jellyfin
  API is experimental in Navidrome too.

2026-12-11:

- **A service of its own**, not a part of connect: casting stays apart, and
  as a Subsonic server it needs next to nothing in connect. This replaces
  the decision of 2026-12-07 to run it inside connect. Written in Go, in
  Beacon's image as a third process, started only when a music folder is
  set.
- **Not in the desktop app.** Local folders there are Beacon Folders' job.
- **Other apps use it as they use Navidrome**: `/rest/` at the root, the same
  calls, AudioMuse included. Navidrome's native API is not rebuilt.
- **Measuring is the main reason**: BPM and ReplayGain measured in Go and
  written into the files' tags, so every app and every player sees them.
  Tags from MusicBrainz follow later, the same way. The music is mounted
  read-write for it.
- **beacon-tools is not released**; the library replaces it, duplicate search
  included.
- **No measuring for Navidrome, Jellyfin or Plex.** Beacon often cannot
  reach their music folders: a linked server may be a friend's, shared
  between music servers. Measuring is for the own library only.
- **Measured values are patched in place when they fit**, through a copy
  otherwise, with a journal for the moment of writing; hardlinked files are
  left alone unless allowed.

2026-12-12:

- **Nothing about the library in the environment.** It switches on when
  something is mounted at `/music`, without a switch of its own. An
  instance is a library or a client of another server, not both.
- **The first account by a setup code in the container log**, entered on
  Beacon's login page; no fixed first credentials, no account in the
  compose file. User name and password are changed in Beacon's settings.
- **Libraries are made in Beacon's settings** from folders under `/music`,
  not set in the compose file.

2026-12-13:

- **Duplicates are moved into `.beacon-duplicates/` at the top of their
  own library's folder**, at the same path below it. Each library is
  usually a mount of its own, so a folder beside it would be another
  file system, and every move over SMB a copy and a delete; inside, it is
  a rename. The scanner skips folders starting with a dot already.
  Deleted songs go into `.beacon-deleted/` for the same reason, and both
  folders are emptied 30 days after a move (decided 2026-12-14).
- **Fingerprints come from chromaprint built into the bundled ffmpeg**
  (its `chromaprint` muxer), not from `fpcalc` or a port of our own: one
  decode, and exactly the fingerprints AcoustID takes, which the
  MusicBrainz tagging needs later.
- **The library is a fourth server on the login page**, not a lock: with
  music mounted, Navidrome, Jellyfin and Plex can still be signed in to
  directly. Only `SERVER_LOCK` true holds the library back now. Accounts
  keep their server address (`http://127.0.0.1:<LIBRARY_PORT>`), so their
  history and settings stay theirs.

2026-12-14:

- **Moving over per account from a linked server**, of any type, instead
  of an administrator's copy of `navidrome.db`. Everything the account has
  in the library is replaced, after a question that shows what matched.
- **Song ids are not taken over.** AudioMuse moves its analysis itself;
  Beacon's FAQ says how.
- **Downloads are allowed or not per account**, not for the whole server.

2026-12-15:

- **The library is Beacon's own, not a copy of Navidrome.** Compared with
  Navidrome's code, the rest of what it has is niche: left out are
  `.ndignore` files, contributor roles beyond the composer (lyricist,
  conductor, arranger, ...) and lyrics as TTML or SRT (`.lrc` and the
  tags cover what people keep).
- **No public share links.** Navidrome has them, but a page open to anyone
  on the internet, with its own expiry, download rule and address to keep
  safe, is more than the feature is worth here.
- **External sign-in comes later, as OpenID Connect**, not by a forward
  auth's header as in Navidrome; see
  `docs/backlog/library/sign-in-with-openid-connect.md`.
- **`.m3u` import is not built for now**, but not ruled out: of these it
  is the one someone might miss, when playlists are kept as files in the
  music folder.
