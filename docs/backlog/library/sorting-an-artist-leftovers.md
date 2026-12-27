# Own library: another edition of an album that is there

**Status:** open, noted 2026-12-26 from a review of a real run. The other
points of that review are built (2026-12-27, see
[plans/tagging.md](../../plans/tagging.md)). Look at a new run first: with
suggestions only for songs on compilations or without an album, few of these
may be left.

A song on a compilation came out on an edition of an album that is there as
another edition (`splits()` in `connect/core/song_sort.py`). MusicBrainz does
not have this recording on the edition that is there, so the other one is
suggested, with "Another edition or version".

Better: compare title and length with the tracks of the edition that is there.

- A track that fits and is free: the song moves there.
- One that fits and is taken: "Already there".
- None that fits: "Another edition of Breathe".

connect knows only the ids and numbers of the tracks that are there, no titles
or lengths, so it has to get that edition's track list from MusicBrainz
(`tag_match.fetch_release`), for these songs only.
