# Keep playing while the media server restarts

**Status:** open, found 2026-12-24. ffmpeg's part is measured with a test
server, the rest follows from the code. Never watched on a real speaker or
behind a real reverse proxy.

The case: one Beacon plays from another Beacon's own library (or any media
server), and that one is updated often. The playing Beacon keeps running, only
its source is gone for a few seconds up to maybe half a minute.

## What happens today

**Casting.** ffmpeg reads the song about 15 s ahead of playback
(`LOOKAHEAD_SECONDS`) and reconnects by itself (`_HTTP_RECONNECT_ARGS`, both
in `connect/core/streamer.py`). Measured with exactly these options, a 45 s
FLAC, and a server that sent only slightly ahead of real time and cut every
connection:

| Source gone for | Connection refused | Answered with 502 (a proxy in front) |
| --------------- | ------------------ | ------------------------------------ |
| 4 s             | plays on           | plays on                             |
| 8 s             | not measured       | cut off                              |
| 12 s            | plays on           | cut off                              |
| 25 s            | cut off            | cut off                              |

- `-reconnect_on_network_error` does not cover an HTTP error. ffmpeg gave up
  on the 502 after about a second. 4 s only passed because ffmpeg still had
  data to read and noticed the outage late.
- Cut off means **exit code 0** with half the audio, so nothing in
  `stream_tracks()` or `_schedule_track_end()` takes it for a failure.
- Measure with a throttled server: on loopback the socket buffers otherwise
  hold most of the song, and the outage never reaches ffmpeg.

**The next song.** `resolve_track()` (`connect/core/queue_advance.py`) asks
three times, one second apart, then playback ends. For a song on a linked
server, `core/server_away.py` asks once, then skips that server's songs.

**The app's own player** (from the code, not tried). A lost connection is
`MEDIA_ERR_NETWORK` and starts the reconnect ladder in
`src/renderer/src/services/audioEngine.ts`. If the retry then gets connect's
502, the element should report `MEDIA_ERR_SRC_NOT_SUPPORTED`, which clears
`reconnectUrl` and calls `onUnplayable`: the song is skipped as broken after
the first retry, and the rest of the ladder never runs.

## What to build

1. **ffmpeg:** add `-reconnect_on_http_error 502,503,504` and raise
   `-reconnect_delay_max` from 5 to 30. Measured with both: 12 s of 502 played
   through with at least 3 s of the lead left; 25 s, refused or 502, left
   about 12 s of silence and then played the song to its end.
   - The comment above `_HTTP_RECONNECT_ARGS` explains the 5, rewrite it.
   - `http_input_args()` is shared with the local transcodes and the mix
     decoder. A server that is really off is then reported later at a song's
     start; decide whether the start keeps the short limit.
   - Check that the bundled ffmpeg knows the option.
2. **The app's player:** while reconnecting, a failed load counts as the
   outage going on and takes the next step of the ladder. A song that fails
   on its first load is still skipped as unplayable.
3. **The next song:** look for longer. `resolve_track()` runs under
   `session.play_lock`, so waiting there blocks pause and stop; wait outside
   the lock or let a user's action end it. Decide how long a linked server
   may be away before its songs are skipped.

## Still open

- What the reverse proxy answers during an update. Traefik may drop the route
  with the container and answer 404, which must not be retried like a 502 in
  general: it is also the answer for a song that is gone.
- How long an update really takes the library away, a migration included.
- What a speaker does with 12 s of silence in the stream: wait, or drop the
  connection.

## Without code

Let the other household use an instance that only gets releases, with a
`/data` of its own.
