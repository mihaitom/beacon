# Plan: several media servers at once

Status: all phases built 2026-12-08 on `feature/multi-server`. Covered by the
test suites, not yet measured or tried on real servers.

## What it is for

Beacon is signed in to exactly one media server. With this, Settings can
connect further ones - Navidrome or another Subsonic server, Jellyfin, Plex,
in any mix - and their libraries appear in the existing library selector
(`multi-library.md`), to be switched on and off like a second library on the
same server. Queue, search, Home and casting work across all of them.

With no further server connected, nothing changes.

## The main decision: one main server, others linked to it

**The login stays what it is.** The server somebody signs in to is the _main
server_. It alone decides who they are in Beacon: the session id, account
settings, play history, cast permissions, admin rights over the installation.
Further servers are _linked_ to that account and contribute music only.

Servers with equal standing would need Beacon accounts of its own, and
everything filed under `(server type, url, user)` would have to move. The own
library brings such accounts in its phase 2 (`own-library.md`); until then the
price is that **with the main server down nobody can sign in**, even if a
linked one is up.

Ids on the main server stay as they are. Queues, history, settings and caches
of existing installations need no migration.

## How it works

```
renderer --- /rest/getAlbum?id=srv:k3f9:42 ---> proxy.py --+--> main server      (plain ids)
                                                           +--> linked server k3f9  id=42
         <-- every id in the answer as srv:k3f9:... -------+
```

### Ids carry their server

Two Navidromes, or two Plex servers, can both have an album `42`. A linked
server's ids are therefore `srv:<key>:<id>` everywhere outside the one place
that talks to it. `ext:` ids (`external-source.md`) already work like this.

The key has to be the same on every device and after removing and re-adding a
server, since it ends up in history, queues and playlists. It is a hash of the
server's own identity (Jellyfin's server id, Plex's machine identifier, for
Subsonic the normalised address), worked out once and then stored with the
entry. Changing the address later keeps the key.

### Routing in connect, merging in the renderer

**connect routes by id.** It takes the prefix off, uses that server's client,
and puts the prefix on every id in the answer: `id`, `parent`, `albumId`,
`artistId`, `coverArt`, the `artists`/`albumArtists`/`contributors` lists,
playlists, music folders. One function, used by `proxy.py` and by
`subsonic_call()` in `media/dispatch.py`, so the remote control, the party
and the app API get the same behaviour.

**Internal callers need no change.** `get_track`, `get_stream_url` and
`get_cover_art_url` already pass through a decorator for `ext:` ids
(`routes_by_id` in `media/base.py`). The linked clients hang on the main
client and the same decorator hands a prefixed id to the right one. That
covers casting, transitions, waveform, visualizer and lights. A wrapper
around `session.media` was rejected for `ext:` because of the `isinstance`
checks, and that still holds. `get_similar_songs2` joins the decorated methods.

**Lists are merged in the renderer.** It already holds the whole catalogue and
filters it locally. It loads one catalogue per server, each with its own cache
record, page size and TTL (both depend on the server type today), and
`allSongs`, `albums` and `artists` become the union. A merged, paged listing in
connect was considered and dropped: every page would wait for the slowest
server, and one that is down would break the list.

Calls by id stay as they are in the renderer. Only the list calls get a loop
over the servers, with a parameter naming the server.

| Merged                         | How                                                            |
| ------------------------------ | -------------------------------------------------------------- |
| Albums, artists, songs, genres | union of the catalogues                                        |
| Search                         | already local, works by itself                                 |
| Newest, recent, most played    | by `created`, `played`, `playCount`; taken in turns if missing |
| Random, Rediscover             | drawn from each, then shuffled                                 |
| Favourites, playlists          | one request per server                                         |

### The library selector

`getMusicFolders` is asked of every server. The selector groups libraries under
their server; a linked server with a single library is one entry with the name
it was given in Settings. The selection stays one list, `libraryFolders`, with
prefixed ids for linked servers.

One trap: `active` in `stores/libraryFolders.ts` drops ids the server has not
just reported, and an empty result means "all". With only server B selected and
B offline, the app would suddenly show everything from A. The last known folder
list has to be kept per server.

### Logins

Stored **in connect, per verified account**, so a server linked on the desktop
browser is there on the phone too. Written like the API keys (file mode 0600),
never sent back to a client.

- Filed under the account `/config` verified, not under the identity the
  account settings use: that one is partly claimed by the renderer. A Plex
  login without a confirmed name cannot link servers until signing in again.
- `/config` attaches the linked clients without waiting for them. A dead linked
  server must not slow down or fail the login.
- `_key_session()` in `routes/player_server.py` builds a session from an app's
  key and has to attach them as well.
- A Jellyfin or Plex token is kept, for Subsonic the salted token query, as
  today. No passwords.

Keeping them per device, next to the main login, would store nothing new in
connect, but every phone and browser would have to sign in to every server
again.

## Admin rights

**Rights on a linked server end at that server.** Being admin on one's own
Jellyfin must not make anybody admin of a Beacon whose main server is someone
else's.

| Right                                            | Decided by                         |
| ------------------------------------------------ | ---------------------------------- |
| API keys, AudioMuse, log level, sources, pairing | main server                        |
| Cast permissions, other people's history         | main server                        |
| Scanning a library                               | the server it is on                |
| Other people's playlists, smart playlists        | the server the playlist is on      |
| Radio stations                                   | main server; linked ones not shown |
| Linking servers                                  | everyone, for their own account    |
| Whether linking is allowed at all, and to where  | whoever runs the installation      |

`authStore.capabilities` is one answer for the whole app today, and 74 renderer
files read it or `serverType`. It becomes two questions: what the installation
allows (unchanged) and what the server of _this item_ can do,
`capabilitiesOf(id)`. Concretely: no stars on a Jellyfin song next to a
Navidrome song that has them, a favourite on Plex that is a five-star rating,
columns and filters that exist for part of the list only. This is the largest
piece of work in the renderer.

**`SERVER_LOCK`** promises that an installation talks to one server only.
Linking is off there, in connect and not just in the UI, unless the operator
names allowed addresses in `LINKED_SERVER_URLS`.

## Playlists

A playlist lives on one media server, and no server can hold another's songs.
**It stays that way: there are no playlists across servers.** Mixing happens in
the queue.

- The playlists of all servers are listed, with their server's name.
- Only songs from the same server can be added. The picker shows the other
  playlists disabled, with the reason. For a selection from several servers
  that is all of them.
- "Save queue as playlist" is disabled for a mixed queue, with the same reason.
- `proxy.py` refuses a mixed request as a whole, rather than dropping songs
  quietly.
- A new playlist goes to the server its songs are from, an empty one to the
  main server.

Smart playlists stay with Navidrome, which evaluates the rules over its own
songs.

Rejected: playlists of Beacon's own in connect, which no other app would see
and which would only be as safe as the backup of Beacon's data directory. Also
rejected: splitting one playlist into a part on each server. The common order
has nowhere to live, and an edit in another app would tear it apart.

## Everything else that spans servers

| Feature                  | Behaviour                                                                                                                                              |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Favourites, ratings      | written to the song's own server                                                                                                                       |
| Scrobbling               | reported to the song's own server. If only the main server forwards to ListenBrainz or Last.fm, plays from the others do not arrive there              |
| Play history, Stats      | everything in one history under the main account. Old plays of a linked server are not imported                                                        |
| Song Radio, Autoplay     | the seed's server says what is similar, the others add songs by those artists and by ListenBrainz's similar ones, see below                            |
| AudioMuse                | asked for the seed's server, which it must know. No path between songs of two servers                                                                  |
| Queue on the server      | takes only the main server's songs, as with `ext:` today. A mixed queue would come back shortened, so it is not saved, and the queue menu says why     |
| Party                    | see the risks                                                                                                                                          |
| Pairing desktop + server | the list of servers is synced (key, name, address), the logins are not: `device-link.md` keeps logins off a second machine. The desktop asks once each |

## Duplicates

The likeliest setup is two servers over the same files, or a friend's library
that overlaps. Then everything appears twice.

- **Albums and songs are not merged.** They are two copies with their own
  favourites, ratings and quality. With more than one server shown, the album
  page names the server (the library badge that exists already).
- **Artists are merged by name** in the renderer
  (`services/library/mergeArtists.ts`). connect still knows one id per server;
  the merged entry keeps the others in `elsewhere`, and a heart or a rating is
  written to each. Two entries stay apart if one server lists both, or if their
  MusicBrainz ids differ.
- **On linking**, Beacon compares albums by artist and title. If most are
  already there, it says so and offers to leave the server switched off in the
  selector.

## Radio across servers

`similarSongs()` in `stores/playback/similar.ts`. A server only finds songs
similar to one of its own, so the others are searched by artist name in the
catalogue the renderer holds. The names come from the seed, from the artists
in its server's answer, and from ListenBrainz where recommendations are on.
That last one is what finds an artist only the other server has. At most five
songs per artist, and no recording that is there already.

Two paths stay on the seed's server on purpose:

- **AudioMuse**, which compares sound. Songs picked by name would water that
  down.
- **connect's own Autoplay** (`routes/stream.py`) and the app API's
  `play_song_radio`. connect does not hold the catalogues and does not filter
  by the selected libraries, so it could bring in a server that is switched off.

## Pairing and apps

- The desktop fetches the server's list (`GET /device-link/linked-servers`: key,
  name, type, address, user name) when pairing and on every sync, and offers
  what is not linked locally. Signing in keeps the key even at another address,
  since the shared history holds ids with it. Nothing goes the other way.
- The app API attaches the linked servers on each request. Albums by name are
  merged page by page (`_Listing` in `core/app_library.py`), read only as far
  as an app has paged.

## Risks

### Security

1. **Logins reaching the wrong server.** The most serious one. Since
   phase 0 `_proxy()` forwards only listed headers and keeps Beacon's token and
   session id to itself, but the query still carries the main server's
   `u`/`t`/`s`. To a friend's server that hands over the account, so a linked
   server's requests get their own login instead. `_fetch_cover()` likewise takes
   `auth_headers()` from the main client and would send its token along.

2. **Settings meant for the main server.** With `NAVIDROME_INTERNAL_URL` or
   `JELLYFIN_INTERNAL_URL` a second server of that type would silently be the
   first one again, and the first would receive the second's login. Since phase
   0 `build_client()` only uses an internal address it is given; a linked server
   gets none. `MEDIA_SERVER_CLIENT_CERT` still goes to every server.
   `login-connection-options.md` replaces it with one per login.
   Both variables are gone since 2026-12-13; the internal address is the
   account's own, entered on the login page.
3. **Party guests see more than intended.** For guests an empty choice means
   "all libraries". Linking a private server would open it to everyone with the
   invite. For guests, linked servers are off until the host ticks them.
   Enforced in connect, on both paths.
4. **Stored logins.** Today connect keeps a media login only sealed with an
   app's key. Linked logins are readable for whoever can read the data
   directory. Encrypting them with a key lying next to them would only look
   safer. The help page says so and recommends a separate account on the linked
   server.
5. **Requests to any address.** Anybody signed in can make connect contact an
   address inside the network. The login form allows that today as well, but
   linking makes it permanent. Errors must not repeat what the address answered.
6. **Mixed-up caches.** connect's cover cache is keyed by the main server plus
   the cover id. The key in the id has to be derived from the server, not
   numbered per account, or two users' "server 1" would show each other's covers.

### Operation

7. **A slow or dead linked server drags the rest down.** Connection pools
   (60 s timeout) and the twelve cover slots are shared. Each linked server gets
   its own limits, a short connect timeout, and a pause after repeated failures.
   This area has caused trouble before:
   `investigations/streaming/slow-media-lookup-freezes-streaming.md`.
8. **An expired login signs the user out of Beacon.** The renderer reads a 401
   from connect as its own session having ended. A linked server's 401 must
   never be passed on; the server is marked "sign in again" in Settings.
9. **Offline servers.** The cached catalogue stays visible, marked as offline.
   A failed refresh must never be stored as an empty library. The queue skips
   what cannot be played, as it does now.
10. **Servers over the internet.** Casting and transitions read ahead from two
    songs at once, perhaps from two servers. The upload of the far end decides.
    Speakers load covers straight from the media server and may not reach it;
    covers of linked servers should go through connect.
11. **Size.** Two libraries of 20,000 songs are twice the memory and twice the
    work for each filter, on the phone too. To be measured in phase 1.

### Scope

12. **Three server types in every combination.** A forgotten place does not
    fail, it treats a song as the main server's: an unknown id at best, another
    song with the same number at worst. Hence the prefix instead of a separate
    field, and a test that runs over every endpoint.
13. **Support.** Every report then starts with "which servers, which is the
    main one". Settings > System has a summary to copy, with type and state and
    without addresses.

## Phases

Each ends in something usable.

0. **Groundwork, useful by itself** (built 2026-12-08). An allow-list in
   `_proxy()`, internal addresses passed in rather than read by
   `build_client()`, one dispatcher (`media/dispatch.py`) instead of the type
   checks in `proxy.py`, `coverart.py` and `party_library.py`. The own library
   needs the last one too.
1. **Prototype** (built 2026-12-08 together with phase 2, not yet measured
   live). One linked server, entered by hand: id routing, catalogue per
   server, selector, local playback and one cast. Measured with the test
   servers: start-up, memory, behaviour with the linked server switched off.
   _Stop here if the phone gets slow or the mixing feels wrong._
2. **First release** (built 2026-12-08, live test open). Settings section (add, rename, sign in again, remove) with
   the existing login flows of all three types, capabilities per item,
   favourites, ratings, scrobbling, server playlists, Home, scan per server,
   party rule, `SERVER_LOCK`, remote control.
3. **Finishing** (built 2026-12-08, live test open). Artists merged by name, Radio across servers, the server list
   through device-link, linked servers in the app API.

Phase 2 is the bulk. For scale: several libraries on one server was seven
steps; this touches every place that one did, plus logins, capabilities and
failure handling.

## Testing

- **Table over all `/rest` endpoints**, for each linked type: the id arrives
  without prefix, every id in the answer has one, a new endpoint without an
  entry fails the suite.
- **Nothing of the main login** (`u`, `t`, `s`, `p`, `apiKey`, tokens, cookies,
  session) in any request to a linked server, covers and streams included.
- Two servers with the **same ids**: the right song, cover, lyrics, waveform.
- A linked server that hangs, refuses, answers 401 or returns an empty list.
- A linked server's admin refused on every admin route of the installation.
- Party: search, album and wish for a server that is not released, both paths.
- Renderer: selection with an offline server, merged Home lists, mixed
  selections in the playlist picker.
- Live with the Navidrome, Jellyfin (both versions) and Plex test servers, each
  one once as the main server.

## Considered and left out

- **Only switching between saved logins.** Far smaller, and free of most risks
  above, but the libraries never mix, which is the point.
- **Moving or copying music between servers**, and syncing favourites or
  playlists between them.
- **The same server twice** with two accounts: ids would be ambiguous. Refused
  on linking, as is the main server itself.

## Decided (2026-12-08)

- **One main server, others linked to it.** Nobody can sign in while the main
  server is down; that is accepted.
- **Logins of linked servers are kept in connect**, per account and for all its
  devices, with what risk 4 says about it.
- **Everyone may link servers for their own account.** Not with `SERVER_LOCK`,
  unless the operator names allowed addresses.
- **No playlists across servers**, see "Playlists".
- **Artists appear once per server at first** and are merged by name in phase 3.
  Albums stay separate.
- **Song Radio and Autoplay stay on the seed song's server at first.** Phase 3
  looks for similar artists by name on all of them.
- **A mixed queue is not saved to the server**, rather than saved without the
  other servers' songs.
- **Order: phase 0, then this, then the own library**, which becomes one more
  server that can be main or linked.
