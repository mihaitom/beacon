# Plan: another Beacon as a media server

Status: built 2026-12-16 on `feature/beacon-as-media-server`, covered by the
test suites, not yet tried between two real Beacons.

## What it is for

A Beacon in Docker can only use the library of another Beacon if it pretends
that library is a Navidrome. The desktop app already signs in to another
Beacon's library. A Docker Beacon should do the same, both on the login page
and under More media servers.

To every client, the own library already is a Navidrome: Subsonic under
`/rest/`, Navidrome's response shapes, `type: "beacon"` in every answer. So
this is not a new kind of server. It is the existing Subsonic path, plus the
few places where Beacon's library behaves differently on purpose.

## What differs from a Navidrome

1. **The account password does not open `/rest/`.** The library takes only
   app passwords there, on purpose (`own-library.md`, "Other apps"). The
   login therefore goes through `/library/v1/sign-in`: the account password
   once, in exchange for a sign-in password of its own. That password is
   listed on the other Beacon under "Where you are signed in" and is revoked
   on logout. The desktop app already signs in this way
   (`connect/routes/own_library.py`, `_sign_in`). The backend takes any
   address there already; only the frontend offers it to the desktop app
   alone (`farLibrary` in `ServerLoginView.vue`).
2. **The player-or-server rule.** A Beacon signed in to another Beacon is a
   player of that one, like the desktop app: the account's password, app
   passwords, scrobbling, moving in, the tools and the users stay with the
   other Beacon. Today `ownLibraryBeside` and `administersOwnLibrary` mean
   "own library and not the desktop app" (`!window.api`). They have to mean
   "the session's server is the library beside this connect" instead:
   connect knows both addresses and reports the answer in `/health`.
   Otherwise a Docker Beacon signed in to another Beacon would show the
   other Beacon's tools as its own.

That is all. Browsing, playing, transcoding, the queue and favourites work
as with a Navidrome.

Plays count where the library is, as on a Navidrome. The library also hands
them to the play history of the Beacon beside it, as it does for other apps,
since a Beacon signed in from outside (`loginlimit.FromOutside`) keeps its
own history; only the Beacon beside the library writes its plays there
itself. A paired desktop also sends its plays there, and the history takes
the same play only once (same song within a minute).

## Login page

- The Beacon tile is always there, in Docker too, unless the login is
  locked to one server.
- **With a library beside this Beacon**, the tile offers two choices:
  "This Beacon's library", which needs no address, as today, and "Another
  Beacon", with an address field as in the desktop app. The first choice
  stays preselected, as today.
- **Without one**, the tile signs in to another Beacon, and a line under it
  says how to get a library of its own: mount the music at `/music`, with a
  link to the help.

A library cannot be created from the login page: it starts only when music
is mounted, which is the container's configuration. Once it is mounted, the
first-start setup is offered as it is today: the first account, then the
folders.

## More media servers

A Beacon tile in `LinkServerDialog`, with the same form as for Navidrome. It
signs in the way the login does, via `/library/v1/sign-in`, and keeps the
sign-in password it gets as the credential. Unlinking revokes that password
on the other Beacon.

The stored entry stays `server_type: "subsonic"` with `software: "beacon"`.
Key, identity and the gate stay the same; only the icon and the sign-in
differ. A Beacon linked as a Navidrome with an app password made there keeps
working as it is.

Moving in from another Beacon and "Add to library" read through Subsonic, so
they should work as from a Navidrome. The rules of smart playlists are the
one exception: `core/move_in.py` reads them from Navidrome's own API
(`_navidrome_rules`, with the account password typed into the check). The
library hands out the same rules at `GET /library/v1/playlists/{id}`, in
Navidrome's JSON, to any account signed in with a sign-in password, which a
link made with the Beacon tile holds (`own_library_request`). So for
`software: "beacon"` connect asks there instead, without a password field in
the check. Nothing to build in Go. A Beacon linked as a Navidrome with an app
password gets no rules: `/library/v1/` takes no app passwords (`forApps`),
and its smart playlists come as their songs.

## Not part of it

- Pairing two Beacons the way a desktop app pairs with a server
  (`device-link.md`): their histories, settings and keys stay separate.
- Playlists across servers (`multi-server.md`).

## Work

| Where                                                   | What                                                                              |
| ------------------------------------------------------- | --------------------------------------------------------------------------------- |
| `routes/devices.py` `/health`                           | `session_library_beside`: the session is signed in to the library beside connect  |
| `stores/auth.ts`                                        | `ownLibraryBeside`, `administersOwnLibrary` from it instead of `!window.api`      |
| `ServerLoginView.vue`, `ServerTypeTiles`                | Beacon tile always; beside a library, the choice "this Beacon" / "another Beacon" |
| `core/linked_servers.py`, `routes/linked_servers.py`    | the Beacon sign-in for linking, its password revoked on unlink                    |
| `core/move_in.py`                                       | smart playlist rules from the other Beacon's `/library/v1/playlists/{id}`         |
| `LinkServerDialog.vue`                                  | the Beacon tile                                                                   |
| `docs/help/guides/own-library.md`, `several-servers.md` | signing in to another Beacon from Docker, and linking one                         |

Tests:

- pytest: a library elsewhere, both at login and when linked, including
  the revoke on unlink.
- jsdom: the login choice, and the account settings that are hidden when
  the library is not the one beside connect.
