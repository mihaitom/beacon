# Smart playlist rules: fields Navidrome knows and the own library refuses

**Status:** open, not urgent. Found 2026-12-14 comparing the own library with
Navidrome 0.65 (`library/internal/smart/fields.go` against Navidrome's
`persistence/criteria_sql.go`). The 13 fields that needed no new data were
built on 2026-12-29; these eight are left. Beacon's own editor offers none of
them, so it only matters for rules written elsewhere: another app that writes
Navidrome's rules JSON, or a playlist taken over by the Navidrome import. Such
a rule is refused as a whole ("there is no field"). Judged of little use for
playlists, but to be done for compatibility.

## The fields

| Field                                                         | What it needs                                                                                                     |
| ------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `daterated`, `albumdaterated`, `artistdaterated`              | When a rating was given: a `rated_at` column in `annotation` (a migration), set by `SetRating`, empty for old ones |
| `codec`                                                       | The codec, which the scanner does not keep (only the suffix); TagLib or ffprobe would have to say it             |
| `catalognumber`, `albumcomment`                               | Two tags the scanner does not read yet (`CATALOGNUMBER`, MusicBrainz' album comment); `tags.ReadVersion` goes up |
| `artistplaycount`, `artistlastplayed`                         | Artists' plays are deliberately not counted (`store/plays.go`). Either count them, or read the sum and the latest of their songs' plays |

## How to check it

`TestSmartPlaylistsAreNavidromes` in `library/internal/compat/`
(`BEACON_COMPARE_NAVIDROME=1`) runs the same rules on both servers: add the
field there. `TestEachSmartFieldReadsItsOwnColumn` in `store/smart_test.go` is
where each field's meaning gets its case.
