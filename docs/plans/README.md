# Plans

How the larger features were designed: what they are for, what was decided and
why, and what was turned down. The code is the reference for how something
works today; a plan is not kept in step with it.

Each plan says in its first lines how far it got: planned, built (with the
release it came out in) or rejected. When that changes, change it here too.
What is new and not yet tried live is collected in
[backlog/live-checks.md](../backlog/live-checks.md), what else is still to be
built in the [backlog](../backlog/README.md).

## Not built

- [account-password-in-apps.md](account-password-in-apps.md) - planned: a switch per account that lets the account password open other apps too, not only an app password
- [external-source-live.md](external-source-live.md) - planned: live audio from an external source, which has no end
- [tauri-poc.md](tauri-poc.md) - rejected for the desktop, which stays on Electron, with the measurements; a native Android app is still open

## Built, not released yet

- [tagging.md](tagging.md) - editing tags, renaming files, importing albums, checking tags by sound, sorting an artist's songs
- [tagging-steps.md](tagging-steps.md) - Tools > Tags & files as five steps; its wording is still to be gone through
- [waiting-for-a-turn.md](waiting-for-a-turn.md) - changes to the library wait for a scan or a measuring instead of being refused
- [task-list.md](task-list.md) - an icon in the top bar with a list of the library's long jobs, how far they are and what they wait for; the two jobs of connect are open

## The library and media servers

- [own-library.md](own-library.md) - Beacon's own library, a Subsonic server in Go (2.0.0, beta): ids, accounts, measuring, duplicates, deleting, moving in, compatibility with Navidrome
- [multi-server.md](multi-server.md) - several media servers at once, one main server and others linked to it (2.0.0)
- [multi-library.md](multi-library.md) - several music libraries on one server, and how Navidrome, Jellyfin and Plex differ there (1.15.0)
- [beacon-as-media-server.md](beacon-as-media-server.md) - another Beacon's library as the media server (2.0.0)
- [smart-playlist-builder.md](smart-playlist-builder.md) - creating and editing smart playlists (1.8.0)
- [audiomuse.md](audiomuse.md) - songs by how they sound, from AudioMuse-AI (1.14.0)

## Playback and casting

- [gapless-and-transitions.md](gapless-and-transitions.md) - one mix engine for speakers and this device (1.8.0)
- [beatmix-pop-rock.md](beatmix-pop-rock.md) - DJ mixes for pop, rock and hip hop (1.9.0); the results are in the investigations
- [preview-with-transitions.md](preview-with-transitions.md) - two minutes of an album or playlist (1.8.0)
- [equalizer.md](equalizer.md) - an equalizer per speaker (1.11.0)
- [cast-permissions.md](cast-permissions.md) - who may cast, and why that is a policy and not a security boundary (1.4.0)
- [shared-speaker-claims.md](shared-speaker-claims.md) - speakers shared between a desktop app and its server (1.12.0)

## Party mode

- [party-mode-server-side.md](party-mode-server-side.md) - a party that survives a locked phone (1.6.0)
- [party-listen-along.md](party-listen-along.md) - guests hear the music in their own browser (1.6.0)
- [now-playing-shared-with-party.md](now-playing-shared-with-party.md) - one Now Playing for the app and the guests (1.6.0)

## Accounts, settings and other apps

- [device-link.md](device-link.md) - pairing a desktop app with a server, and the API for apps of one's own (1.12.0)
- [external-source.md](external-source.md) - songs from outside the library, brought in by an app of one's own (1.12.0)
- [login-connection-options.md](login-connection-options.md) - internal address, client certificate and login pages in front of a media server (2.0.0)
- [simpler-admin-settings.md](simpler-admin-settings.md) - fewer kinds of access to understand (2.0.0)
- [data-directory.md](data-directory.md) - what lies where in the data folder, and the migration to it (2.0.0)
- [stats-rebuild.md](stats-rebuild.md) - the listening log and the Stats page (1.12.0)
