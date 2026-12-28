# Plan: tidying the data directory

Status: built, released in 2.0.0 (2026-12-19) (`core/store.py`,
`core/accounts.py`, `core/data_migration.py` in connect,
`library/internal/datadir` in the library), tried on a copy of a real data
directory.

One migration moves what is there into a layout with a folder per server and
user for what belongs to an account, and fewer, merged files for what belongs
to the installation.

## What there was

Everything lies side by side in `CONNECT_DATA_DIR` (`/data` in the image,
the app's data folder on the desktop, see `connect/core/paths.py`), each
module naming its own file next to the others. On a running installation
(2026-12-14) that is about 30 entries:

| What                                   | Files                                                                                                                                                                                      | Belongs to   |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------ |
| Settings that follow the person        | `account_settings.json` (account hash -> settings)                                                                                                                                         | each account |
| Linked servers                         | `linked_servers.json` (`type\|url\|user` -> servers)                                                                                                                                       | each account |
| Internal address, login page access    | `login_addresses.json`, `login_access.json`                                                                                                                                                | each account |
| Play history, lyrics offsets, Milkdrop | `play-history/play-history.db` (an `accounts` table), one folder per session beside it                                                                                                     | each account |
| API keys                               | `lastfm_api_key.txt`, `fanart_api_key.txt`, `*_api_key.shared.txt`, `audiomuse_api_key.shared.txt`                                                                                         | installation |
| Other settings                         | `log_level.txt`, `cast_permissions.json`, `audiomuse_url.shared.txt`, `radio_stations.json`                                                                                                | installation |
| Pairings and links                     | `server_link.json`, `airplay_credentials.json`, `hue_lights.json`, `external_sources.json`                                                                                                 | installation |
| Ids of this installation               | `.beacon-instance-id`, `.jellyfin-device-id`, `.plex-client-id`                                                                                                                            | installation |
| Caches                                 | `fanart_cache.json`, `fanart_images/`, `radio-favicons/`, `radio_station_info_cache.json`, `recommendations_cache.json`, `login_backdrops.json`, `external_items.sqlite`, `radio-history/` | installation |
| Logs                                   | `logs/connect.log`                                                                                                                                                                         | installation |
| The own library (image only)           | `library.db`, `library-secret.key`, `library-backups/`, `library-cache/`                                                                                                                   | installation |

What is wrong with it: a backup cannot tell settings from caches, so it
either copies hundreds of megabytes of pictures or has to know every name;
an account could not be removed or looked at without editing four shared
files; the four files per account are each read-modify-written by every
account at once (each has its own lock for that); and secrets
(`*_api_key*.txt`, `login_access.json`, `linked_servers.json`,
`library-secret.key`) are scattered among things that are not.

## The layout

Decided 2026-12-15: a folder per server with its users in it. Beacon has no
users of its own, an account is a name on a server, and the casting rules
belong to a server already.

```
data/
  beacon.json            layout number, log level, external sources,
                         AudioMuse's address, this installation's ids, the
                         radio stations every account starts with
  secrets.json           API keys, the external sources' tokens (0600)
  servers/
    subsonic-music.example.com/
      server.json        type, address, casting rules, accounts seen,
                         Plex tokens' owners (hashed)
      users/
        thomas/
          settings.json  the settings that follow the account, its radio
                         stations (Jellyfin and Plex)
          secrets.json   linked servers, internal address, login page
                         access (0600)
    beacon/              accounts of the own library, whatever its port
  play-history/          one database for every account, as before
  radio-history/         as before
  pairings/              airplay.json, hue.json, server-link.json
  external-items.sqlite  songs of external sources
  library/               the own library's (image only): library.db,
                         library-secret.key, backups/, cache/
  beacon-cache/          fanart/, fanart.json, radio-favicons/,
                         radio-station-info.json, recommendations.json,
                         login-backdrops.json,
                         musicbrainz-recordings.sqlite
  logs/                  connect.log
```

- **`beacon-cache/`** may be deleted at any time. Not `cache/`: on the
  desktop the folder is Electron's `userData` too, where Chromium keeps its
  `Cache/`, the same folder to Windows and macOS.
- **Not caches**, though the first plan had them there: `radio-history/`
  (up to 30 days of titles nobody can fetch again) and the external sources'
  songs (a restored queue finds them there).
- **Linked servers** are entries at the account that linked them. Only a
  server somebody signs in to, or with casting rules, has a folder.
- **Folder names** follow from the account alone, readable, with everything a
  file system could confuse written as %XX. No index and no number on a
  collision: an account's logins lie behind the name, so two accounts must
  not be able to share one. For the same reason only A to Z are folded, as
  Navidrome does: "ß" and "ss" are two accounts. The old files had names
  fully casefolded; the migration finds the spelling again in the settings
  and the accounts seen.
- **Radio stations** were one list for every account on Jellyfin and Plex. It
  carries no owner, so it stays in `beacon.json` for good as what every
  account starts with; an account's first change makes its own list
  (`core/radio_stations.py`).
- **A Plex account can have two folders.** Its settings lie under the address
  it signs in at, its linked servers and radio stations under the server's id
  (`plex://<id>`), which stays the same whichever address is used. Anything
  that moves or removes an account has to take both.
- **The play history stays one database.** The administrator's statistics ask
  across accounts, and a device key has to find its account. Removing a user
  means their folder and their rows there.
- **Settings are found like everything else now**, whichever way the address
  and the name are written. Before, `http://` and `https://` were two
  accounts to the settings and one to everything else.

## The migration

In connect's startup, before anything reads a file
(`core/data_migration.py`):

1. Everything is written at its new place, the old files untouched, with
   `"layout": 1` in `beacon.json`.
2. It is read back through the modules that use it, and compared. A
   difference or an error stops connect with a line in the log; the next
   start begins again.
3. `"layout": 2` is set: from here on the new files count.
4. The old files move to `migration-backup-<date>/` (readable by the owner
   only, it holds logins), caches to `beacon-cache/`. Interrupted, the next
   start goes on.

Going back to an older version: copy the backup's contents back into the data
directory. The play history was never moved and needs nothing. Nobody but the
user deletes the backup.

- **Two entries for one account** (the address once with `http`, the name
  once in capitals) are joined; where they differ the one made later counts.
- **Files that were damaged before** stop nothing: they had no effect any
  more, and stay in the backup.

### The own library's files

The library moves them itself (`library/internal/datadir`), before it opens
the database: it may start before connect has run, and neither touches the
other's files. Key and journal first, the database last, so an interrupted
move goes on at the next start. A database already in `library/` is never
replaced, nor does another's journal get next to it. Cover cache and backups
stay where they are, with a warning, if they will not move (a volume of their
own). Its cache is `library/cache/` rather than in `beacon-cache/`, since
`PUID` hands over everything the library owns in one go
(`start-library.sh`). No copy is made: it was never released before this
layout, and has daily backups of its own.

## Still open

- **Plex has two folders.** Its settings are filed under the address the app
  connected to, everything else under the server's id, because that is how
  the app names the account (`SessionState.settings_identity`). As before,
  only visible now.
