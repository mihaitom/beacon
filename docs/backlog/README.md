# Backlog

What is still to be built or decided, one file per item, in one folder per
area - the same layout as [investigations/](../investigations/README.md). A
case that first has to be understood belongs there; this list then only
links to it.

An item is removed when it is done, not ticked off. A finished feature with
a design worth keeping moves to [plans/](../plans/), a case that took real
digging to [investigations/](../investigations/README.md). Name a file after
what is to be done or what is missing (`sign-in-with-openid-connect`), and keep the
status in the file's first lines: when it was found, whether it was ever seen
on a device, what is decided and what is not.

---

## Across areas

- [Not released yet: what is still to be tried live](live-checks.md) - the five steps of Tags & files

## Casting

- [A DLNA renderer that accepts the stream but never fetches it stays silent](casting/dlna-renderer-accepts-but-never-fetches.md) - follows from the code, never seen; needs an AVTransport subscription and a report for tracks
- [Sonos: pause and stop fail once the speaker is pulled into another group](casting/sonos-pause-fails-as-group-member.md) - never seen, probably small; reproduce before fixing
- [One device dropping out of a multi-target cast is never surfaced](../investigations/casting/multi-target-drop-not-surfaced.md) - shelved 2026-08-28, no small fix; the analysis is an investigation

## Playback

- [Keep playing while the media server restarts: what is left](playback/keep-playing-while-the-media-server-restarts.md) - built for casts 2026-12-25; tried on a Sonos 2026-12-30; the app's own player and a real update are open
- [Plays of a cast are counted by a window, not by connect](playback/count-plays-of-a-cast-in-connect.md) - some are missing, some count twice; needs a decision
- [Two devices on one account cannot play different stations](playback/two-devices-on-different-stations.md) - each start stops the other's relay, and both stutter
- [Playlist changes send every song id in the address](playback/playlist-changes-as-a-form-post.md) - fine up to about 2,000 songs; a form POST is the way out
- [Jellyfin may count a song as played as soon as it starts](playback/jellyfin-counts-songs-that-were-skipped.md) - from its source, never seen; check on a server first

## Party

- [A guest removed from the party can join again with the same link](party/removed-guest-can-join-again.md) - a new link on removal that leaves the others in is the proposal; a ban is set aside

## Library

- [Own library: another edition of an album that is there](library/sorting-an-artist-leftovers.md) - when sorting an artist's songs; look at a new run first
- [Smart playlist rules: eight fields Navidrome knows and the own library refuses](library/smart-playlist-fields-navidrome-has.md) - only for rules written by other apps or imported from Navidrome; needs a migration or new tags
- [Own library: downloads from another server through the import folder](library/downloads-through-the-import-folder.md) - wanted for later; tagged before they are in the library, best together with importing clear albums by itself
- [Own library: write lyrics into the file](library/write-lyrics-into-the-file.md) - an idea: put the sheet shown into the song's tags or an `.lrc` beside it
- [The offset in a lyrics file is not applied](library/offset-in-lyrics-files.md) - would shift songs corrected by hand; needs a decision
- [Own library: sign a desktop app in with a code](library/sign-in-with-a-code.md) - Quick Connect as Jellyfin has it, wanted for the version after 2.2.0; an invitation link may come first
- [Own library: sign in with OpenID Connect](library/sign-in-with-openid-connect.md) - wanted, not for the next version; a draft with the open questions, a forward auth's header is set aside
- [Deezer lookups fail or go wrong when an artist was renamed](library/deezer-lookup-with-renamed-artists.md) - seen with one artist only, deliberately not built; ISRC lookup is the smallest step

## Packaging and dependencies

- [Dependency majors: TypeScript 7](packaging/dependency-majors.md) - waits on a stable Vue Language Tools v4
- [Desktop: connect outlives a crashed app, and nobody restarts a crashed connect](packaging/desktop-connect-after-a-crash.md) - has to be tried on all three systems
