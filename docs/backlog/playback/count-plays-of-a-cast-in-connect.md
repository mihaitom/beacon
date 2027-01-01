# Plays of a cast are counted by a window, not by connect

**Status:** open, found in a review on 2027-01-01 by reading the code. Needs a
decision: `docs/plans/stats-rebuild.md` makes the window the one place that
counts.

A play is written by `checkScrobbleThreshold()` in
`src/renderer/src/stores/playback/transport.ts`, which sends it to
`POST /play-history` and to the media server. connect writes none when it moves
the queue on by itself (`connect/core/queue_advance.py`).

- **Missing plays:** music started from Home Assistant, or a cast from a phone
  that is locked or closed. Neither Stats nor the media server hear of it.
- **Plays counted twice:** a second device opened in the middle of a song that
  is past the threshold counts it again. connect drops a repeat only within 60
  seconds (`_SAME_PLAY_SECONDS`).

## What could be done

For a cast, connect counts at the threshold, once per song start
(`song_starts`), and the windows leave it alone while they follow one. To
settle before that:

- An older window with a newer server counts as well. connect has to drop what
  it has counted itself, by song start rather than by time.
- The media server's own count comes from the window's `scrobble` call, and
  would have to come from connect too, for each kind of server.
- A paired desktop app casts with its own connect and hands its plays to the
  server (`core/server_link.py`).
