---
group: listening
order: 7
---

# What gets converted, and why

Four things decide whether audio is converted before it reaches an ear: what
the source is, where it is going, what the listener asked for under Audio
quality for this app's own player, and - when casting - what that
particular device can decode, or the formats ticked for it. Nobody
can play through every combination by hand, which is how a station arriving
as AAC ended up leaving as MP3 for a listener who had asked for nothing at
all (fixed 2026-09-06, see the tables below).

This is the map. Each row is what the code actually does, read out of it
rather than assumed; the last section lists where the map and the code still
disagree.

## The three deciders

| Path                              | Decided in                                                                             |
| --------------------------------- | -------------------------------------------------------------------------------------- |
| A library track, played here      | `plan()` in `src/renderer/src/services/streamQuality.ts`                               |
| A library track, cast to a device | `resolve_output_format()` in `connect/core/streamer.py`                                |
| A radio station, either way       | `relay_format_for_target()` + `_device_output_args()` in `connect/core/radio_relay.py` |

They answer the same question with different information, and only the
middle one knows what the target device can decode.

## A. A library track, played in this app

Read top to bottom; the first row that matches wins.

| Source                                       | Setting        | Result                      | Told as               |
| -------------------------------------------- | -------------- | --------------------------- | --------------------- |
| a format this browser cannot decode          | Original       | re-wrapped as FLAC          | `browser_unsupported` |
| FLAC, on an iPhone or iPad                   | Original       | re-wrapped as FLAC, in HLS  | `browser_seeking`     |
| anything else                                | Original       | untouched                   | -                     |
| a format this browser cannot decode          | any conversion | converted to the chosen one | `browser_unsupported` |
| lossless (flac, wav, alac, ape, wv, aiff, …) | any conversion | converted to the chosen one | `quality_limit`       |
| bitrate above the chosen number              | any conversion | converted to the chosen one | `quality_limit`       |
| everything else                              | any            | untouched                   | -                     |

Four things worth knowing about this table:

- **Original is the one setting that converts nothing it does not have to.**
  It reaches for FLAC only where the alternative is silence, and FLAC
  changes the container rather than the audio, so what comes out is still
  every bit of the original. Anything else the browser can decode is handed
  over untouched.
- **FLAC is re-wrapped for iPhones and iPads.** Safari plays the file, but
  jumps to the wrong place in it and shows the time it was asked for, so
  lyrics and seek bar run seconds off the sound. In an HLS playlist it lands
  exactly. Safari on a Mac still gets the file itself.
- **"Below the limit" is left alone even when the format differs.** MP3 at
  128 with AAC 192 chosen stays MP3: the setting is a ceiling, not a target,
  and re-encoding one lossy format into another only loses.
- **Above the limit, a lossy source is re-encoded lossily.** That is the one
  place the app knowingly does a second lossy pass, because the point there
  is the bandwidth, not the format.

Whether the browser can decode something is asked of the browser
(`canPlayType`), not looked up in a list — which is why an Ogg file counts
as playable in Chrome and not in Safari.

## B. A library track, cast to a device

| Situation                                                 | Result                            | Told as              |
| --------------------------------------------------------- | --------------------------------- | -------------------- |
| the probe could not say what the source is                | MP3 fallback                      | `probe_failed`       |
| the device does not list the source's codec               | MP3/AAC fallback                  | `codec_not_castable` |
| source past the device's sample rate or bit depth         | resampled FLAC, or fallback       | `device_limit`       |
| a speaker has an equalizer and the source would be copied | FLAC re-encoded as FLAC, else MP3 | `equalizer`          |
| ReplayGain is on and the source would be copied           | re-encoded                        | `replay_gain`        |
| lossless in a container no device takes                   | re-encoded to FLAC                | `lossless_container` |
| nothing recognised it                                     | MP3 fallback                      | `codec_unknown`      |
| none of the above                                         | copied untouched                  | -                    |

What the device plays is what it declares (`PLAYABLE_CODECS` per delivery
class, and for DLNA what the renderer lists in GetProtocolInfo). There is no
quality ceiling for casting: a speaker sits on the same network as Beacon,
and a format it fails on is answered by ticking formats for it.

Formats ticked per speaker (Settings > Casting, `DEVICE_FORMATS` in
`core/state.py`) replace what the device says about itself, MP3 always
among them. Only those are copied; whatever would otherwise land on the
MP3 192 fallback (a codec not ticked, ReplayGain, an equalizer, an unknown
codec) is converted to the best one ticked instead - FLAC, else AAC 256,
else MP3 320 (`conversion_target()`, `convert_to` in
`resolve_output_format()`). FLAC ticked also stands for the endless FLAC of
a mix.

## C. A radio station

A station is relayed rather than transcoded per track, and the relay's own
repertoire is MP3 and AAC only. Opus asks for AAC: a station is already
lossy, and a second lossy pass into Opus gains nothing back.

The relay aims at a format. Cast, that is AAC where the speaker plays it (or
has it ticked), else MP3. Played in this app, it is the format of the
quality setting, and AAC on Original.

| Station arrives as                | Aimed at | Result                      | Told as                  |
| --------------------------------- | -------- | --------------------------- | ------------------------ |
| MP3                               | any      | copied                      | -                        |
| AAC                               | AAC      | copied                      | -                        |
| AAC                               | MP3      | re-encoded to MP3           | `relay_format_limit`     |
| anything else                     | any      | re-encoded to AAC, else MP3 | `relay_format_limit`     |
| above this app's quality limit    | any      | re-encoded down to it       | `quality_limit`          |
| the device refused the raw stream | any      | re-encoded                  | `device_rejected_stream` |

Aiming at AAC without being asked reads oddly until you see that aiming at a
format is what _stops_ a station already in it from being converted - before
this, Original converted an AAC station to MP3. A speaker that turns out to
be silent on AAC gets MP3 by ticking only MP3 for it.

## D. With transitions on (gapless or crossfade)

Songs are mixed into one stream (`core/mix_engine.py`), so nothing is ever
copied: every row is a conversion, told as `transitions`.

| Path        | Setting     | Result                                                                                  |
| ----------- | ----------- | --------------------------------------------------------------------------------------- |
| cast        | automatic   | FLAC where the device class takes an endless FLAC stream, else AAC 256, else MP3 320    |
| cast        | per speaker | FLAC where ticked for that speaker, else AAC 256 where ticked, else MP3 320             |
| this device | Original    | FLAC (the lossless re-wrap target, or its lossy stand-in where the browser has no FLAC) |
| this device | a format    | that format at that bitrate                                                             |

Decided in `resolve_mix_format()` (`core/streamer.py`) for casts and
`mixQuality()` (`services/streamQuality.ts`) locally. A device class
declares `CONTINUOUS_FLAC_OK` only once it has been measured (see
`docs/investigations/casting/endless-stream-on-speakers.md`). So far that is
Sonos and AirPlay - and for AirPlay it is not the device's answer: pyatv
decodes the stream inside connect and the speaker only ever gets ALAC.

## What the listener is shown

The stream-info panel names the reason from the same key the decision
returned — the ten in the tables above, each with a sentence and a
two-word form, in all five languages. A key it has no wording for shows no
row at all rather than a raw identifier.

Radio is the exception worth remembering: `transcoding` is true for a cast
station either way as bookkeeping, so the panel only calls it a conversion
for the three reasons that really are one (`device_rejected_stream`,
`quality_limit`, `relay_format_limit`).

## Where this is still uneven

- **AirPlay gets AAC re-encoded to MP3, and the lossless landing place is
  right there.** The missing `aac` in `AirPlayDelivery.PLAYABLE_CODECS` is
  settled and no listening test can move it: nothing is handed to an AirPlay
  target in the format it arrived in, because RAOP takes PCM and pyatv
  decodes to it with miniaudio, whose whole repertoire is WAV, FLAC, MP3 and
  Vorbis. An AAC source there failed inside pyatv ("failed to init
  decoder"), not on the speaker. What is still open is the format it lands
  on instead: an AAC track a device cannot take falls to the MP3 fallback,
  a second lossy pass, when miniaudio would equally have taken FLAC — free
  of loss from that point on, and over a LAN, where the size hardly counts.

_Written 2026-09-06 while reviewing the transcoding paths end to end;
revisited 2026-09-07, when two of its three open points were closed. Change
the code and this file goes stale; it is a map, not a contract._
