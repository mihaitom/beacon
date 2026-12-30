# Keep playing while the media server restarts: what is left

**Status:** built 2026-12-25, tried on a Sonos on 2026-12-30 with Navidrome
stopped for over two minutes: the song played on, the change to the next one
went through and its waveform was there. Not seen yet: a real update.

Built: a cast fetches its next song ahead as a whole file
(`connect/core/song_ahead.py`), ffmpeg waits out a 502, 503 or 504 while a
song is cast, with transitions too (22 s measured, for FLAC, MP3 and AAC), and
the app's own player no longer skips a song because a retry was answered with
an error.

## Not covered, on purpose

- The first song after pressing play is read from the server directly. Its
  lead is 15 s, so a longer outage is heard as silence before it plays on.
- Jumping to a song that is not the next one while the server is away.
- Songs above 300 MB are not fetched ahead.
- A server that is gone right when a cast song starts is reported, or its songs
  skipped on a linked server, after about 11 s instead of 4. Left that way: a
  start during an update works more often.
- Beacon's own library in the same container: it restarts together with
  connect.

## Still open

- **The app's own player.** Without a cast nothing is fetched ahead: a song that
  starts during the outage is skipped as unplayable. With transitions on, the
  next song is open early and does start, but breaks off once what was read of
  it runs out, and the songs after it are skipped (seen 2026-12-30).
- What the reverse proxy answers during an update. Traefik may drop the route
  with the container and answer 404, which is not retried: it is also the
  answer for a song that is gone.
- How long an update really takes the library away, a migration included.
- What a speaker does with a stretch of silence in the stream: wait, or drop
  the connection.
