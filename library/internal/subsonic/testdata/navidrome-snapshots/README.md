# Navidrome's response snapshots

Copied unchanged from [navidrome/navidrome](https://github.com/navidrome/navidrome),
`server/subsonic/responses/.snapshots/`, tag `v0.65.0` (commit `b2debbb`).
Navidrome is licensed under the GNU General Public License v3.0, as Beacon is.

Each file is one of Navidrome's response types marshalled to JSON or XML.
`snapshot_test.go` reads every one into the library's response types and
writes it out again: a field the library lacks, leaves out where Navidrome
sends it, sends where Navidrome leaves it out, or types differently shows
as a difference. Layer 2 of the compatibility checks in
`docs/plans/own-library.md`. To update, copy the folder from the Navidrome
version the suite compares against and note the tag here.
