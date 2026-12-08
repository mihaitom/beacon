---
group: connecting
order: 2
---

# Several media servers

The server you sign in to is your main server. Under **Settings**, below your
account, **Add server** adds further ones: Navidrome or another Subsonic
server, Jellyfin and Plex, in any mix. Their music then shows up next to your
own, in browsing, search, Home and the queue, and plays on the same speakers.

Added servers belong to your account. They are there on all your devices, and
nobody else who uses this Beacon sees them.

## Choosing what is shown

The library picker at the top of the sidebar (on the phone, of the Library)
lists every server. Untick one to hide its music without removing the server.

An artist who is on two servers appears once for each of them.

## What stays with one server

- **Playlists.** A playlist lives on one server and can only hold songs from
  there. For other songs it is greyed out, with the reason. The queue can mix
  songs from all servers, but a mixed queue cannot be saved as a playlist or to
  the server.
- **Favourites, ratings and play counts** go to the server the song is on.
  Songs from Jellyfin have no stars, because Jellyfin has no ratings.
- **Song Radio and Autoplay** continue with music from the server of the song
  they started from.
- **Radio stations and smart playlist rules** come from the main server only.
- **Administrator rights** on an added server let you scan its libraries, and
  nothing else in Beacon.

## When a server is away

Its music stays listed and Settings says that the server is not reachable.
Songs from it are skipped until it is back. If it no longer accepts the login,
Settings offers to sign in again.

Without the main server you cannot sign in to Beacon, even if the others are
running.

## Where the logins are kept

So that your other devices need no second login, Beacon keeps the login of each
added server in its data directory. It does not keep your password there: for
Jellyfin and Plex it is a token, for Navidrome a value derived from the
password. Either is enough to use your account on that server, so anybody who
can read the data directory of this Beacon could do that.

What you enter under Advanced for a login page in front of the server (an app
password, a service token, your own headers or a client certificate) is kept
there as you entered it.

If somebody else runs this Beacon, create a separate account without
administrator rights on the server you add, and use that one here. Removing the
server in Settings deletes its login from Beacon.

## Party mode

Guests get the music of your main server. They only get an added server if you
tick it in the party menu.

## For whoever runs this Beacon

With `SERVER_LOCK=true` no servers can be added. To allow certain ones, list
their addresses in `LINKED_SERVER_URLS`, separated by commas.

Without `SERVER_LOCK`, everybody with an account can add any address that
Beacon can reach, including ones inside your network. The login page allows the
same. If you let people in whom you would not let into your network, use
`SERVER_LOCK`.
