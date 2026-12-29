---
group: connecting
order: 2
---

# Several media servers

The server you sign in to is your main server. Under **Settings > Library >
More media servers**, **Add server** adds further ones: another Beacon's own library, Navidrome or
another Subsonic server, Jellyfin and Plex, in any mix. Another Beacon takes
your user name and password there, like its login page; it lists the sign-in
under Settings > Connections > Apps and devices, and removing the server
here signs it out there. Their music then shows up next to your
own, in browsing, search, Home and the queue, and plays on the same speakers.

<!-- figure several-servers -->

Added servers belong to your account. They are there on all your devices, and
nobody else who uses this Beacon sees them.

## Choosing what is shown

The library picker at the top of the sidebar (on the phone, of the Library)
lists every server. Untick one to hide its music without removing the server.

If most of a new server's albums are in your library already, Beacon says so
when you add it and offers to leave it switched off.

An artist who is on two servers appears once, with the albums and songs of
both. A heart or a rating goes to both servers. Albums and songs are not
merged: the same album on two servers is listed twice, as two copies. Two
artists who only share a name stay apart if the servers know their MusicBrainz
ids.

## Song Radio, Artist Radio and Autoplay

They mix in music from your other servers: more by the artists that the song's
own server suggests, and by artists ListenBrainz lists as similar. The latter
can be switched off with **Personalized recommendations** under Settings >
Services. Servers you have unticked in the library picker are left out.

With AudioMuse-AI connected, its suggestions stay on the server of the song
they started from. So does Autoplay while Beacon plays on a speaker with no
window open.

## What stays with one server

- **Playlists.** A playlist lives on one server and can only hold songs from
  there. For other songs it is greyed out, with the reason. The queue can mix
  songs from all servers, but a mixed queue cannot be saved as a playlist or to
  the server.
- **Favourites, ratings and play counts** go to the server the song is on.
  Songs from Jellyfin have no stars, because Jellyfin has no ratings. If plays
  should reach Last.fm or ListenBrainz, set that up on each server.
- **Radio stations and smart playlist rules** come from the main server only.
- **Administrator rights** on an added server let you scan its libraries, and
  nothing else in Beacon.

## When a server is away

Its music stays listed, and Settings and the library picker say that the server
is not reachable. When its songs come up in the queue, Beacon names the server
and goes on with the next song from one that answers, on this device and on
speakers. Playback stops only if there is none.

If a server no longer accepts your login, its songs are skipped the same way,
and Settings offers to sign in again.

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

## Into Beacon's own library

If you use [Beacon's own library](own-library.md), an added server can also be
where music comes from:

- **Add to library** in the menu of a song, album or artist copies the files
  into the library, see
  [Adding music from another server](own-library.md#adding-music-from-another-server).
- **Move into the library** in the server's menu under Settings, in the
  browser, brings your favourites, ratings, plays and playlists over, see
  [Moving over](own-library.md#moving-over-from-navidrome-jellyfin-or-plex).

## Party mode

Guests get the music of your main server that you show yourself. They only get
an added server if you tick it in the party menu, and only while you show it:
the party menu can narrow what you show, never widen it.

## For whoever runs this Beacon

With `SERVER_LOCK=true` no servers can be added. To allow certain ones, list
their addresses in `LINKED_SERVER_URLS`, separated by commas.

Without `SERVER_LOCK`, everybody with an account can add any address that
Beacon can reach, including ones inside your network. If you let people in whom
you would not let into your network, use `SERVER_LOCK`.

Adding a server is not signing in at it: at which servers people sign in is a
list of its own, see [Signing in](../faq/signing-in.md).
