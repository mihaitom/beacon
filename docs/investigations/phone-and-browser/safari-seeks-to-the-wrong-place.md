# Safari seeks to the wrong place in a file and shows the right time

**Status: fixed 2026-12-28 for FLAC on iPhone and iPad**, not yet checked on
the phone with the real implementation. Open: MP3 without a Xing header, raw
AAC, and Safari on a Mac, see the end.

## Symptom

Lyrics ran 1-3 s behind the sound on an iPhone (#121), while the same song was
in sync on a MacBook, and on the same iPhone while casting. It began with
"Play on this device instead", with the lyrics offset at zero. Tapping a line
jumped to a place that was off by a similar amount.

So the lyrics were right and the element's clock was not: on Original the
store shows `audio.currentTime` as it is, and a tapped line only writes it.

## Measurement

A 240 s test file with a voice counting every second, near silence and dense
noise taking turns so that the bitrate varies a lot. Played on an iPhone
(iOS 18.7 in the user agent, Safari 27) from a server answering byte ranges,
with the audio engine's own order of steps. The number heard was compared with
the element's clock.

| Source                         | Position reached by   | Sound against clock |
| ------------------------------ | --------------------- | ------------------- |
| FLAC without a seek table      | playing from 0:00     | right               |
| FLAC without a seek table      | start at 1:40         | more than 8 s off   |
| FLAC with a seek table         | start at 1:40         | more than 8 s off   |
| FLAC with a large cover        | start at 1:40         | more than 8 s off   |
| MP3, constant bitrate          | start at 1:40         | right               |
| MP3, variable, Xing header     | start at 1:40         | right               |
| MP3, variable, no Xing header  | start at 1:40         | more than 8 s off   |
| AAC in ADTS (`.aac`)           | start at 1:40         | more than 8 s off   |
| AAC in M4A                     | start at 1:40         | right               |
| ALAC in M4A                    | start at 1:40         | right               |
| WAV                            | start at 1:40         | right               |
| FLAC in fMP4, HLS playlist     | start at 1:40, 2:45   | right               |
| the same as a growing playlist | playing from 0:00     | right               |

The file exaggerates: the more a song's bitrate varies, the further off a
guess lands. Taking the same share of the bytes as of the time would land
19 s late in it, and in a song with a quiet beginning also after the target,
which is the direction reported. That Safari guesses this way is inferred, not
seen: WebKit's `MediaPlayerPrivateAVFoundationObjC.mm` does not set
`AVURLAssetPreferPreciseDurationAndTimingKey`, and the rest is Apple's.

## Ruled out

- **Different lyrics sheets per device.** Both showed the same source.
- **Network delay, iCloud Private Relay.** A late stream stalls the sound and
  the clock together.
- **Transitions' live HLS playlist** (`core/mix_hls.py`): its shape was right.
- **Adding seek tables to the files.** Safari does not use them.

## The fix

`plan()` in `services/streamQuality.ts` has FLAC on Original re-wrapped as
FLAC and sent as HLS on an iPhone or iPad, which connect already did for
formats Safari cannot decode. The stream info names it (`browser_seeking`).

## Why the test suite did not catch it

Neither suite runs AVFoundation. jsdom has no media loader and the browser
tests run Chromium, which seeks correctly in every one of these files.

## Open

- **MP3 with a variable bitrate and no Xing header, and AAC in ADTS** are as
  far off, and Safari gets their length wrong too (509 s and 586 s for the
  240 s file). Both are rare. Re-wrapping them as FLAC would seek right but
  multiply the data for a lossy file. Better would be connect cutting their
  frames into HLS segments as they are. The MP3 is not told apart by its
  suffix; a length far from the library's gives it away.
- **Safari on a Mac** gets the file itself, so it may be off as well. HLS is
  no way out there: the element runs through Web Audio, and WebKit plays an
  HLS source silently through it
  ([bug 180696](https://bugs.webkit.org/show_bug.cgi?id=180696), not checked
  on a Mac here).
