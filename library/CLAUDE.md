# library/ - working context

Loaded when working in here; the root `CLAUDE.md` holds what applies everywhere.

**`library/` - Beacon's own library** (Go, `docs/plans/own-library.md`)

A Subsonic server over a mounted music folder, in the Docker image only,
started by `start.sh` when music is mounted at `/music` and listening on
127.0.0.1. connect signs in to it like to a Navidrome on the same machine;
it reports `type: "beacon"`. It writes into tags only when an
administrator measures (ReplayGain and BPM) or edits them, never on a
scan.

| Path                            | What it is                                                                                                                                                                   |
| ------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `library/cmd/beacon-library`    | Startup: configuration from the environment, the account, the first scan, the HTTP server                                                                                    |
| `library/internal/tags`         | What a tag means: TagLib's keys turned into the fields stored, LRC lyrics                                                                                                    |
| `library/internal/scanner`      | Walking the folders, recognising moved files (`match.go`), picking covers                                                                                                    |
| `library/internal/store`        | `library.db` and every query; `regroup.go` builds albums and artists and keeps their ids                                                                                     |
| `library/internal/subsonic`     | The API: auth, routes, response shapes (Navidrome's)                                                                                                                         |
| `library/internal/artwork`      | Covers, scaled and cached on disk                                                                                                                                            |
| `library/internal/loudness`     | ReplayGain: BS.1770 loudness and true peak, from ffmpeg's float PCM                                                                                                          |
| `library/internal/tagwrite`     | Writing measured values into the tags: only the tag area, in place with a journal or by copy                                                                                 |
| `library/internal/tagedit`      | Editing any tag and the cover: a checked copy through TagLib, swapped in by `tagwrite`                                                                                       |
| `library/internal/tagging`      | Saving edited tags as one change, and moving files to where the library's pattern puts them (`paths.go`): history and undo for 30 days                                       |
| `library/internal/tagbulk`      | Many albums matched with MusicBrainz and tagged at once: one run, kept over a restart, each album saved through `tagging`                                                    |
| `library/internal/tagrun`       | What `tagbulk` and `sorting` share: waiting for their turn at the files, and what changed since a page asked last                                                            |
| `library/internal/soundcheck`   | Whether every song sounds like what its tags say, by AcoustID through connect: writes into no file, results kept per song                                                    |
| `library/internal/sorting`      | An artist's songs put onto the albums they belong on: looked up and placed by connect (`core/song_sort.py`), one run kept over a restart, each album saved through `tagging` |
| `library/internal/albumparts`   | Which albums are likely parts of one, scattered over folders or tagged as several editions: one set of rules for `tagbulk` and `importing`                                   |
| `library/internal/importing`    | The import folder (`/import`): albums that arrived, their match through connect, and filing them into a library: copied, checked and tagged first, originals removed last    |
| `library/internal/naming`       | A library's path pattern read and filled in, for renaming and for downloads                                                                                                  |
| `library/internal/measure`      | The measuring the admin starts: album by album, written into the files and read back                                                                                         |
| `library/internal/api`          | The service's own API (`/library/v1/`): accounts, smart playlists, admin tools; connect forwards it as `/own-library/*`                                                      |
| `library/internal/tempo`        | BPM: onset envelope, autocorrelation, no value where the tempo is doubtful                                                                                                   |
| `library/internal/datadir`      | Where its files lie: `library/` in the data folder, and moving them in from beside it                                                                                        |
| `library/internal/ondisk`       | A stored path on disk: paths are stored composed (NFC), the disk may hold them decomposed                                                                                    |
| `library/internal/onlinelyrics` | The lyrics Beacon shows beyond a file's own, asked of connect for other apps                                                                                                 |
| `library/internal/fsmove`       | Moving files aside without overwriting any, and taking unfinished moves back at the start: shared by the trash and the duplicates                                            |
| `library/internal/playreport`   | Plays other apps reported, handed to connect's play history (Beacon writes its own there itself)                                                                             |
| `library/internal/scrobbling`   | Plays sent to ListenBrainz or a service with its API (Maloja, ...), kept until taken                                                                                         |
| `library/internal/similar`      | Similar songs, top songs, similar artists and artist pictures from Deezer, ListenBrainz and Fanart.tv (through connect), matched onto the library                            |
| `library/internal/task`         | What a long job says about itself for the list of tasks in the top bar: from memory, as it is asked for every few seconds                                                    |
| `library/internal/smart`        | Smart playlists: Navidrome's rules JSON read and turned into SQL                                                                                                             |
| `library/internal/audiomuse`    | Sonic similarity for other apps through AudioMuse-AI, with the address and key connect lends                                                                                 |
| `library/internal/loginlimit`   | Wrong passwords on `/rest/` counted per address and per account, as connect counts its own sign-in                                                                           |
| `library/internal/compat`       | Layer 4: the library's answers compared with a real Navidrome's in Docker, run only when asked                                                                               |
| `library/internal/logfmt`       | The log in connect's format and colours, one name per part (`lib.scan`, `lib.watch`, ...), into connect's log file too                                                       |

## Commands

```bash
cd library && go test ./...                        # library suite (needs ffmpeg for its test files)
cd library && go test -coverpkg=./... -coverprofile=coverage.out ./... && go tool cover -func=coverage.out | tail -1   # its coverage, as CI reports it
cd library && go vet ./... && gofmt -l .           # library lint and format check
cd library && BEACON_COMPARE_NAVIDROME=1 go test ./internal/compat/   # answers compared with a real Navidrome (Docker), not in CI
```

## Testing

- **go test** (`library/`) - the library, held to the backend's standard.
  Scanner and API tests run against real files ffmpeg writes
  (`internal/testmusic`). Every API route is in the access table of
  `server_test.go`: a new one fails the suite until its answer to an account
  without libraries is written down.
