# Own library: AAC transcodes of songs with more than six channels fail

**Status:** open, to be fixed. Found 2026-12-23 comparing the own library with
Navidrome 0.66, which limits AAC to 6 channels for the same reason
([#6676](https://github.com/navidrome/navidrome/pull/6676)). Reproduced with
ffmpeg on the command line, never reported by a user.

## What happens

An app asks for a 7.1 song as AAC. ffmpeg stops before the first byte
(`channelConfiguration > 7 is not supported in ADTS`), so nothing plays. Run
with ffmpeg 9.1 on a 7.1 source: AAC fails, AAC with `-ac 6` works, and so do
MP3, Opus and FLAC without a limit. The image ships 9.0.2, not tried itself.
Stereo and 5.1 are not affected.

## What to do

In `library/internal/transcode/`:

- `Formats["aac"].MaxChannels` from 8 to 6. That covers
  `getTranscodeDecision`, which goes through `target()` and `fit()`.
- The plain `stream` call goes through `Decide()`, which does not know the
  file's channels and calls `fit(kbps, 0, 0)`, so no limit ever applies there.
  `Request` needs the channels, and `Decision.Channels` is to be set only
  where the file has more than the format takes.
- A test that transcodes a real 7.1 file to AAC on both ways, and one that a
  stereo file gets no `-ac`.

FLAC with more than 8 channels (7.1.4) is the other half of Navidrome's
change: our limit of 8 is right, but the plain `stream` call misses it too, so
the same fix covers it.
