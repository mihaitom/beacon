# Backlog

What is still to be built or decided, one file per item, in one folder per
area - the same layout as [investigations/](../investigations/README.md). A
case that first has to be understood belongs there; this list then only
links to it.

An item is removed when it is done, not ticked off. A finished feature with
a design worth keeping moves to [plans/](../plans/), a case that took real
digging to [investigations/](../investigations/README.md). Name a file after
what is to be done or what is missing (`stations-per-account`), and keep the
status in the file's first lines: when it was found, whether it was ever seen
on a device, what is decided and what is not.

---

## Across areas

- [Not released yet: what is still to be tried live](live-checks.md) - changes that wait, importing, AcoustID, the five steps

## Casting

- [A DLNA renderer that accepts the stream but never fetches it stays silent](casting/dlna-renderer-accepts-but-never-fetches.md) - follows from the code, never seen; needs an AVTransport subscription and a report for tracks
- [Sonos: pause and stop fail once the speaker is pulled into another group](casting/sonos-pause-fails-as-group-member.md) - never seen, probably small; reproduce before fixing
- [One device dropping out of a multi-target cast is never surfaced](../investigations/casting/multi-target-drop-not-surfaced.md) - shelved 2026-08-28, no small fix; the analysis is an investigation

## Playback

- [Keep playing while the media server restarts: what is left](playback/keep-playing-while-the-media-server-restarts.md) - built for casts 2026-12-25; the app's own next song and a look at a real update are open

## Radio

- [Radio stations are global instead of per account](radio/stations-per-account.md) - the migration is decided (every account branches off the existing list), not built

## Library

- [Own library: AAC transcodes of songs with more than six channels fail](library/aac-transcode-above-six-channels.md) - reproduced with ffmpeg, small fix
- [Own library: sort smart playlists like song lists](library/smart-playlist-sorting-like-song-lists.md) - as Navidrome 0.66: without "The", albums in track order; changes existing playlists' order
- [Smart playlist rules: 21 fields Navidrome knows and the own library refuses](library/smart-playlist-fields-navidrome-has.md) - only for rules written by other apps or imported from Navidrome; half need no new data, the rest a migration or new tags
- [Own library: sign in with OpenID Connect](library/sign-in-with-openid-connect.md) - wanted, not for the next version; a draft with the open questions, a forward auth's header is set aside
- [Deezer lookups fail or go wrong when an artist was renamed](library/deezer-lookup-with-renamed-artists.md) - seen with one artist only, deliberately not built; ISRC lookup is the smallest step

## Apps and home automation

- [Control and the library: what is still to be run on real speakers and Home Assistant](device-link/control-hardware-check.md) - setup, discovery and nginx done; the rest of the check list is in there

## Packaging and dependencies

- [Dependency majors: TypeScript 7](packaging/dependency-majors.md) - waits on a stable Vue Language Tools v4
- [A Windows or Mac build made on Linux ships Linux binaries](packaging/cross-build-ships-host-binaries.md) - exits 0 and reports nothing; the build should refuse
