# Plan: tidying the data directory

Status: planned 2026-12-14, nothing built. Asked for by the user: one
migration that moves what is there into a layout with a folder per account
for what belongs to an account, and fewer, merged files for what belongs to
the installation.

## What is there today

Everything lies side by side in `CONNECT_DATA_DIR` (`/data` in the image,
the app's data folder on the desktop, see `connect/core/paths.py`), each
module naming its own file next to the others. On a running installation
(2026-12-14) that is about 30 entries:

| What                                   | Files                                                                                                   | Belongs to   |
| -------------------------------------- | ------------------------------------------------------------------------------------------------------- | ------------ |
| Settings that follow the person        | `account_settings.json` (account hash -> settings)                                                      | each account |
| Linked servers                         | `linked_servers.json` (`type\|url\|user` -> servers)                                                    | each account |
| Internal address, login page access    | `login_addresses.json`, `login_access.json`                                                             | each account |
| Play history, lyrics offsets, Milkdrop | `play-history/play-history.db` (an `accounts` table), one folder per session beside it                  | each account |
| API keys                               | `lastfm_api_key.txt`, `fanart_api_key.txt`, `*_api_key.shared.txt`, `audiomuse_api_key.shared.txt`     | installation |
| Other settings                         | `log_level.txt`, `cast_permissions.json`, `audiomuse_url.shared.txt`, `radio_stations.json`             | installation |
| Pairings and links                     | `server_link.json`, `airplay_credentials.json`, `hue_lights.json`, `external_sources.json`              | installation |
| Ids of this installation               | `.beacon-instance-id`, `.jellyfin-device-id`, `.plex-client-id`                                         | installation |
| Caches                                 | `fanart_cache.json`, `fanart_images/`, `radio-favicons/`, `radio_station_info_cache.json`, `recommendations_cache.json`, `login_backdrops.json`, `external_items.sqlite`, `radio-history/` | installation |
| Logs                                   | `logs/connect.log`                                                                                      | installation |
| The own library (image only)           | `library.db`, `library-secret.key`, `library-backups/`, `library-cache/`                                | installation |

What is wrong with it: a backup cannot tell settings from caches, so it
either copies hundreds of megabytes of pictures or has to know every name;
an account cannot be removed or looked at without editing four shared
files; the four files per account are each read-modify-written by every
account at once (each has its own lock for that); and secrets
(`*_api_key*.txt`, `login_access.json`, `linked_servers.json`,
`library-secret.key`) are scattered among things that are not.

## The layout

```
data/
  installation.json      settings of the installation (merged, below)
  secrets.json           its keys, mode 0600 (merged, below)
  accounts/
    <account>/
      account.json       who this is: server type, address, user name
      settings.json      account_settings + login address + linked servers
      secrets.json       login page access, linked servers' credentials (0600)
  play-history/          as today (one database for every account)
  pairings/              airplay.json, hue.json, server-link.json
  library/               library.db, secret.key, backups/  (image only)
  cache/                 fanart/, radio-favicons/, recommendations.json,
                         radio-station-info.json, login-backdrops.json,
                         external-items.sqlite, radio-history/, library/
  logs/                  connect.log
```

- **`installation.json`**: what an administrator sets and nothing else
  writes: log level, cast permissions, AudioMuse's address, the radio
  stations, the external sources (without their tokens), and the ids
  (`instance`, `jellyfinDevice`, `plexClient`). One file, one lock, written
  atomically (temporary file and rename, as now). A `"layout": 2` in it is
  how a start knows the migration ran.
- **`secrets.json`** (0600): the API keys, own and shared from a paired
  server, and the external sources' tokens. What a backup must protect is
  then two files and a folder per account, not a list of names.
- **Per account** a folder: `settings.json` holds what the three shared
  files hold for it today, `secrets.json` what is a credential among them.
  An account is read and written alone, so the shared locks go, and
  removing an account is removing its folder.
- **`cache/`** may be deleted at any time and is left out of backups;
  everything outside it is state.
- **Stays as it is:** the play history stays one database. It is queried
  across accounts (the administrator's view of the statistics), and a
  database per account would make that a loop over files. It names its
  accounts the way `account.json` does.

## The migration

One step in connect's startup, before any module reads its file. Today
each module computes its path at import (`_DATA_DIR = data_dir()` at module
level), so the paths move into `core/paths.py` first, which the migration
runs in front of.

- **Recognised** by `installation.json` with `"layout": 2`; without it and
  with any of the old files there, it migrates; with neither (a fresh
  installation) it writes the new layout directly.
- **Order:** copy everything into the new places first, write
  `installation.json` with the layout number last, then delete the old
  files. A start that is interrupted before the last write finds the old
  files still there and starts over; one interrupted after finds the
  layout number and only deletes what is left. Caches are moved by rename
  (same file system), not copied.
- **A copy is kept:** the old state files, caches excluded, go to
  `migration-backup-<date>/` first. An older image started on the new layout
  would find nothing and look like a fresh installation; the copy is how
  to go back by hand, and the release notes say so. It is removed by
  nobody but the user.
- **Accounts** come from the keys in the three shared files. Their keys
  are hashes or `type|url|user`; where only a hash is known
  (`account_settings.json`), the play history's `accounts` table or the
  other two files name it. A hash nobody names becomes a folder of its own
  with an `account.json` saying only that, rather than being dropped.
- **The library** moves its own files: it opens the data directory itself
  (`cmd/beacon-library`) and may start before connect has run, so it moves
  `library.db` (with its `-wal` and `-shm`), the key, the backups and the
  cover cache into `library/` and `cache/library/` on its own start, by
  rename, before opening the database.
- **The desktop app** has the same directory under another name and gets
  the same migration, with no files of the library.
- **Tests:** a data directory as each released version left it
  (fixtures), migrated, read back through every module; an interrupted
  migration at each step, started again; a fresh start; the same start run
  twice.

## Open questions

- **The account folder's name.** Readable (`<user>@<server host>`, made
  safe for a file name, with a number on a collision) or the play
  history's account id. Readable is easier to find one's way around in;
  the id never changes when a server moves to another address.
  Recommendation: readable, since `account.json` inside says exactly which
  account it is, and a server moving is handled as the login addresses
  handle it today.
- **Whether `radio-history/`** (per session, minutes long) is a cache or
  belongs to nothing: it is rebuilt by playing, so `cache/`.
