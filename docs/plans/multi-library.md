# Plan: multiple libraries (#108)

Status: steps 1 to 7 built 2026-11-30 on `feature/multi-library`.
Navidrome, Jellyfin and Plex tried against real two-library servers -
see "Still to check live" below for what that found and what is left.
Code: `stores/libraryFolders.ts`, the membership map and `visible*` getters in `stores/library.ts`,
`songsInScope()` in `stores/playback/shared.ts`,
`components/library/LibraryFolderMenu.vue`.
Navidrome, Jellyfin and Plex in one go.

## What it is for

A server can hold more than one music library: Navidrome since 0.58
("Official", "Live Concerts", "Vinyl" in the issue), Jellyfin with several
music libraries, Plex with several music sections. Beacon today shows
everything mixed together, and on Plex it even shows only the _first_ music
section (`_music_section()` in `plex_bridge.py` stops at the first match) -
a second one is invisible.

The feature: a library selector that narrows browsing, search, Home and
Radio/Autoplay to the chosen libraries, and remembers the choice per account.
With only one library, nothing changes and no selector appears.

## What the servers actually do

### Navidrome (read in its source, `server/subsonic/helpers.go`)

- `getMusicFolders` returns the libraries the signed-in user may see.
- `musicFolderId` is read as a **list** (`p.Ints("musicFolderId")`), so
  repeating the parameter selects several libraries. Multi-select costs
  nothing extra on the API side.
- Honoured by `search2/3`, `getAlbumList/2`, `getArtists`, `getIndexes`,
  `getRandomSongs`, `getSongsByGenre`, `getStarred/2`.
- **Not** honoured by `getSimilarSongs2` and `getTopSongs` (no such
  parameter in the spec either). Radio and Autoplay cannot be scoped by the
  server.
- An id the user cannot access fails the **whole request** with error 70.
  A stored selection has to be checked against `getMusicFolders` before it
  is sent.
- Songs and albums carry **no library field**. Which library something is
  in has to be learnt separately (see below).
- An album that exists in two libraries is two albums with two ids
  (albums are per library since 0.58), so "album id -> library" is exact.

### Jellyfin

- Music libraries are the user's views with `CollectionType == "music"`.
  For the user's own list that is `/UserViews?userId=`, not
  `/Library/VirtualFolders` (which `_music_libraries()` uses for scanning,
  but which is an admin endpoint).
- `/Items` takes one `ParentId` with `Recursive=true`; `/Artists` takes
  `ParentId` too. Several libraries mean one request per library, merged.

### Plex

- Music sections are `/library/sections` entries with `type == "artist"`.
  A managed/shared user only gets the sections shared with them.
- Every browse call is `/library/sections/{key}/...`, so "all libraries" is
  one request per section, merged.
- Items carry `librarySectionID`, which the bridge can use if it needs it.

## Design

### Principle: one catalogue, a membership map, filtering in the store

Much of Beacon works off the complete catalogue cached in IndexedDB
(`allSongs`, `albums`, `artists` in `stores/library.ts`): Genres, artist
pages (compilations, guest appearances), Rediscover, the Songs view, the
smart playlist editor. Scoping by asking the server again would refetch
20k+ songs on every switch.

Instead:

1. **The catalogue stays one and unscoped**, fetched and cached exactly as
   today.
2. **A membership map** is fetched next to it: for each library,
   `getAlbumList2` (paged, ids only are kept) and `getArtists` with that
   one `musicFolderId`. Cached as its own IndexedDB field (`folders`) with
   the same TTL as the albums, cleared by `invalidateCache()` and refreshed
   by `reloadAfterScan()`. Cheap: albums and artists, never songs.
3. **Browsing reads scoped getters next to the catalogue.** `allSongs`,
   `albums` and `artists` stay the whole catalogue; `visibleSongs`,
   `visibleAlbums` and `visibleArtists` are the same filtered by the
   selection (songs via `albumId`), and every browsing view reads those.
   Renaming the state fields instead would have broken ~140 test writes
   to them, and a reader that is forgotten now shows too much rather than
   failing a lookup. Switching the selection is instant and costs no
   request.
4. **Lookups by id use the full catalogue**: `notePlayed`, song details,
   remote-control lookups, `currentSongInLibrary`, `artistIdByName` for
   links, the artist backdrop in `DetailHeader`. A song from another
   library that is in the queue or a playlist must still resolve.
5. **Unknown membership fails open**: an album id not in the map (scanned
   after the map was fetched) is shown, not hidden, until the next refresh.
   An empty page because of a stale map would look like a bug.

### Where the server parameter is still needed

Only where the server computes the answer and local filtering would cut
it short:

| Call                                                | Used by      |
| --------------------------------------------------- | ------------ |
| `getAlbumList2` frequent / recent / random / newest | Home shelves |
| `getStarred2`                                       | Favorites    |

Search turned out not to need it: Beacon's search runs locally over the
catalogue (`library.search()`), so it reads the scoped getters. The
client's `search3` takes folders anyway, for the party path below.

`SubsonicClient` takes the folder ids (empty = all) as an explicit argument
and appends one `musicFolderId` per id to exactly these calls. Not a blanket "every call",
so a new endpoint does not silently get a parameter it may reject.

### Radio, Autoplay, AudioMuse

`getSimilarSongs2` and AudioMuse (`sonicRadio`, `sonicMix`, moods, themes)
answer from the whole server. Their results are filtered against the
membership map in the renderer, in one helper used by `stores/playback/
radio.ts`, `stores/playback/queue.ts` (Autoplay) and the sonic actions.
Autoplay already over-fetches (`autoplayCandidateCount()`); the filter runs
before the batch slice, so it gets the same headroom.

Strict: Radio and Autoplay only ever play songs from the selection, also
when the seed itself is outside it (a song from a playlist). When the
filter leaves nothing, Song/Artist Radio and the mixes show a toast
("nothing similar in the selected libraries") instead of starting, and
Autoplay moves on to its next seed as it already does for an exhausted one.

### Selector

Shown only when `getMusicFolders` reports more than one library. Choice:
"All libraries" or any subset.

- **Desktop**: at the top of the sidebar, above the navigation, global.
- **Mobile shell**: at the top of the library view.
- **Remote Control** (`connect/static/remote/`): its library is answered by
  the desktop window from the loaded catalogue (`services/remoteControl/
commands.ts`, `routes/remote.py`), so it already sees the scoped view.
  It gets a switcher too: the folder list and the current selection come
  from the window, and a new command sets the selection there - the same
  as switching on the desktop itself, including the account push.

### Persistence

Stored as `libraryFolders: string[]` (empty = all) in the account settings
(`services/connect/accountSettings.ts`, connect's `account_settings.py`
takes a free-form dict already), keyed by server type + URL + user like
every other account setting. On login the stored ids are intersected with
`getMusicFolders`; a library that is gone or no longer shared is dropped
quietly, and an empty intersection means "all".

Read at login/start like every other account setting; other open devices
do not switch live. The Remote Control is the exception only because it
switches the window it controls.

**device-link**: `libraryFolders` (and `partyLibraryFolders`, below) go into
`LINKED_FIELDS` in `core/account_settings.py`, or a paired desktop and
server never exchange them (`server_link.note_settings_changed()` and
`pull_settings()` drop every other key). Folder ids are the media server's
own, so they mean the same on both sides.

### Party mode

Guests get what the host shows, narrowed by the party menu's own choice,
remembered per account (`partyLibraryFolders`); nothing ticked is every
library of the main server the host shows. (Until 2026-12-10 the party's
choice stood on its own and could open libraries the host had switched
off; turned round so the host's selection is the upper bound, which also
lets the app keep libraries that are not shown out of memory, see
`stores/library/residency.ts`.) The window works out the intersection
(`guestLibraryFolders`) and hands connect that, again whenever the host's
selection changes; with nothing left it sends `-` (`NO_LIBRARY`), since an
empty list means every library of the main server.

The guest page is reachable without a login, so this is enforced in
connect, on both of the paths guests are answered by:

- **Cast running** (`core/party_library.py` asks the media server
  directly): `musicFolderId` on `search3`; `get_album` and a wish check
  the album id against the allowed libraries' albums (`getAlbumList2`,
  paged; a wish looks up its song's `albumId` first). That set is held for
  ten minutes rather than the party's lifetime, so an album scanned in
  during the evening becomes wishable, and dropped when the host changes
  the choice. An id outside it answers like an unknown id.
- **No cast** (`routes/party.py` relays to the window): the window answers
  party requests against its catalogue filtered by the party's set - which
  never goes beyond what the window holds - connect passes `folders` with every
  guest query and wish (an empty list for all libraries, so the window
  never falls back to the host's choice), and `commands.ts` filters with
  `albumInFolders()`, which is strict: an album no library claims is not
  let through, unlike the host's own fail-open view.

As built, the choice is part of the party rules (`stores/party.ts`,
`library_folders` in connect's party settings) and synced through the
account as `partyLibraryFolders`.

### Bridges

Both bridges get:

- a `getMusicFolders.view` handler (`{"musicFolders": {"musicFolder":
[{"id", "name"}]}}`),
- `musicFolderId` (repeatable) on `getAlbumList2`, `getArtists`, `search3`,
  `getStarred2`: one upstream request per library, merged. For sorted
  lists with `offset`/`size`, each library is asked for `offset + size` and
  the merged result is sorted and cut, which is correct for the small
  library counts this is about. Random is sampled per library and shuffled.
- No `musicFolderId` = all music libraries. For Plex that is the fix for
  the second section being invisible today; `_music_section()` becomes
  `_music_sections()` and every caller loops. Writes that need one section
  (scan) cover all of them.

A library id the user cannot see fails the call with Subsonic error 70,
as on Navidrome (one `SubsonicError`, shared with the login checks in
`media/login_errors.py`). A search across several libraries on Jellyfin
lists them one after the other rather than mixed by relevance, which keeps
paging exact.

**Still to check live** (built from docs and source, not yet against a
server with two music libraries):

- Jellyfin: checked live 2026-11-30 against a two-library server (12,409
  and 4 albums). Libraries come from `/UserViews`, albums split cleanly,
  `SortName` arrives. `/Artists?parentId=` alone missed 1,282 of 8,663
  artists (those only credited as an album's artist); together with
  `/Artists/AlbumArtists` the per-library lists add up to the unscoped one
  exactly, which is what the bridge now asks. Party enforcement holds on
  both libraries; the first wish with guests limited to the big library
  takes about 5 s (all 12,409 album ids), cached afterwards. Not checked:
  the 10.9 server, grouped views, and `Filters=IsFavorite` on artists (no
  favourite artist on the test account).
- Plex: checked live 2026-11-30 against a two-section server (12,830
  and 4 albums). Sections, artists, Home lists, search, favourites, the
  bulk song load, party enforcement and error 70 all as designed. Found
  there: merging sorted lists by re-sorting the union moved the page
  boundaries wherever Plex's own order differs from the merge key, and
  the unscoped album catalogue lost 146 albums; the sections' lists are
  now zipped in their own order instead (Jellyfin's merge too). Paging
  that merge read every section from the top for every page - 31 s for
  the whole catalogue against 2.7 s for one section - so what each
  section already sent is kept for a minute and only the rest is asked
  for (`media/bridge.py`'s `listing_prefix`): 2.9 s now. Not checked: a
  shared (non-owner) user, scans of several sections.
- Scanning one library from Settings (`startScan` with Navidrome's
  `target=<id>:`, 0.59 on; the bridges read the same parameter): built
  and unit-tested 2026-11-30, not yet run against any of the three
  servers.
- Remind the user to back up the AudioMuse database before these tests.

### Library badge

With "All libraries" selected and more than one library present, the
album detail header shows which library the album is in, read from the
membership map (no extra request). Not on the album cards in the grid.

### Not scoped

- **Playlists** stay whole: they cross libraries on every server, and a
  half-hidden playlist would be more confusing than a complete one.
- **Album and artist detail pages** opened directly (link, queue, history)
  always work.
- **Stats and listening history** (`StatsView`) show what was listened to,
  wherever it came from. Home's shelves (Most played, Rediscover, ...) are
  browsing and _are_ scoped, and so is the Stats page's "Your collection"
  (what the libraries hold, not what was played; its heading names the
  libraries). Decided 2026-11-30 over a filter of its own on the Stats
  page, which would have been a second picker for the same choice.

Scoped like the rest, by reading the store's scoped getters: Favorites,
Genres, the Songs view and the smart playlist editor.

## Steps

0. **Measure** the open bridge points above against the Jellyfin and Plex
   test servers (a second music library/section set up there first).
1. **Renderer core (Navidrome first)**: `getMusicFolders` in the client,
   selection in the library store (sanitised on login, synced via account
   settings, in `LINKED_FIELDS`), membership map + IndexedDB field,
   catalogue rename + scoped getters, `musicFolderId` on the three
   server-side calls, strict Radio/Autoplay/AudioMuse filter with its
   toast.
2. **Selector UI**: sidebar, mobile library view, i18n (en, de, es, fr,
   it), badge in the album header.
3. **Plex bridge**: all music sections (fixes the invisible second
   section), `getMusicFolders`, scoped handlers.
4. **Jellyfin bridge**: `getMusicFolders` via `/UserViews`, scoped
   handlers.
5. **Remote Control**: folder list + set command through the window,
   switcher in `static/remote/`.
6. **Party**: choice in the party menu, enforcement in
   `party_library.py`/`routes/party.py` on both paths, scope passed to
   `commands.ts`.
7. Changelog (crediting the reporter, #108), README feature list,
   styleguide if the selector adds a pattern.

## Tests

- **pytest**: both bridges' `getMusicFolders` (music only, user-visible
  only), each scoped handler with one, several and no ids, the merged
  pagination, Plex with two sections (the regression).
- **pytest, party**: a guest search, album and song request outside the
  allowed libraries is refused on the cast path and on the relayed path;
  `libraryFolders`/`partyLibraryFolders` survive a device-link sync.
- **jsdom**: selection sanitising (removed id, empty intersection), the
  scoped getters including fail-open, id lookups still hitting the full
  catalogue, the strict Radio/Autoplay filter and its empty case,
  `musicFolderId` only on the listed calls, selector hidden with one
  library, party requests in `commands.ts` scoped by the party set and not
  the host's.
- Mutation check per the repo rule, in a worktree, not the live tree.

## Decisions (interview 2026-11-30)

- Selector at the top of the sidebar; mobile at the top of the library
  view; the Remote Control can switch too.
- Multi-select, with "All libraries" as the empty selection.
- Radio/Autoplay strictly within the selection; nothing left means a toast
  (Radio) or the next seed (Autoplay), never a silent fallback to all.
- Selection per account, across devices, synced through device-link; read
  at start, no live switching of other open devices.
- Party guests get their own choice in the party menu (default all),
  independent of the host's selection, enforced in connect.
- Stats/history are not scoped, except "Your collection", which follows
  the selection; Favorites, Genres, Songs and the smart playlist editor
  are scoped.
- Library badge built now, in the album detail header only.
- Jellyfin and Plex in the same round, not later.
