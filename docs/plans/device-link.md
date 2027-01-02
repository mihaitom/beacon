# Pairing a desktop app with a Beacon server

Status: built, released in 1.12.0 (2026-11-17), external sources shared since
1.13.0.

The desktop app bundles its
own connect, so its Stats page only knew what was played on that machine, and
its account settings stopped at that installation. This connects a desktop app
to a Beacon server, so both show the same history and follow the same
settings. The user-facing side is `docs/help/guides/desktop-and-server.md`.

Server-to-server sync is out of scope. Docker refuses to pair (`BEACON_HOSTED`
in `start.sh`): the URL comes from a signed-in listener, and connect would be
making requests wherever one of them pointed it.

## Shape

The server is the truth, the desktop app keeps writing locally.

```
player -> desktop connect -> listens, settings (local, written first)
                               |  unsent rows and fields, whenever reachable
                               v
                          server connect (ON CONFLICT id DO NOTHING)
```

Playing never waits for the network, and what was made offline goes out later.

## Deliberately not synced

| What                                                 | Why                                             |
| ---------------------------------------------------- | ----------------------------------------------- |
| Caches (recommendations, artwork, lyrics, waveforms) | can be recomputed, see `CLAUDE.md`              |
| Cast permissions, Hue, integration key, remote PIN   | bound to a house or an installation             |
| Favourites, ratings, playlists, Navidrome's queue    | already on the media server                     |
| `releaseNotesSeen`                                   | names an app version, and the two run different |
| `tidyStepsAway`                                      | the tools are not in the desktop app            |

Considered and left out for now: a queue for Jellyfin and Plex, radio stations,
and steering the desktop through the server
(rejected, it would need a channel from the server back to the desktop).

## The key

Made on the server by the signed-in listener, shown once.

- **Which account.** A key belongs to one `accounts` row, so the desktop's own
  spelling of the media server's URL does not matter.
- **Getting past a login.** A forward auth redirects an Electron fetch to a
  login page, so sync has its own prefix, `/device-link/`, which the proxy lets
  through as it does `/party/`. `ng.conf.template` gives it its own location
  without the injected token.
- **No media server login on the server.** The listener's password does not
  go to a second machine.

`<id>.<secret>`: the id finds the row, and only the secret's hash is compared,
in constant time. One per device, with a label and a last-used time, listed
and revocable in the server's Settings. On the desktop it lives in
`server_link.json` (0600) and is never handed back to the renderer. The URL
must be https, except for a private address.

## Two identities

The play history is filed under the account `/config` verified, which prefers
a server id over the URL. The account settings are filed under what the
renderer sends (`auth.serverUrl`). They are different strings on Plex and
Jellyfin, so a key stores both (`SessionState.settings_identity`). The second
is partly claimed by the renderer, and a key outlives the session that made
it, so it is only kept when its name matches the verified one. Without it the
key shares no settings.

## Routes

Key only, no session and no `CONNECT_TOKEN`:

| Route                             | Purpose                                      |
| --------------------------------- | -------------------------------------------- |
| `GET /device-link/info`           | checks the key, says who it is               |
| `POST /device-link/listens`       | at most 500 rows, fields limited as `Listen` |
| `GET /device-link/summary`        | the same answer as `/play-history/summary`   |
| `GET /device-link/charts`         | the same answer as `/play-history/charts`    |
| `PUT /device-link/milestones`     | merged upwards                               |
| `GET/PATCH /device-link/settings` | only `LINKED_FIELDS`, 64 KB                  |

Failed key checks are rate limited per address. Bodies are read only after the
key has passed. `/device-keys` (session) makes and revokes keys, `/server-link`
(session, desktop) pairs.

## Sending

A background task in the desktop's connect, after each recorded play or change
and on a timer, backing off while the server is unreachable. Every pass starts
with `/info`, so an idle desktop still notices a server that went away or a
revoked key. A row is marked sent only after a 2xx.

Only the paired account's `source = 'beacon'` rows go: a desktop can have held
other logins. Pairing clears `sent_at`, since it may be a different server, and
sending a row twice to the same one changes nothing.

Settings go through the existing route: `POST /account-settings` writes locally
and queues the field, `GET` asks the server and lays unsent fields on top. The
renderer knows nothing about any of it, and its "server wins" at login is
unchanged.

## Lyrics corrections

Per song in connect (`core/lyrics_offsets.py`), rather than as one list in the
account settings: those are written whole, so a device holding an older copy
would take back a correction made elsewhere. Zero is kept as a row, so that a
device still holding the old value hears it was undone. The renderer keeps
reading localStorage, and brings it in step at login: the account wins for
songs it knows, and what only this device knows goes up. A song shown in
between brings its own along with its sheet (`offset` in the answer to
`lyrics-sheets`, missing from an older server), so an open window does not show
a sheet picked elsewhere with the correction of the last one. Picking another
match resets the correction.

A correction remembers the sheet it was made for (`sheets` beside `offsets`,
`offset_sheet` beside `offset`; `{"source": "file", "id": ""}` is the file's own
lyrics) and moves no other. Where that is unknown, because it is older or comes
from an older side, it goes for whatever the account sees. A match picked by
hand takes none made for another sheet, so the sheets go up before the
corrections. An older server leaves `sheets` unread, and a desktop keeps its own
when the value comes back unchanged without one.

## Lyrics sheets

Which sheet a song shows (source and id, `core/lyrics_sheets.py`), since two
devices looking it up by themselves can end at differently timed ones (#121),
and a correction only fits the sheet it was made for. The first one found
stands, one picked by hand replaces any other. Lyrics in the file itself come
before a found sheet, not before a picked one. A sheet with word times that
came in for a found one is reported with `instead_of`, and only replaces the
very sheet named there. A server from before that keeps its own; the desktop
stays with the new one and reports it again.

"No lyrics" is a pick as well, source and id `none`. Taken back, it goes up
once more, not picked and with `instead_of` naming itself, and stays as a row
that gives way to anything found. An app from before this does not know the
source and shows its automatic match.

Asked per song (`GET /device-link/lyrics-sheets?song_id=`), not as a whole:
there is one for nearly every song ever played. What the desktop has and the
server lacks goes up when its song is next shown. The matches picked by hand go
up at the pairing, with `unless_picked`: one picked on the server stays. Nor
does a sheet the server found replace a pick made on the desktop. A server from
before this answers 404, and the desktop keeps to its own.

### Picked by others

What other accounts on the same media server picked (`core/lyrics_shared.py`)
comes beside the account's own, as `shared` in the answer: the sheet most of
them have, and for each sheet the usual correction. It is worked out on every
question and never stored under the account it is offered to, or a desktop would
send it back up as that account's own. A paired desktop passes on the server's
and does not look among its own accounts; `null` says that the server was not
reached or is older. The app shows it like a found sheet. Correcting its timing
makes it the listener's own pick.

## Custom themes

The list follows the account as `customThemes` in the settings, whole, since a
theme is rarely edited on two devices at once. Which theme is on stays with the
device. A theme deleted elsewhere falls back to Beacon on this one.

## Milkdrop

The choices (when the preset changes, the pool, the preset
picked by hand) follow the account as `milkdrop` in the settings, whole, like
the themes. Whether Milkdrop is on stays with the device.

Uploaded presets are rows of their own (`core/milkdrop_presets.py`), each with
a stamp of when it last changed, the newer one winning. A deleted preset stays
as a row without its contents, so the deletion reaches the other side. They go
by id rather than whole: a preset can be hundreds of KB.

- `GET /device-link/milkdrop-presets` lists every row with its stamp, without
  contents; `GET .../rows?ids=` returns up to 10 whole rows; `PATCH` takes up
  to 10, 4 MB (the Docker image's nginx limit under `/device-link/`).
- The desktop queues the ids it changed (`pending_milkdrop_presets`) and sends
  them 5 at a time. Pairing queues what is newer here than on the server.
- Opening the list on the desktop first pulls what the server has newer, into
  the local copy, which then answers on its own while the server is away.
- A server from before presets were shared answers 404: nothing else in the
  pass waits for it, and the queue stays for a newer one.

## API keys

The server's administrator enters the Last.fm and Fanart keys once for everyone
on it, but each desktop app is an installation of its own. Any paired desktop
can borrow them, confirmed device by device when its key is made, and off
unless confirmed, because they end up in a file on that computer. The person
making the key decides, not an administrator: those keys are free and quickly
replaced, and whoever has an account already uses them on the server. Changing
the answer takes a new key. The desktop keeps them apart from a key entered
there, which stays in charge, and gives them back on disconnecting or when its
key is refused.

## External sources

Built 2026-11-18 on `feature/source-sync`. The list of sources (`external_sources.json`:
id, name, icon, base_url, token) follows the pairing in both directions. Only
the setup travels: each side then talks to the app itself, with its own
connection, the way it did before. Neither side proxies the other's audio.

Decided:

- **Server to desktop, for every paired desktop.** Anyone with an account
  already uses the server's sources there.
- **Desktop to server only from an admin's key.** A source on the server is
  there for every account, and the server fetches its address from inside
  its own network: the reason Docker refuses to pair at all. A key knows no
  admin rights today, so making one by an admin can grant a new scope,
  `sources`, which nobody else is offered. It records the rights at that
  moment; an admin demoted later keeps it until the key is revoked. Without
  it, the desktop's own sources stay local and the server's are read-only
  there.
- **Tokens like the API keys.** A second switch when the key is made, off by
  default and for that device only (scope `source_tokens`): only then does
  `GET` send the tokens. Without it, the sources arrive without a token; a
  token entered on the desktop stays local, is never sent up and is not
  overwritten by a sync. Lent tokens are dropped on disconnecting and when
  the key is refused, as the API keys are; the sources themselves stay, like
  the settings.

The other rules, set without a separate question:

- **The id is shared.** Both sides keep the id the source was made with, so a
  sync is a merge by id. At pairing, a source whose normalised `base_url`
  matches one on the other side is the same app and takes the server's id.
- **Newest wins, per source.** Each entry gets an `updated_at`, and a deletion
  leaves a `deleted_at` tombstone (kept 90 days, as long as the items) so the
  other side hears about it instead of sending it back.
- **Loopback stays local.** `localhost`/`127.0.0.1` means a different machine
  on each side: such a source is neither sent nor taken.
- **Twelve at most** on each side. The server takes no new source past it
  (the desktop's stays unsynced), and a desktop takes no more of the
  server's than fit beside its own.
- **History needs nothing.** An `ext:` id is a hash of the audio URL, so with
  the same `base_url` both sides give a song the same id and the synced plays
  line up. A source the other side cannot reach shows its tab with the
  existing "not reachable" answer; an address only one side can resolve (a
  Docker container name) is the person's to change, the guide says so.

Routes, key only like the rest: `GET /device-link/external-sources` (all
sources and tombstones, tokens only with `source_tokens`) and `PATCH
/device-link/external-sources` (refused without `sources`). In `send_once()`
a desktop with `sources` sends all its shareable sources with their
`updated_at` and a token only where it changed here (`token_pending`); the
server merges and answers with its list, which the desktop adopts, matching
an unsynced source of the same address to the server's id. Without the
right it only reads. The scopes come with every `/info`, so a key made
again is noticed on the next pass. A server older than this answers 404,
and the pass goes on without the sources.

Media servers linked to the account go to the desktop the same way, as a list
without logins (`GET /device-link/linked-servers`), see `multi-server.md`.

On the desktop each source carries `synced` (came from or went to the
server; such a source is read-only there unless the key has `sources`,
apart from its token) and `token_lent` (dropped on disconnecting or a
refused key). A token-only change does not move `updated_at`, or an
unpushed token would make an older copy of the rest win.

## What the server decides about incoming rows

- **Time.** Stamped by the desktop's connect. More than a day ahead is dropped.
- **The same play twice.** Same song within `_SAME_PLAY_SECONDS` of a neighbour
  counts once.
- **Imports.** An import only covers what is older than Beacon's first own
  play. A batch that moves that point back cuts the import to match. This can
  drop scrobbles made outside Beacon in the overlap; that is the price of never
  counting a play twice.
- **Milestones.** The first sync is sent as `backfill` and resets them, so the
  next visit sets a silent baseline, as after an import. The desktop's own
  milestones do not go up at pairing for the same reason.

## Reading

While paired, the desktop's `/play-history/summary` answers from the server and
falls back to the local log when it cannot. The Stats page's period charts
(`/play-history/charts`) do the same for their window. Unsent local plays are
added on top of the server's answer, so a song just played counts at once.

## Apps of your own

Built. The specification for whoever writes one is `docs/help/faq/apps-and-api.md`.

The same key, for apps listeners write themselves: a desk display, a stream
overlay, a dashboard. Read only, one account, and it needs a Beacon server: a
desktop app on its own does not offer this.

**In:** listening history, statistics, what is playing now, synced lyrics of
what is playing now.

**Out, on purpose:**

- Library and streams. Other players do that better, and a key has no media
  server login to do it with.
- Reporting plays from outside. A play cannot be deleted, song ids differ per
  player, and players that scrobble can already be imported.
- The Last.fm and Fanart keys, the account's settings, cast permissions, Hue,
  and other accounts.

### What a key may do

A key has a list of scopes, chosen when it is made and checked per route:

| Scope         | Allows                                                     |
| ------------- | ---------------------------------------------------------- |
| `sync`        | everything the desktop app uses today                      |
| `api_keys`    | `GET /device-link/api-keys`, only together with `sync`     |
| `history`     | `/v1/history`                                              |
| `stats`       | `/v1/stats`                                                |
| `now_playing` | `/v1/now-playing`, its event stream and its cover          |
| `lyrics`      | `/v1/now-playing/lyrics`, only together with `now_playing` |

A key is a desktop's or an app's, never both: `sync` cannot be combined with a
read scope. The Settings section is "Beacon apps and automation" (until
2026-12-14 "Apps and devices"). Making a key starts with
Beacon desktop app (today's form, with today's switch for the API keys) or
Own app (one switch per read scope, all off). The list shows what each key may
do. A different answer takes a new key, as for the API keys.

Migration 5 replaces `may_read_api_keys` with `scopes`: every existing key
becomes `sync`, those with the right `sync,api_keys`.

### Routes

All under `/device-link/v1/`, so no new exception in anybody's reverse proxy,
and with the same `X-Beacon-Device-Key` header. The routes outside `v1` stay
private to the desktop app and may change with it; `v1` may only grow.

| Route                     | Answer                                                   |
| ------------------------- | -------------------------------------------------------- |
| `GET /me`                 | `username`, `scopes`, `beacon_version`, `api_version`    |
| `GET /history`            | plays in order of arrival, see below                     |
| `GET /stats`              | `total`, `live_since`, `top`, `milestones`, `timestamps` |
| `GET /now-playing`        | see below; `{"playing": false}` when nothing is          |
| `GET /now-playing/events` | server-sent events, one on each change                   |
| `GET /now-playing/cover`  | the image, through connect's existing artwork cache      |
| `GET /now-playing/lyrics` | `song_id`, `synced`, `lines`, `offset`                   |

`/me` takes any key. Scope missing is a 403, a wrong key a 401, too many
requests a 429. A desktop refuses an app's key when pairing.

Limits to start from: 120 requests a minute and 3 open event streams per key.

### History

`GET /history?cursor=&since=&until=&limit=` (at most 500, default 100). Each
item: `id`, `ts`, `source` (`beacon` or the import it came from), `song_id`,
`title`, `artist`, `artist_id`, `album`, `album_id`, `genre`, `duration`.

**Ordered by arrival, not by time played.** A desktop that was offline delivers
plays dated days ago, so a dashboard paging by `ts` would never see them.
`next_cursor` is `rowid` based; asking again with it returns only what is new.

**Rows can also go away.** An import can be fetched again, and a desktop batch
can cut one back. `rowid` is also reused once the newest rows are gone. So
`accounts` gets a `history_epoch`, raised whenever rows are removed, and the
cursor carries it: a cursor from an older epoch answers 410, and the app starts
over.

No `cover_art_id`: with no session behind a key, no route could use it.

### Statistics

`/play-history/summary`'s data under a field list of its own: `top.songs` and
`top.albums` have `title`, `artist`, `album_id`, `plays`; `top.artists` `name`,
`artist_id`, `plays`; `top.genres` `name`, `plays`. `milestones` is what the
Stats page last saw, null before its first visit and after an import. No current
streak: only the client knows the listener's time zone, which is why
`timestamps` is there. `milestones` has the best streak reached.

### What is playing now

The one part that needs new plumbing, because connect does not know all of it:

| Playing on                   | Known to the server today                             |
| ---------------------------- | ----------------------------------------------------- |
| A cast started on the server | yes, per session, and sessions name their account     |
| A browser or phone, locally  | no: `/lights/local` has an id only, and only with Hue |
| The desktop app              | no: that is another connect                           |

Built in that order, each usable without the next:

1. **Casts.** `registry.all()` filtered by the key's account.
2. **Local playback.** A report from the renderer to connect, with title,
   artist, album and duration, independent of the lights. On each change (song,
   play/pause, seek) plus every 30 seconds, since connect carries the position
   forward. A report older than 90 seconds counts as gone.
3. **Desktop.** Its connect passes the same report to the server over
   `PUT /device-link/now-playing` (`sync`).

With several at once: what can be heard before what is paused, then a cast
before a device playing by itself, then the one that started last. A window
tells connect through `POST /now-playing/report`, and the answer says whether
any app wants to know: told no, it stays quiet until the next song. So an
account with no such key costs one request per song. A browser leaves its casts
out, since connect knows those; the desktop reports them with their `devices`.

```json
{
  "playing": true,
  "paused": false,
  "kind": "song",
  "source": "cast",
  "devices": ["Living room"],
  "song": { "id": "", "title": "", "artist": "", "album": "", "duration": 214 },
  "radio": null,
  "position": 31.4,
  "at": 1762632000.123
}
```

`position` is correct at `at`; the app carries it forward. For radio, `kind` is
`radio`, `song` and `position` are null, and `radio` has `station` and `title`
(the station's own "Artist - Title", null during an advert).

`devices` is a list because a cast can be grouped. The event stream asks once a
second rather than subscribing, since playing can start in a session that does
not exist yet when the stream opens. It sends the state at the start and then
on a new song, pause, resume, seek or stop, not as time passes.

**A list of fields, never `build_status_dict()`.** That carries the queue and
stream diagnostics, and `cover_art_url` holds the media server's credentials in
its query string on Subsonic. The same goes for the event stream: it does not
forward `session.event_bus`.

**Event streams.** Header only, no `?key=`, unlike `/remote/events`: this key
crosses the internet and URLs end up in proxy logs. A browser app reads the
stream with `fetch` or polls. A stream that stays open has to do two things a
request gets for free: look the key up again on every keepalive, so revoking
ends it, and count as use, or the green light goes out while it runs.

**Cover.** Needs a signed-in session of that account on the server to reach the
media server, so with nobody signed in there, playing on the desktop answers
404 and the app shows its own placeholder.

### Lyrics

Only for what is playing now, not by search: a free search would turn the key
into a proxy to the lyrics providers, and each lookup tells them what somebody
listens to. Uses `lyrics_for_apps()`: the sheet the account sees, or else the
automatic match, from the cache everybody shares. The account's correction from
`lyrics_offsets` is returned as `offset` and not baked into `lines`, and is 0
where it was made for other lyrics than these.

A line counts as reached at `position - offset >= time`, as in Beacon's own
panel. A song with no lyrics found answers 200 with no `lines`; nothing playing,
or radio, answers 404.

### Reaching it

- **nginx:** `location /device-link/` has `proxy_buffering off`, as `/party/`
  does. The event stream's keepalive stays well inside nginx's read timeout.
- **CORS:** `/device-link/v1/` answers any origin (`*`, no credentials, nothing
  here uses cookies), from a middleware outside the error boundary, so a crash
  reaches a page as a 500. A preflight is answered before the key check, since
  it cannot carry one. Only `v1`: the other routes keep their allow list.
- **Limit:** 120 requests a minute per key, on `v1` only: a desktop catching up
  sends more than that and is not somebody's loop.

### For AI assistants

Somebody writing such an app today has an assistant write it, so the routes
describe themselves:

- `GET /device-link/v1/openapi.json`, without a key, because an assistant has to
  read it before anyone hands it one. Built from the `v1` routes alone; connect's
  own OpenAPI stays off. The routes have real response models, so the description
  cannot drift from what they answer.
- `connect/tests/device_link_v1_contract.json` is what `v1` has promised: a test
  fails when a route or field in it goes or changes. New ones are allowed.
- Settings offers to copy instructions for a new app key. The function building
  them does not take the key: a chat with an assistant leaves the house.

Not built: `llms.txt` and an MCP server, which would say the same thing again.

### Documentation

A new page, `docs/help/faq/apps-and-api.md`, linked from the Settings section:
how to get a key, every route with its scope, fields, errors and limits, a
`curl` example, the rule that `v1` only grows, and what can be built with it:

- a desk display or e-ink frame showing the song and cover
- a stream overlay
- a Discord or chat status
- karaoke on a television
- a yearly review, or a Grafana dashboard
- a personal backup of the history as a file
- a "listening to" box on a home page

`faq/privacy.md`'s "Who can see what I listen to?" gets a sentence: a key with
these rights tells that app live what is playing.

### Order of work

1. Scopes, migration, checks on the existing routes, `/me`, the Settings form.
2. `/history` with `history_epoch`, `/stats`.
3. nginx, CORS, limits.
4. `/now-playing` and its events for casts, with cover.
5. Local reports, then the desktop's.
6. `/now-playing/lyrics`.
7. The FAQ page, `faq/privacy.md`, `CHANGELOG.md`.

### How to check it

- Each route with a key lacking its scope, a revoked key, no key, and another
  account's key. A desktop key must not read `v1`, an app key must not reach
  `/settings`, `/listens` or `/api-keys`.
- History: a late delivery appears after the cursor; a repeated import answers 410.
- No response from `v1` contains a media server credential, tested against a
  session whose cover URL has one.
- Revoking ends an open event stream.
- Two accounts on one server never see each other's playback.
- Breaking each of these in a copy turns the suite red.
- The nginx rule and an event stream through it on a real image, which needs
  the maintainer's build.

## Control and home automation

Built. Replaces the integration
key: Home Assistant becomes an app with a device key, and a key can be given
the right to steer playback.

### Why

The integration key (`core/integration_key.py`) is one per installation, has no
label, no rights and no last-used time, and only exists on the desktop app. A
device key has all of that and belongs to an account, which is also what makes
control possible on a Docker server: whoever holds the key steers that
account's playback, never another listener's.

### Scopes

| Scope     | Allows                                                                          |
| --------- | ------------------------------------------------------------------------------- |
| `control` | `/v1/player`, its events, cover and devices, and the transport commands         |
| `library` | `/v1/library/*` and the commands that start or queue something; needs `control` |

A display with a pause button gets `control`; Home Assistant gets both. Both are
app scopes: never together with `sync`.

### The desktop app offers keys too

Apps and devices shows on the desktop app as well, with Own app as the only
kind: a desktop does not pair with another desktop, so `sync` and `api_keys` are
refused there (`server_link.AVAILABLE`). All read scopes work there too; they
answer from the desktop's own log. The key belongs to the account signed in on
that desktop. An app reaches it on the LAN by the fixed port, which moves from
the home automation section to Apps and devices, and mDNS announces it while
any key with `control` exists.

### Who answers: the player

- **Desktop app.** Its one window, through the remote relay that home
  automation uses today (`relay_command`, the snapshot). Only while the window
  is signed in as the key's account; otherwise `/v1/player` says
  `"available": false`, commands answer 409 `not_available`, and Home
  Assistant shows the player as unavailable. 503 is only for a window whose
  relay dropped mid-command.
- **Server.** Only casts. A browser tab is never steered: a tab is somebody
  sitting in front of it. The player is the account's cast that can be heard,
  else the paused one, else the newest, as `/now-playing` chooses. Commands go
  to its session directly, whether or not the tab that started it is still
  open. Without a cast, `/v1/player` is available and `idle`, offering only
  the library commands, which can start one (below); transport commands
  answer 409 `nothing_playing`.

On the server, play, pause, seek, stop, volume, next, previous, shuffle and
repeat act on the session itself. Next and previous step through
`session.state.queue`, sharing the auto-advance's code; shuffle reorders it
from `original_queue`. An open tab follows through `reconcileFromStatus()`, as
it does after a reload, and that is the part to test hardest: its queue must
not drift from the server's.

### The media login

Browsing and starting playback need the media server, and on a server nobody
may be signed in: a session is in memory and ends 30 minutes after the last
tab. So a key with `library` carries the media login of the session that made
it (Jellyfin and Plex: the access token; Navidrome and Subsonic: the password,
which their token auth needs).

It is encrypted with a key derived from the device key's own secret (HKDF,
AES-GCM). The server stores only the secret's hash, so it can open the login
only while an app presents the key: the database, or a backup of it, gives
nothing away. A login the media server refuses (password changed, token
revoked) answers 409 `media_login_rejected`, and the listener makes a new key.

The desktop app does the same, so one code path serves both; its player is
still the window.

### Starting playback

`play_*` and `queue_*` on the desktop go to the window. On the server, connect
builds the queue itself from the stored login and casts it:

- to the speakers of the account's current cast, replacing its queue, or
- to the speakers named in the command (`devices`), with the account's cast
  permissions and the usual claims: a speaker another listener holds answers
  409 rather than being taken over.

That cast goes into the account's own connect session, the one every browser
of the account shares (`connect/core/session_keys.py`), so an open tab shows
it and one opened later picks it up. A browser signed in there keeps its own
login. Where the account uses its server under a second address, the session
most recently in use is taken.

A key only works while its account's server is one people may sign in at
(`connect/core/allowed_servers.py`).

Without either, 409 `no_speaker`. `GET /player/devices` lists what may be
named.

### Routes

All under `/device-link/v1/`, so the contract test and the OpenAPI document
cover them.

| Route                           | Scope     |                                                        |
| ------------------------------- | --------- | ------------------------------------------------------ |
| `GET /player`                   | `control` | the state below                                        |
| `GET /player/events`            | `control` | server-sent, on every change, as `/now-playing/events` |
| `POST /player/commands`         | `control` | `{type, ...}`, answers once applied                    |
| `GET /player/cover`             | `control` | cover of the song playing in the player                |
| `GET /player/devices`           | `control` | speakers to cast to, `?rescan=true` for a sweep        |
| `GET /library/playlists[/{id}]` | `library` |                                                        |
| `GET /library/albums`           | `library` | paged, `?search=`                                      |
| `GET /library/radio-stations`   | `library` |                                                        |
| `GET /library/cover/{id}`       | `library` | a cover from these lists                               |

The state is a field list of its own, never the relay snapshot, which carries
party internals, the theme and a session id:

`available`, `state` (`playing`, `paused`, `idle`), `source` (`local` or
`cast`), `song`, `radio`, `position`, `at`, `volume` (0-1: the speaker's with
exactly one, otherwise the window's), `shuffle`, `repeat` (`off`, `all`,
`one`), `autoplay`, `queue`, `queue_index`, `devices`, `interrupted`, `party`
(`running`, `guests`, `listeners`, `listen_kbps`), and `commands`, what the
player takes right now.

Commands are absolute where the app's own buttons toggle: `shuffle` takes
`on`, `repeat` takes `mode`, `autoplay` takes `on`. The window turns them into
toggles. Transport: `play`, `pause`, `next`, `previous`, `seek`, `volume`,
`shuffle`, `repeat`, `autoplay`, `devices` (the speakers to play on, empty for
this device), `queue_jump`, `resume_interrupted`. Library: `play_song`,
`play_album`, `play_playlist`, `play_radio`, `play_song_radio`, `queue_next`,
`queue_add`. An unknown command is a 422, so an app can tell a newer Beacon
from a mistake.

Commands count against the 120 a minute like any other request. Images
(`/player/cover`, `/now-playing/cover`, `/library/cover/*`, station logos) have
a budget of their own, 600 a minute: a media browser opening a list of albums
asks for every cover in it at once.

`devices` on the desktop goes through the window like the phone remote's
picker. That picker takes a speaker over after the listener saw who holds
it; an app may not have shown anybody, so connect answers 409
`device_in_use` for a speaker held by another session before relaying. On a
server it joins the new speakers and then lets go of the others, and never
takes one over either.

### Home Assistant

The integration takes an address (`http://desktop:port` or
`https://beacon.example`) and a device key. mDNS finds a desktop or a server
and fills in the address; a server announces nginx's port. A new entry speaks only `v1` (`api_v1.py`), mapping its
fields onto what the entities read today, so the entities stay as they are; an
entry made with the integration key keeps its old client until it is switched.
On a server, the player entity is the account's casts. A speaker picked while
nothing plays is remembered by the client and named in the next `play_*`.

### Retiring the integration key

Removed after 1.13.0: `/remote/*` takes only the phone password, and Home
Assistant asks an entry still on the old key for a device key (a reauth in
place of the repair). What follows is the deprecation step as planned.

Announced, not removed. Nothing that works today stops working in this release:

- `/remote/*` keeps taking the integration key, and a key can still be made.
- The home automation section says the key is being retired and points to Apps
  and devices and the guide.
- Home Assistant entries set up with the old key keep running and get a repair
  issue recommending to set the integration up again with an app key.
- `CHANGELOG.md` gets a Deprecated entry, the API reference a notice at the top.

Removal is a later release's decision: then `/remote/*` takes only the phone
password, and `integration_key.py`, `integration_streams` and the old section go.

### Order of work

1. Scopes, the desktop showing Apps and devices, the fixed port and mDNS moved.
2. The media login on the key, encrypted; `/v1/library/*` through it.
3. `/v1/player*` on the desktop through the relay, contract and OpenAPI.
4. `/v1/player*` on the server: choosing the cast, commands on the session,
   next, previous and shuffle on the server, the tab following.
5. Starting playback on the server.
6. Home Assistant: the `v1` client, the config flow, the repair issue.
7. Deprecation notices, docs (`apps-and-api.md`, the home automation guide and
   reference), `CHANGELOG.md`.

### How to check it

- A key of account A never sees or steers B's casts, on one server; a desktop
  key does nothing while the window is signed in as somebody else.
- A key without `control` gets 403 on every player route, without `library` on
  every library route and library command.
- The stored login: absent from the database in clear, unreadable with another
  key's secret, and a 409 once the media server refuses it.
- Two casts of one account: the audible one is steered.
- With the tab open and closed: pause, seek, next, previous and shuffle from
  the key, and the tab showing the same queue and song afterwards.
- Starting on a speaker another listener holds answers 409 and leaves it alone.
- Revoking ends an open player stream.
- Old Home Assistant entries keep working against this release unchanged.
