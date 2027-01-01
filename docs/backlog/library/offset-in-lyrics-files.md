# The offset in a lyrics file is not applied

**Status:** open, found in a review on 2027-01-01. Needs a decision.

An `.lrc` can carry `[offset:+2000]`, and the own library and Subsonic hand it
on (`offset` in `getLyricsBySongId`). Beacon ignores it, in
`src/renderer/src/services/lyrics/parseLrc.ts` and in `parse_lyrics` in
`connect/lyrics/shared.py`. Such lyrics run off by that much here, and in time
in other apps.

**Why it is not simply switched on:** whoever noticed has corrected the timing
by hand, and that correction was made without the offset. Applying it now would
shift exactly those songs. The library also takes the offset out for other apps
where there is a correction (`asInBeacon` in
`library/internal/subsonic/lyrics.go`), on the grounds that Beacon does not
read it.

## What to decide

- Corrections of a file's lyrics made before the change: fold the offset into
  them once, or leave songs with a correction as they are.
- Server and desktop app are updated apart, and both use the same corrections.
