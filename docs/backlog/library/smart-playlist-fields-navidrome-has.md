# Smart playlist rules: fields Navidrome knows and the own library refuses

**Status:** open, not urgent. Found 2026-12-14 comparing the own library with
Navidrome 0.65 (`library/internal/smart/fields.go` against Navidrome's
`persistence/criteria_sql.go`). Beacon's own editor offers none of these
fields, so it only matters for rules written elsewhere: another app that
writes Navidrome's rules JSON, or a playlist taken over by the Navidrome
import (phase 7). Such a rule is refused as a whole ("there is no field").
Judged of little use for playlists, but to be done for compatibility, at the
latest before the import goes out.

## The fields

| Field                                                         | What it needs                                                                                                     |
| ------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `albumduration`, `albumsongcount`, `albumsize`                | Nothing new: `album.duration`, `song_count`, `size`                                                               |
| `albumdateadded`, `albumdatemodified`                         | Nothing new: `album.created_at`, `updated_at` (seconds, the timestamp fields take milliseconds)                  |
| `date`, `originaldate`, `releasedate`                         | Nothing new: `song.date`, `original_date`, `release_date` (text, partial dates like "1969" or "1969-09")         |
| `missing`                                                     | Nothing new: `song.missing`. A smart playlist leaves missing songs out today; the field has to change that only when a rule names it |
| `sortartist`, `sortalbumartist`                               | Nothing new: the sort names in `song.artists` / `album_artists` (JSON), as the multi-value fields read them       |
| `mbz_artist_id`, `mbz_album_artist_id`                        | Nothing new: through `song_artist` / `album_artist` to `artist.mbz_artist_id`                                     |
| `daterated`, `albumdaterated`, `artistdaterated`              | When a rating was given: a `rated_at` column in `annotation` (a migration), set by `SetRating`, empty for old ones |
| `codec`                                                       | The codec, which the scanner does not keep (only the suffix); TagLib or ffprobe would have to say it             |
| `catalognumber`, `albumcomment`                               | Two tags the scanner does not read yet (`CATALOGNUMBER`, MusicBrainz' album comment); `tags.ReadVersion` goes up |
| `artistplaycount`, `artistlastplayed`                         | Artists' plays are deliberately not counted (`store/plays.go`). Either count them, or read the sum and the latest of their songs' plays |

## How to check it

Layer 4 (`BEACON_COMPARE_NAVIDROME=1 go test ./internal/compat/`) does not
compare smart playlists yet: Navidrome makes them through its own API, not
Subsonic. A smart playlist per field, made on both servers with the same
rule, and `getPlaylist` compared, would hold them. `TestEachSmartFieldReadsItsOwnColumn`
in `store/smart_test.go` is where each field's meaning gets its case.
