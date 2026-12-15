---
group: listening
order: 7
---

# What the library shows

## Why is an album listed twice?

If you added [several media servers](../guides/several-servers.md) and the album is on two of them, these are the two copies. Beacon merges artists across servers, but not albums and songs: a copy can be a different edition or quality. To see only one, untick the other server in the library picker.

## Why can I not add a song to some playlists?

They are on another media server than the song. A playlist is kept by the server it is on, and that server can only hold its own songs. The queue can mix songs from all your servers.

## Why do plays from an added server not arrive at Last.fm or ListenBrainz?

Beacon reports each play to the server the song is on, and it is that server that passes it on. Set up Last.fm or ListenBrainz on the added server as well. Beacon's own Stats page counts plays from all of them.

## Why is there no "Download to this device"?

Because the media server does not let your account download, and Beacon asks it before offering the menu entry. On Navidrome, downloads have to be switched on; on Jellyfin, "Allow media downloading" in your user's settings; on Plex, an account the server is shared with needs "Allow Downloads", while the owner always may. In [Beacon's own library](../guides/own-library.md#libraries-and-accounts) it is a switch in the account's form. Songs from an external source cannot be downloaded.

Where it is offered, one song comes as its original file and an album, an artist or several songs as a ZIP, never converted.

## What is the difference between "Download to this device" and "Add to library"?

"Download to this device" saves the files on the computer or phone you are using. "Add to library" only appears with [Beacon's own library](../guides/own-library.md#adding-music-from-another-server): it copies music from another media server you added into the library's folder, so it is there for every app afterwards.

## Why does the path column show a path that does not exist on disk?

Because that is what the server sent. Navidrome hands Subsonic clients a synthesised path, in the shape `Artist/Album/01-03 - Title.mp3`, rather than the real one, unless "Report Real Path" is switched on for that player in Navidrome's own settings. Beacon shows the value it was given rather than guessing at a nicer one.

## I removed one of two identical tracks from a playlist and both disappeared

On a Jellyfin 12 server the two copies are indistinguishable: it reports the same id for both entries, so a removal names both. Jellyfin's own web client does exactly the same thing on the same playlist, which is what puts this in the server rather than in Beacon. Reordering such a playlist is unreliable there for the same reason.

It cannot happen anywhere else. Jellyfin 10.9 and Plex will not hold the same song twice in the first place - adding a song a playlist already has answers success and changes nothing - and Navidrome removes exactly the copy that was clicked. Measured against real servers on 2026-09-12; [investigations/media-servers/playlist-duplicate-not-addressable.md](../../investigations/media-servers/playlist-duplicate-not-addressable.md) has the payloads, and the two fixes that were weighed and not taken.

## Why does Beacon ask for my Navidrome password to edit a smart playlist?

Only Navidrome needs it; Beacon's own library edits smart playlists with your normal sign-in. On Navidrome, because Navidrome keeps a smart playlist's rules only in its own API, not in the Subsonic one Beacon uses for everything else, and that API logs in with a password rather than with the token Beacon signed in with. Beacon sends the password it stored at sign-in to its own backend once per session; the backend logs into Navidrome with it, keeps only the session token Navidrome hands back, and uses that token for the playlist endpoints and nothing else. Only when no password is stored (a login taken over from Remote Control, say) or Navidrome no longer accepts it does the editor ask.

## Why are the rules of some smart playlists read-only?

They come from an `.nsp` file in your library. Navidrome reads that file again at the next library scan and would overwrite whatever was changed in Beacon, so the editor shows those rules without letting them be changed. Edit the file instead.

## How do I get my whole listening history onto the Stats page?

A ListenBrainz name set up in Settings brings in the past year by itself. ListenBrainz asks apps not to read a whole history that way and offers an export instead: open the export page on ListenBrainz (the Stats page links to it), request an export, download the ZIP file once it is ready, and upload it with the Import button beside the listening year on the Stats page, which also fetches again by name. Coming from Last.fm? ListenBrainz can import your Last.fm history, and it then comes along in that export.

Whichever comes in last replaces the imported history, except for the plays Beacon recorded itself, which always stay. Fetching the past year again by ListenBrainz name only replaces that year and keeps everything older.

A desktop app connected to a server hands the import on to the server, whose history the Stats page shows, see [Desktop app and Beacon server](../guides/desktop-and-server.md).
