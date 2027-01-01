# Jellyfin may count a song as played as soon as it starts

**Status:** open, to be checked on a server first. Found in a review on
2027-01-01 by reading Jellyfin's source (10.9 to 12.4), never seen.

`scrobble` in `connect/media/jellyfin_bridge.py` reports the start of a song as
`POST /Sessions/Playing`. By its source, Jellyfin raises `PlayCount` and sets
`LastPlayedDate` right there, so that a song skipped after two seconds counts
too, whatever Beacon's own threshold says.

**To check:** note a song's play count in Jellyfin, start the song in Beacon,
skip it after a few seconds and look again.

If it counts: send the start as `/Sessions/Playing/Progress`, and both
`/Sessions/Playing` and `/Sessions/Playing/Stopped` at the threshold. Whether
Progress alone shows the song as playing in Jellyfin's dashboard has to be
looked at as well.

The same review expected that signing in on a second device signs out the
first. Tried on 2027-01-01 with two browsers: it does not.
