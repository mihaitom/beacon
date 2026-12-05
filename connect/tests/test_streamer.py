"""Tests for core/streamer.py — source-codec detection and the resulting
ffmpeg command selection (stream-copy vs. lossless re-encode vs. the mp3
192k fallback). See resolve_output_format()'s docstring for the tiers."""

import asyncio
import logging
import shutil
import subprocess
from pathlib import Path
from unittest.mock import AsyncMock, patch

import pytest

from core.equalizer import audio_filter
from core.streamer import (
    _CONTENT_TYPE_FOR_MUXER,
    _DSD_CODECS,
    _DSD_PCM_SAMPLE_RATE,
    _FFMPEG_BASE_CMD,
    _LOSSLESS_REENCODE_CODECS,
    _LOSSY_ENCODERS,
    _READRATE_ARGS,
    FALLBACK_FORMAT,
    LOOKAHEAD_SECONDS,
    REASON_CODEC_NOT_CASTABLE,
    REASON_CODEC_UNKNOWN,
    REASON_DEVICE_LIMIT,
    REASON_LOSSLESS_CONTAINER,
    REASON_PROBE_FAILED,
    REASON_QUALITY_LIMIT,
    REASON_REPLAY_GAIN,
    OutputFormat,
    SourceInfo,
    SourceUnavailableError,
    _probe_source,
    failure_reason,
    lossless_encode_args,
    lossy_encode_args,
    resolve_output_format,
    stream_extension,
    stream_tracks,
    strip_stream_extension,
    transcoded_byte_length,
)


def _info(
    codec: str,
    sample_rate: int | None = None,
    bit_depth: int | None = None,
    bitrate_kbps: int | None = None,
    duration: float | None = None,
    # Every fixture line below says "stereo" — the default matches them so
    # each test states only what it is actually about.
    channels: int | None = 2,
) -> SourceInfo:
    return SourceInfo(
        codec=codec,
        sample_rate=sample_rate,
        bit_depth=bit_depth,
        bitrate_kbps=bitrate_kbps,
        duration=duration,
        channels=channels,
    )


def _fake_probe_proc(stderr: bytes, returncode: int = 1):
    """A fake ffmpeg -i subprocess: `ffmpeg -i <url>` with no output target
    always exits non-zero after printing stream info to stderr — that's the
    expected shape _probe_source() parses, not a failure."""
    proc = AsyncMock()
    proc.communicate = AsyncMock(return_value=(b"", stderr))
    proc.returncode = returncode
    return proc


# ── _probe_source ─────────────────────────────────────────────────────────────


def test_probe_source_parses_flac_stream_line():
    stderr = b"Stream #0:0: Audio: flac, 96000 Hz, stereo, s32 (24 bit)"
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result == _info("flac", sample_rate=96000, bit_depth=24)


def test_probe_source_parses_mp3_stream_line():
    stderr = (
        b"Input #0, mp3, from 'http://nav/stream':\n"
        b"  Duration: 00:04:32.10, start: 0.000000, bitrate: 320 kb/s\n"
        b"    Stream #0:0: Audio: mp3, 44100 Hz, stereo, fltp, 320 kb/s"
    )
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    # mp3's own line has no parenthesized "(N bit)" — bit_depth is simply
    # unknown for it, not guessed at. It does carry its own bitrate though,
    # and the container line above it carries the real length.
    assert result == _info(
        "mp3", sample_rate=44100, bit_depth=None, bitrate_kbps=320, duration=272.10
    )


def test_probe_source_reads_pcm_bit_depth_without_parens():
    stderr = b"Stream #0:0: Audio: pcm_s24le, 48000 Hz, stereo, s24 (24 bit)"
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result == _info("pcm_s24le", sample_rate=48000, bit_depth=24)


def test_probe_source_does_not_read_past_the_audio_streams_own_line():
    # A track with embedded cover art gets a second, video/attached-pic
    # Stream line from ffmpeg — its own (unrelated) numbers must never leak
    # into the audio line's sample_rate/bit_depth.
    stderr = (
        b"Stream #0:0: Audio: flac, 44100 Hz, stereo, s16\n"
        b"Stream #0:1: Video: mjpeg, none, 96000x1 (96 bit), 90k tbr"
    )
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result == _info("flac", sample_rate=44100, bit_depth=None)


def test_probe_source_reads_bitrate_from_the_streams_own_line_not_the_container_summary():
    # Regression guard for the exact mistake docs/investigations/
    # fixed-pacing-used-container-bitrate.md documents: the container
    # summary line's bitrate includes embedded cover art and is *not* the
    # audio's own bitrate. Deliberately different numbers on each line here
    # (397 vs. 320, the real figures from that incident) so reading the
    # wrong one would be caught immediately rather than coincidentally
    # matching.
    stderr = (
        b"Input #0, mp3, from 'http://nav/stream':\n"
        b"  Duration: 00:06:51.00, start: 0.000000, bitrate: 397 kb/s\n"
        b"    Stream #0:0: Audio: mp3, 44100 Hz, stereo, fltp, 320 kb/s"
    )
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result.bitrate_kbps == 320


def test_probe_source_bitrate_is_none_for_a_lossless_codec():
    # FLAC/ALAC/PCM never report a "N kb/s" figure on their own Audio
    # line — nothing here should guess one.
    stderr = b"Stream #0:0: Audio: flac, 96000 Hz, stereo, s32 (24 bit)"
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result.bitrate_kbps is None


def test_probe_source_returns_none_when_no_audio_stream_line():
    stderr = b"Some unrelated ffmpeg banner output, no Stream line at all"
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result is None


def test_probe_source_returns_none_on_subprocess_failure():
    with patch("asyncio.create_subprocess_exec", AsyncMock(side_effect=OSError("boom"))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result is None


def test_probe_source_returns_none_on_timeout():
    proc = AsyncMock()
    proc.communicate = AsyncMock(side_effect=asyncio.TimeoutError)
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=proc)):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result is None


# ── probed duration ──────────────────────────────────────────────────────────
# The music server only ever reports whole seconds (media/base.py's
# Track.duration is an int), so the end of a track is scheduled off this
# instead — see routes/stream.py's _playback_duration().


def test_probe_source_reads_the_real_duration_to_hundredths():
    stderr = (
        b"Input #0, flac, from 'http://nav/stream':\n"
        b"  Duration: 00:03:03.61, start: 0.000000, bitrate: 1005 kb/s\n"
        b"    Stream #0:0: Audio: flac, 44100 Hz, stereo, s16 (16 bit)"
    )
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    # 3:03.61 — the .61 is exactly what a whole-second metadata duration
    # throws away, and what gets cut off the end of the track with it.
    assert result.duration == pytest.approx(183.61)


def test_probe_source_reads_an_hours_long_duration():
    stderr = (
        b"  Duration: 01:02:03.50, start: 0.000000, bitrate: 320 kb/s\n"
        b"    Stream #0:0: Audio: mp3, 44100 Hz, stereo"
    )
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result.duration == pytest.approx(3723.5)


def test_probe_source_reports_no_duration_for_an_endless_stream():
    # A live stream's Duration reads "N/A" — must stay None rather than
    # being parsed as some number.
    stderr = (
        b"  Duration: N/A, start: 0.000000, bitrate: 128 kb/s\n"
        b"    Stream #0:0: Audio: mp3, 44100 Hz, stereo"
    )
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result.duration is None


def test_resolve_output_format_carries_the_probed_duration_on_every_tier():
    """Every tier that got a probe result reports it, the fallback ones
    included: how long the audio is doesn't depend on which encoder ends up
    handling it, and routes/stream.py schedules the end of the track off
    this regardless of tier."""
    for codec, gain in [("flac", 1.0), ("alac", 1.0), ("flac", 0.8), ("wmav2", 1.0)]:
        with patch(
            "core.streamer._probe_source",
            AsyncMock(return_value=_info(codec, duration=183.61)),
        ):
            fmt = asyncio.run(resolve_output_format("http://nav/stream", gain=gain))
        assert fmt.source_duration == pytest.approx(183.61), f"{codec} gain={gain}"


def test_a_format_that_never_probed_reports_no_duration():
    with patch("core.streamer._probe_source", AsyncMock(return_value=None)):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.source_duration is None
    assert FALLBACK_FORMAT.source_duration is None


# ── resolve_output_format tiers ──────────────────────────────────────────────


@pytest.mark.parametrize(
    "codec,expected_muxer,expected_content_type",
    [
        ("flac", "flac", "audio/flac"),
        ("mp3", "mp3", "audio/mpeg"),
        ("aac", "adts", "audio/aac"),
        ("vorbis", "ogg", "audio/ogg"),
    ],
)
def test_resolve_output_format_copy_tier(codec, expected_muxer, expected_content_type):
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info(codec))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", expected_muxer]
    assert fmt.content_type == expected_content_type
    assert "-ar" not in fmt.ffmpeg_args


@pytest.mark.parametrize("codec", ["flac", "mp3", "aac", "vorbis"])
def test_resolve_output_format_replay_gain_rules_out_the_copy_tier(codec):
    """Regression test: `ffmpeg -af volume=X -acodec copy` fails outright
    (confirmed live 2026-08-22 — "Filtering and streamcopy cannot be used
    together") — a ReplayGain-enabled track that would otherwise qualify
    for stream-copy must fall back to a real re-encode instead of silently
    never producing any audio at all."""
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info(codec))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", gain=0.8))
    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == "replay_gain"
    assert "copy" not in fmt.ffmpeg_args


def test_resolve_output_format_replay_gain_does_not_affect_the_lossless_reencode_tier():
    """This tier already decodes+re-encodes to FLAC regardless of gain — a
    volume filter fits into that same pipeline for free, no fallback
    needed."""
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info("alac"))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", gain=0.8))
    assert fmt.ffmpeg_args == ["-acodec", "flac", "-frame_size", "4096", "-f", "flac"]


def test_resolve_output_format_unity_gain_still_uses_the_copy_tier():
    """The default (no ReplayGain, or a mode/track where the multiplier is
    exactly 1.0) must be unaffected — this isn't a blanket regression on
    the copy tier's whole reason to exist."""
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info("mp3"))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", gain=1.0))
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "mp3"]


# Over the set itself rather than a copy of it: a lossless codec added to
# the bundled ffmpeg and forgotten here doesn't fail, it silently casts as
# mp3 (see the set's own comment), so the check has to grow with it.
@pytest.mark.parametrize("codec", sorted(_LOSSLESS_REENCODE_CODECS - _DSD_CODECS))
def test_resolve_output_format_lossless_reencode_tier(codec):
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info(codec))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.ffmpeg_args == ["-acodec", "flac", "-frame_size", "4096", "-f", "flac"]
    assert fmt.content_type == "audio/flac"
    assert "-ar" not in fmt.ffmpeg_args


@pytest.mark.parametrize("codec", sorted(_DSD_CODECS))
def test_dsd_is_cast_as_flac_at_a_rate_something_can_play(codec):
    """ffmpeg hands DSD64 over as 352800 Hz PCM, which no target accepts as
    FLAC — so the lossless tier brings it down to _DSD_PCM_SAMPLE_RATE even
    though no device asked for a limit."""
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info(codec, sample_rate=352800)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.content_type == "audio/flac"
    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-ar") + 1] == str(_DSD_PCM_SAMPLE_RATE)
    assert fmt.target_sample_rate == _DSD_PCM_SAMPLE_RATE


def test_a_device_limit_below_the_dsd_rate_still_wins():
    """The DSD ceiling is a floor under nothing: a target that only decodes
    48kHz gets 48kHz, not 88.2."""
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("dsd_msbf", sample_rate=352800)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", max_sample_rate=48000))
    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-ar") + 1] == "48000"
    assert fmt.target_sample_rate == 48000


def test_a_dsd_source_already_below_the_cap_is_left_alone():
    """Never an upsample, and never a resample that changes nothing — same
    rule every other tier here follows."""
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("dsd_msbf", sample_rate=44100)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert "-ar" not in fmt.ffmpeg_args
    assert fmt.target_sample_rate is None


def test_resolve_output_format_falls_back_when_detection_fails():
    with patch("core.streamer._probe_source", AsyncMock(return_value=None)):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == "probe_failed"
    assert fmt.content_type == "audio/mpeg"
    assert "-ar" in fmt.ffmpeg_args


def test_resolve_output_format_falls_back_for_unrecognized_codec():
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info("wmav2"))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == "codec_unknown"


# Opus is the one codec whose copy tier depends on the target having said it
# plays it — the failure mode is silence rather than an error, so an unknown
# target has to be treated as a no. See _COPY_NEEDS_DECLARED_SUPPORT.
@pytest.mark.parametrize(
    "device_codecs",
    [
        pytest.param(frozenset({"mp3", "aac", "flac", "vorbis"}), id="sonos-dlna"),
        pytest.param(frozenset({"mp3", "flac", "vorbis"}), id="airplay"),
        pytest.param(None, id="no-target-known"),
    ],
)
def test_opus_is_not_copied_to_a_target_that_has_not_declared_it(device_codecs):
    """Regression test: confirmed live (2026-08-19) that a real Sonos speaker
    accepts an opus-in-ogg stream-copy URI and then produces no audio for it
    — Sonos' own published format list has no Opus entry, only Ogg Vorbis.
    Nothing downstream can notice that, so it must not be attempted, and
    "no target known" counts as not declared."""
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info("opus", 48000))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", device_codecs=device_codecs))
    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    # Not "unknown": opus is recognized and decodable, it is kept out of the
    # copy tier for this target on purpose.
    assert fmt.transcode_reason == "codec_not_castable"


def test_opus_is_copied_to_a_target_that_declares_it():
    """A Chromecast decodes Opus, and re-encoding a 128kbps Opus source into
    a 192kbps MP3 would hand it a bigger stream that sounds worse — the exact
    trade the quality ceiling exists to prevent."""
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("opus", sample_rate=48000, bitrate_kbps=128)),
    ):
        fmt = asyncio.run(
            resolve_output_format(
                "http://nav/stream",
                device_codecs=frozenset({"mp3", "aac", "flac", "vorbis", "opus"}),
            )
        )
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "ogg"]
    assert fmt.content_type == "audio/ogg"
    assert fmt.transcode_reason is None


def test_opus_with_replay_gain_still_falls_back_even_where_it_could_be_copied():
    """Copying rules out the volume filter, same as every other copyable
    codec — a Chromecast is no exception."""
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info("opus", 48000))):
        fmt = asyncio.run(
            resolve_output_format(
                "http://nav/stream",
                gain=0.8,
                device_codecs=frozenset({"mp3", "aac", "flac", "vorbis", "opus"}),
            )
        )
    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == "replay_gain"


# ── resolve_output_format device sample-rate/bit-depth limits ───────────────
# Regression tests for a real bug (root-caused 2026-08-22, fixed 2026-08-24 —
# see docs/investigations/casting/copy-tier-ignores-device-limits.md): a 24-bit/96kHz FLAC
# copied straight to a Sonos reported
# ERROR_UNSUPPORTED_FREQ over UPnP eventing and stopped 1.1s in.


def test_resolve_output_format_copies_a_source_within_the_devices_limit():
    # No behavior change for the common case: nothing here should start
    # resampling sources that were already fine.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=16)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=24)
        )
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_resolve_output_format_resamples_a_copy_eligible_codec_over_the_rate_limit():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=96000, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=24)
        )
    assert "copy" not in fmt.ffmpeg_args
    assert fmt.ffmpeg_args == [
        "-acodec",
        "flac",
        "-frame_size",
        "4096",
        "-f",
        "flac",
        "-ar",
        "48000",
    ]
    assert fmt.content_type == "audio/flac"
    # Bit depth (24) is within the limit here — only the rate needs fixing.
    assert "-sample_fmt" not in fmt.ffmpeg_args


def test_resolve_output_format_resamples_over_the_bit_depth_limit_too():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=16)
        )
    assert fmt.ffmpeg_args == [
        "-acodec",
        "flac",
        "-frame_size",
        "4096",
        "-f",
        "flac",
        "-sample_fmt",
        "s16",
    ]


def test_resolve_output_format_never_upsamples_a_source_below_the_limit():
    # A device limit is a ceiling, not a target — a 44.1kHz source must stay
    # exactly that even when a much higher limit is declared.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=16)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=192000, max_bit_depth=32)
        )
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_resolve_output_format_leaves_a_source_alone_when_rate_could_not_be_detected():
    # No sample_rate reading (see _probe_source's own "not guessed" comment)
    # means there is nothing to compare against a limit — must not be
    # treated as "0 Hz, therefore over the limit" or any other guess.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("mp3", sample_rate=None, bit_depth=None)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=44100, max_bit_depth=16)
        )
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "mp3"]


def test_resolve_output_format_no_declared_limit_leaves_a_high_res_source_untouched():
    # max_sample_rate/max_bit_depth default to None — every caller from
    # before this mechanism existed (a delivery whose class never declared
    # a limit, or a purely local/non-cast dispatch) must behave exactly as
    # it always did.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=192000, bit_depth=32)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_resolve_output_format_resamples_the_lossless_reencode_tier_too():
    # ALAC/PCM/APE already go through a real re-encode (never stream-copy),
    # so this is purely about whether the resample args get added to that
    # existing pipeline, not about which tier gets picked.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("alac", sample_rate=96000, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=24)
        )
    assert fmt.ffmpeg_args == [
        "-acodec",
        "flac",
        "-frame_size",
        "4096",
        "-f",
        "flac",
        "-ar",
        "48000",
    ]


def test_resolve_output_format_resample_tier_ignores_replay_gain():
    # Every resample path already decodes+re-encodes (same as the plain
    # lossless-reencode tier) — stream_tracks() fits a volume filter into
    # that pipeline for free, so gain != 1.0 must not additionally fall
    # back to mp3 the way it does for an actual stream-copy.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=96000, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format(
                "http://nav/stream", gain=0.8, max_sample_rate=48000, max_bit_depth=24
            )
        )
    assert fmt.ffmpeg_args == [
        "-acodec",
        "flac",
        "-frame_size",
        "4096",
        "-f",
        "flac",
        "-ar",
        "48000",
    ]


# ── resolve_output_format source info (for the stream-info overlay) ─────────
# core/session.py's build_status_dict() surfaces these on OutputFormat as
# stream_info.source_codec/source_sample_rate/source_bit_depth.


def test_resolve_output_format_copy_tier_carries_source_info():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("mp3", sample_rate=44100, bit_depth=None, bitrate_kbps=320)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.source_codec == "mp3"
    assert fmt.source_sample_rate == 44100
    assert fmt.source_bitrate_kbps == 320


def test_resolve_output_format_resampled_tier_carries_the_sources_own_numbers():
    # The *source's* numbers, not the resampled target's — the whole point
    # is showing "96kHz, resampled to 48kHz", not hiding the resample ever
    # happened.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=96000, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=24)
        )
    assert fmt.source_codec == "flac"
    assert fmt.source_sample_rate == 96000
    assert fmt.source_bit_depth == 24


def test_resolve_output_format_lossless_reencode_tier_carries_source_info():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("alac", sample_rate=44100, bit_depth=16)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.source_codec == "alac"
    assert fmt.source_sample_rate == 44100
    assert fmt.source_bit_depth == 16


def test_resolve_output_format_fallback_has_no_source_info():
    # FALLBACK_FORMAT is the shared default instance — nothing was probed
    # (or the probe result was discarded), so there's nothing accurate to
    # report rather than a guess.
    with patch("core.streamer._probe_source", AsyncMock(return_value=None)):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.source_codec is None
    assert fmt.source_sample_rate is None
    assert fmt.source_bit_depth is None
    assert fmt.source_bitrate_kbps is None


def test_resolve_output_format_replay_gain_fallback_has_no_source_info():
    # This path probes successfully (codec would have qualified for copy)
    # but discards the result in favor of FALLBACK_FORMAT because of gain —
    # see resolve_output_format()'s own docstring. Must not report the
    # probed source's numbers next to a format that isn't actually using them.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("mp3", sample_rate=44100, bit_depth=None)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", gain=0.8))
    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.source_codec is None


# ── transcode reason / target reporting ──────────────────────────────────────
# What the frontend's stream-info section shows next to "Transcoding" — the
# tier alone never said *why* a track isn't being copied, or what it's being
# turned into (see components/connect/StreamInfoSection.vue).


def test_copy_tier_reports_no_reason_at_all():
    # Nothing is being transcoded, so there is nothing to explain.
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info("flac"))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.transcode_reason is None
    assert fmt.target_sample_rate is None
    assert fmt.target_bit_depth is None


def test_device_limit_reports_the_rate_it_is_actually_resampled_to():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=96000, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=24)
        )
    assert fmt.transcode_reason == "device_limit"
    assert fmt.target_sample_rate == 48000
    # Untouched, so deliberately not restated as a "target" of its own.
    assert fmt.target_bit_depth is None


def test_device_limit_reports_the_bit_depth_it_is_actually_reduced_to():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=48000, max_bit_depth=16)
        )
    assert fmt.transcode_reason == "device_limit"
    assert fmt.target_bit_depth == 16
    assert fmt.target_sample_rate is None


# ── resolve_output_format device channel limit ─────────────────────────────
# Regression tests for the second half of the same class of bug (measured
# 2026-09-13 — see docs/investigations/casting/sonos-silent-on-surround-flac.md):
# a 5-channel FLAC handed to a Sonos reported ERROR_UNSUPPORTED_FORMAT and
# never started, at 44.1kHz just as at 96kHz, and on a soundbar with surround
# satellites just the same.


def test_resolve_output_format_downmixes_a_copy_eligible_surround_source():
    # Nothing about the rate or depth is wrong here — the channel count
    # alone has to be enough to rule out the copy tier.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=16, channels=5)),
    ):
        fmt = asyncio.run(
            resolve_output_format(
                "http://nav/stream", max_sample_rate=48000, max_bit_depth=24, max_channels=2
            )
        )
    assert "copy" not in fmt.ffmpeg_args
    assert fmt.ffmpeg_args == [
        "-acodec",
        "flac",
        "-frame_size",
        "4096",
        "-f",
        "flac",
        "-ac",
        "2",
    ]
    assert fmt.transcode_reason == "device_limit"


def test_resolve_output_format_downmixes_and_resamples_together():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=96000, bit_depth=24, channels=6)),
    ):
        fmt = asyncio.run(
            resolve_output_format(
                "http://nav/stream", max_sample_rate=48000, max_bit_depth=24, max_channels=2
            )
        )
    assert fmt.ffmpeg_args[-4:] == ["-ar", "48000", "-ac", "2"]
    assert fmt.target_sample_rate == 48000
    assert fmt.target_channels == 2
    assert fmt.source_channels == 6


def test_resolve_output_format_never_upmixes_a_source_below_the_channel_limit():
    # The cap is a ceiling, not a target: a mono source stays mono rather
    # than being "helpfully" doubled into a stereo one.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=16, channels=1)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", max_channels=2))
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_resolve_output_format_leaves_a_source_alone_when_channels_are_unknown():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=16, channels=None)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", max_channels=2))
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_resolve_output_format_no_declared_channel_limit_leaves_surround_untouched():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("flac", sample_rate=44100, bit_depth=16, channels=6)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_resolve_output_format_downmixes_the_lossless_reencode_tier_too():
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("alac", sample_rate=44100, bit_depth=16, channels=6)),
    ):
        fmt = asyncio.run(resolve_output_format("http://nav/stream", max_channels=2))
    assert fmt.ffmpeg_args[-2:] == ["-ac", "2"]
    assert fmt.transcode_reason == "device_limit"


@pytest.mark.parametrize(
    ("layout", "expected"),
    [
        (b"mono", 1),
        (b"stereo", 2),
        (b"quad", 4),
        (b"5.0", 5),
        (b"5.1", 6),
        (b"5.1(side)", 6),
        (b"7.1", 8),
        (b"6 channels (FL+FR+FC+BL+BR+LFE)", 6),
        (b"something ffmpeg has never printed", None),
    ],
)
def test_probe_source_reads_every_channel_layout_ffmpeg_prints(layout, expected):
    stderr = b"Stream #0:0: Audio: flac, 44100 Hz, " + layout + b", s16"
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result.channels == expected


def test_probe_source_does_not_read_a_channel_count_off_a_bitrate():
    # "320 kb/s" and "44100 Hz" are both ", <number>..." fields on the same
    # line the layout sits in.
    stderr = b"Stream #0:0: Audio: mp3, 44100 Hz, stereo, fltp, 320 kb/s"
    with patch("asyncio.create_subprocess_exec", AsyncMock(return_value=_fake_probe_proc(stderr))):
        result = asyncio.run(_probe_source("http://nav/stream"))
    assert result.channels == 2


@pytest.mark.parametrize("codec", ["alac", "pcm_s16le", "ape"])
def test_lossless_reencode_reports_the_container_as_the_reason(codec):
    with patch("core.streamer._probe_source", AsyncMock(return_value=_info(codec))):
        fmt = asyncio.run(resolve_output_format("http://nav/stream"))
    assert fmt.transcode_reason == "lossless_container"
    assert fmt.target_sample_rate is None


def test_a_resampled_lossless_source_reports_the_device_limit_instead():
    # Both are true at once — the device limit is the more specific (and
    # more actionable) of the two, so it's the one reported.
    with patch(
        "core.streamer._probe_source",
        AsyncMock(return_value=_info("alac", sample_rate=96000, bit_depth=24)),
    ):
        fmt = asyncio.run(
            resolve_output_format("http://nav/stream", max_sample_rate=44100, max_bit_depth=16)
        )
    assert fmt.transcode_reason == "device_limit"
    assert fmt.target_sample_rate == 44100
    assert fmt.target_bit_depth == 16


def test_every_reason_the_frontend_knows_about_is_one_this_module_can_produce():
    """The frontend translates these keys one by one (an unknown one shows
    no reason at all rather than leaking the key — see
    StreamInfoSection.vue's reasonText), so the two lists have to stay in
    step. This is the canonical set."""
    assert {
        REASON_PROBE_FAILED,
        REASON_DEVICE_LIMIT,
        REASON_QUALITY_LIMIT,
        REASON_REPLAY_GAIN,
        REASON_LOSSLESS_CONTAINER,
        REASON_CODEC_NOT_CASTABLE,
        REASON_CODEC_UNKNOWN,
    } == {
        "probe_failed",
        "device_limit",
        "quality_limit",
        "replay_gain",
        "lossless_container",
        "codec_not_castable",
        "codec_unknown",
    }


# ── The listener's quality ceiling ───────────────────────────────────────────
# resolve_output_format()'s max_lossy_format/max_lossy_bitrate_kbps — the
# frontend's cast quality setting. It caps the tiers above rather than
# replacing them, so most of what matters here is what it leaves alone.


def _resolve(info, **kwargs):
    with patch("core.streamer._probe_source", AsyncMock(return_value=info)):
        return asyncio.run(resolve_output_format("http://nav/stream", **kwargs))


def test_quality_ceiling_downmixes_surround_too():
    """The one place a device limit reaches into a *lossy* encode. aac and
    opus both encode surround happily, so without this a 5.1 source reaches
    the same silent speaker by a different route — mp3 only ever looked
    fine because libmp3lame has no surround mode to fall into."""
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16, channels=6, duration=180.0),
        max_sample_rate=48000,
        max_channels=2,
        max_lossy_format="aac",
        max_lossy_bitrate_kbps=256,
    )
    assert "-ac" in fmt.ffmpeg_args
    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-ac") + 1] == "2"
    assert fmt.target_channels == 2


def test_quality_ceiling_leaves_a_stereo_source_at_its_own_channel_count():
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16, channels=2, duration=180.0),
        max_channels=2,
        max_lossy_format="aac",
        max_lossy_bitrate_kbps=256,
    )
    assert "-ac" not in fmt.ffmpeg_args
    assert fmt.target_channels is None


def test_quality_ceiling_re_encodes_a_lossless_source():
    """A FLAC is above every lossy ceiling there is, whatever number it
    names — that's the whole reason someone sets one."""
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16, duration=180.0),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=192,
    )

    assert fmt.ffmpeg_args == [
        "-acodec",
        "libmp3lame",
        "-b:a",
        "192k",
        "-ar",
        "44100",
        "-f",
        "mp3",
    ]
    assert fmt.content_type == "audio/mpeg"
    assert fmt.transcode_reason == REASON_QUALITY_LIMIT
    # The source's own numbers still travel to the stream-info overlay.
    assert fmt.source_codec == "flac"
    assert fmt.source_duration == 180.0


def test_quality_ceiling_leaves_a_lossy_source_under_it_copied():
    """The point of a ceiling is to stop streams *bigger* than it. A
    192kbps mp3 under a 320kbps ceiling already qualifies, and re-encoding
    it would throw away quality for no reduction at all."""
    fmt = _resolve(
        _info("mp3", sample_rate=44100, bitrate_kbps=192),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=320,
    )

    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "mp3"]
    assert fmt.transcode_reason is None


def test_quality_ceiling_re_encodes_a_lossy_source_above_it():
    fmt = _resolve(
        _info("mp3", sample_rate=44100, bitrate_kbps=320),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=128,
    )

    assert "-b:a" in fmt.ffmpeg_args
    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-b:a") + 1] == "128k"
    assert fmt.transcode_reason == REASON_QUALITY_LIMIT


def test_quality_ceiling_leaves_a_lossy_source_of_unknown_bitrate_alone():
    """ffmpeg reports no bitrate for some sources (see SourceInfo). Acting
    on a number we don't have would re-encode an already-small file for
    nothing — the same rule the rest of this module follows."""
    fmt = _resolve(
        _info("mp3", sample_rate=44100, bitrate_kbps=None),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=96,
    )

    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "mp3"]


@pytest.mark.parametrize(
    "kwargs",
    [
        {},
        {"max_lossy_format": "mp3"},
        {"max_lossy_bitrate_kbps": 192},
    ],
)
def test_no_ceiling_means_exactly_the_old_behaviour(kwargs):
    """Both halves are needed for either to count — a half-set ceiling is a
    caller bug, and guessing the missing half would silently downgrade
    somebody's audio."""
    fmt = _resolve(_info("flac", sample_rate=44100, bit_depth=16), **kwargs)

    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]


def test_unknown_ceiling_format_is_ignored_rather_than_obeyed(caplog):
    """A format this build has no encoder for can't be honoured. Falling
    back to the untouched source is the safe reading; guessing a different
    encoder is not."""
    with caplog.at_level(logging.WARNING, logger="connect.streamer"):
        fmt = _resolve(
            _info("flac", sample_rate=44100, bit_depth=16),
            max_lossy_format="wma",
            max_lossy_bitrate_kbps=192,
        )

    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "flac"]
    assert any("wma" in r.message for r in caplog.records)


def test_device_limit_still_caps_the_rate_the_ceiling_encodes_at():
    """The device's own ceiling is what it can decode at all — a rate it
    rejects produces silence, so it wins over the listener's preference
    rather than being averaged with it."""
    fmt = _resolve(
        _info("flac", sample_rate=96000, bit_depth=24),
        max_sample_rate=44100,
        max_bit_depth=16,
        max_lossy_format="aac",
        max_lossy_bitrate_kbps=256,
    )

    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-ar") + 1] == "44100"
    assert fmt.target_sample_rate == 44100
    # -sample_fmt belongs to the FLAC tiers; libmp3lame/aac reject it and
    # pick their own sample format anyway.
    assert "-sample_fmt" not in fmt.ffmpeg_args


def test_ceiling_keeps_a_48khz_source_at_48khz():
    """Resampling that isn't required is quality thrown away for nothing —
    same rule _resample_plan() already follows for the FLAC tiers."""
    fmt = _resolve(
        _info("flac", sample_rate=48000, bit_depth=24),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=320,
    )

    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-ar") + 1] == "48000"


def test_the_ceiling_reports_the_bitrate_it_encoded_at():
    """The stream-info panel used to hardcode "192 kb/s" against the mp3
    content type, which was right while the fallback was the only way to
    reach mp3. A ceiling can now land on that same content type at 320 or
    96, so the number has to travel with the format."""
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=320,
    )

    assert fmt.target_bitrate_kbps == 320


def test_the_fallback_tier_reports_its_own_fixed_bitrate():
    fmt = _resolve(_info("opus", sample_rate=48000))

    assert fmt.content_type == "audio/mpeg"
    assert fmt.target_bitrate_kbps == 192


def test_a_copied_track_reports_no_target_bitrate():
    """Nothing was chosen — the output is the source's own bytes, and the
    source line already says what those are."""
    fmt = _resolve(_info("flac", sample_rate=44100, bit_depth=16))

    assert fmt.target_bitrate_kbps is None


# ── lossy_encode_args() / transcoded_byte_length() ───────────────────────────
# Shared with routes/local_stream.py, where the byte arithmetic below is what
# makes seeking work in a browser.


@pytest.mark.parametrize(
    "fmt,codec,muxer,content_type",
    [
        ("mp3", "libmp3lame", "mp3", "audio/mpeg"),
        ("aac", "aac", "adts", "audio/aac"),
        ("opus", "libopus", "ogg", "audio/ogg"),
    ],
)
def test_lossy_encode_args_per_format(fmt, codec, muxer, content_type):
    args, ct = lossy_encode_args(fmt, 192, source_rate=44100)

    assert args[:4] == ["-acodec", codec, "-b:a", "192k"]
    assert args[-2:] == ["-f", muxer]
    assert ct == content_type


def test_opus_is_held_to_the_bitrate_it_was_given():
    """Constrained VBR, not plain VBR: the bitrate is a ceiling somebody set
    for their connection, and measured against ffmpeg 9.0.1 an unconstrained
    opus encode answers a 96k ceiling with 110k and a 64k one with 85k (see
    lossy_encode_args()). Not CBR either, which pads every packet to the
    same size whatever is in it and spends the difference on nothing."""
    args, _ = lossy_encode_args("opus", 128, source_rate=44100)

    assert args[args.index("-vbr") + 1] == "constrained"


def test_opus_always_encodes_at_48khz():
    """ffmpeg's opus encoder has no other rate. Picking the nearest lower
    allowed value instead would land a 44.1kHz source on 24kHz."""
    args, _ = lossy_encode_args("opus", 128, source_rate=44100)

    assert args[args.index("-ar") + 1] == "48000"


def test_lossy_encode_falls_back_to_44100_when_the_source_rate_is_unknown():
    args, _ = lossy_encode_args("mp3", 192, source_rate=None)

    assert args[args.index("-ar") + 1] == "44100"


def test_lossy_encode_resamples_a_rate_the_encoder_cannot_take():
    """MP3 has no 96kHz mode at all — handing one to libmp3lame fails
    outright rather than being quietly accepted."""
    args, _ = lossy_encode_args("mp3", 320, source_rate=96000)

    assert args[args.index("-ar") + 1] == "48000"


def test_transcoded_byte_length_matches_the_bitrate_it_was_encoded_at():
    # 192 kbps = 24000 bytes/s; 180s of it is 4,320,000 bytes.
    assert transcoded_byte_length(192, 180.0) == 4_320_000


def test_transcoded_byte_length_rounds_up():
    """Never short: a length below what ffmpeg actually produces truncates
    the end of the track in the browser."""
    assert transcoded_byte_length(192, 180.5) == 4_332_000


# ── stream_tracks() command building ─────────────────────────────────────────


class _FakeStderr:
    """ffmpeg's stderr pipe, read line by line the way stream_tracks() does."""

    def __init__(self, data: bytes):
        self._lines = data.splitlines(keepends=True)

    async def readline(self) -> bytes:
        return self._lines.pop(0) if self._lines else b""


class _FakeProc:
    """Fake ffmpeg subprocess for stream_tracks() — yields no audio bytes,
    just lets the command that would have been run be inspected."""

    def __init__(self):
        self.returncode = 0
        self.stdout = AsyncMock()
        self.stdout.read = AsyncMock(side_effect=[b"", b""])
        self.stderr = _FakeStderr(b"")

    async def wait(self):
        return None


async def _drain(url, output_format):
    captured_cmd = {}

    async def _fake_exec(*cmd, **kwargs):
        captured_cmd["cmd"] = cmd
        return _FakeProc()

    with patch("asyncio.create_subprocess_exec", _fake_exec):
        async for _ in stream_tracks([url], output_format=output_format):
            pass
    return captured_cmd["cmd"]


def test_stream_tracks_copy_tier_omits_forced_resample():
    fmt = OutputFormat(ffmpeg_args=["-acodec", "copy", "-f", "flac"], content_type="audio/flac")
    cmd = asyncio.run(_drain("http://nav/stream", fmt))
    assert "-ar" not in cmd
    assert "-acodec" in cmd and cmd[cmd.index("-acodec") + 1] == "copy"
    assert "-f" in cmd and cmd[cmd.index("-f") + 1] == "flac"


def test_stream_tracks_lossless_reencode_tier_omits_forced_resample():
    fmt = OutputFormat(
        ffmpeg_args=["-acodec", "flac", "-frame_size", "4096", "-f", "flac"],
        content_type="audio/flac",
    )
    cmd = asyncio.run(_drain("http://nav/stream", fmt))
    assert "-ar" not in cmd


def test_stream_tracks_fallback_keeps_forced_resample():
    cmd = asyncio.run(_drain("http://nav/stream", FALLBACK_FORMAT))
    assert "-ar" in cmd and cmd[cmd.index("-ar") + 1] == "44100"
    assert "-acodec" in cmd and cmd[cmd.index("-acodec") + 1] == "libmp3lame"


def test_stream_tracks_defaults_to_fallback_when_no_format_given():
    cmd = asyncio.run(_drain("http://nav/stream", None))
    assert "-ar" in cmd and cmd[cmd.index("-ar") + 1] == "44100"


async def _drain_kwargs(url, **kwargs):
    captured_cmd = {}

    async def _fake_exec(*cmd, **_kwargs):
        captured_cmd["cmd"] = cmd
        return _FakeProc()

    with patch("asyncio.create_subprocess_exec", _fake_exec):
        async for _ in stream_tracks([url], **kwargs):
            pass
    return captured_cmd["cmd"]


def test_stream_tracks_empty_url_list_yields_nothing():
    async def _collect():
        return [chunk async for chunk in stream_tracks([])]

    assert asyncio.run(_collect()) == []


def test_stream_tracks_calls_on_track_start_for_each_track_with_its_index():
    calls = []

    async def _fake_exec(*cmd, **kwargs):
        return _FakeProc()

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(
                ["http://a", "http://b"], on_track_start=lambda i: calls.append(i)
            ):
                pass

    asyncio.run(_run())
    assert calls == [0, 1]


def test_stream_tracks_seeks_the_first_track_when_start_offset_is_set():
    cmd = asyncio.run(_drain_kwargs("http://nav/stream", start_offset=12.5))
    assert cmd[cmd.index("-ss") + 1] == "12.500"
    # Before -i, for fast input-side seeking — see the function's own comment.
    assert cmd.index("-ss") < cmd.index("-i")


def test_stream_tracks_ignores_a_negligible_start_offset():
    cmd = asyncio.run(_drain_kwargs("http://nav/stream", start_offset=0.2))
    assert "-ss" not in cmd


def test_stream_tracks_applies_a_gain_filter_when_not_unity():
    cmd = asyncio.run(_drain_kwargs("http://nav/stream", gain=0.5))
    assert cmd[cmd.index("-af") + 1] == "volume=0.5"
    assert cmd.index("-af") < cmd.index("-vn")


def test_stream_tracks_omits_the_gain_filter_at_unity():
    cmd = asyncio.run(_drain_kwargs("http://nav/stream", gain=1.0))
    assert "-af" not in cmd


def test_stream_tracks_applies_the_speakers_equalizer():
    bands = [{"frequency": 62.0, "gain": -3.0, "q": 1.41}]
    cmd = asyncio.run(_drain_kwargs("http://nav/stream", gain=0.5, equalizer=bands))
    assert cmd[cmd.index("-af") + 1] == audio_filter(0.5, bands)
    assert cmd.index("-af") < cmd.index("-vn")


# ── stream_tracks() process I/O and failure handling ─────────────────────────


class _ConfigurableFakeProc:
    """Like _FakeProc above, but stdout.read()'s sequence, stderr, returncode
    and kill() are all configurable — for exercising the actual byte-yielding
    and failure-handling paths below, not just the command that got built."""

    def __init__(
        self, stdout_chunks=(b"",), stderr: bytes = b"", returncode: int = 0, kill_error=None
    ):
        # None until it exits, like a real Process — stream_tracks() reads
        # this to decide whether a teardown still has anything to kill.
        self.returncode = None
        self._exit_code = returncode
        self.stdout = AsyncMock()
        self.stdout.read = AsyncMock(side_effect=list(stdout_chunks))
        self.stderr = _FakeStderr(stderr)
        self.killed = False
        self._kill_error = kill_error

    def kill(self) -> None:  # real Process.kill() is synchronous, not awaited
        self.killed = True
        if self._kill_error:
            raise self._kill_error

    async def wait(self):
        self.returncode = self._exit_code
        return self.returncode


def test_stream_tracks_yields_the_process_stdout_chunks():
    proc = _ConfigurableFakeProc(stdout_chunks=[b"abc", b"def", b""])

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _collect():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            return [chunk async for chunk in stream_tracks(["http://nav/stream"])]

    assert asyncio.run(_collect()) == [b"abc", b"def"]


def test_stream_tracks_logs_a_warning_on_a_nonzero_ffmpeg_exit(caplog):
    # Some audio first: a failure before any is the case below, which raises.
    proc = _ConfigurableFakeProc(
        stdout_chunks=[b"abc", b""], stderr=b"unsupported codec", returncode=1
    )

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with caplog.at_level(logging.WARNING, logger="connect.streamer"):
        asyncio.run(_run())

    assert "exit 1" in caplog.text
    assert "unsupported codec" in caplog.text


def test_a_source_that_fails_before_any_audio_raises_with_ffmpegs_reason():
    """#37: an https media server whose certificate ffmpeg would not accept.
    Ending quietly here is what made the cast look like a finished track to
    everything above it, with the speaker left holding an empty stream."""
    stderr = (
        b"[tls @ 0x7f54884aa680] error:0A000086:SSL routines::certificate verify failed\n"
        b"[in#0 @ 0x7f54884abc40] Error opening input: I/O error\n"
        b"Error opening input file https://jellyfin.example/Items/1/File.\n"
    )
    proc = _ConfigurableFakeProc(stderr=stderr, returncode=-11)

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["https://jellyfin.example/Items/1/File"]):
                pass

    with pytest.raises(SourceUnavailableError) as raised:
        asyncio.run(_run())
    assert str(raised.value) == "error:0A000086:SSL routines::certificate verify failed"


def test_a_source_that_fails_mid_track_still_ends_as_a_finished_track():
    """What was sent still plays out on the device, so this stays the
    natural end it always was rather than an error over audio that played."""
    proc = _ConfigurableFakeProc(
        stdout_chunks=[b"abc", b""], stderr=b"Connection reset by peer", returncode=1
    )

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _collect():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            return [chunk async for chunk in stream_tracks(["http://nav/stream"])]

    assert asyncio.run(_collect()) == [b"abc"]


def test_failure_reason_prefers_the_failing_line_over_an_earlier_warning():
    stderr = "[mp3 @ 0x1] Estimating duration from bitrate\n[http @ 0x2] HTTP error 403 Forbidden\n"
    assert failure_reason(stderr, 8) == "HTTP error 403 Forbidden"


def test_failure_reason_without_stderr_names_the_exit_code():
    assert failure_reason("", 8) == "ffmpeg exited with code 8"


def test_stream_tracks_logs_stray_stderr_output_at_debug_even_on_success(caplog):
    proc = _ConfigurableFakeProc(stderr=b"a warning ffmpeg printed anyway", returncode=0)

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with caplog.at_level(logging.DEBUG, logger="connect.streamer"):
        asyncio.run(_run())

    assert "a warning ffmpeg printed anyway" in caplog.text


def test_stream_tracks_propagates_and_logs_when_ffmpeg_binary_is_missing(caplog):
    """Propagates (not a silent early return) so stream_with_completion()
    doesn't mistake a missing ffmpeg binary for a normal end-of-stream and
    fire a track-end broadcast — see the function's own comment."""

    async def _fake_exec(*cmd, **kwargs):
        raise FileNotFoundError()

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with (
        caplog.at_level(logging.ERROR, logger="connect.streamer"),
        pytest.raises(FileNotFoundError),
    ):
        asyncio.run(_run())

    assert "ffmpeg not found" in caplog.text


def test_stream_tracks_kills_the_process_and_reraises_on_cancellation():
    proc = _ConfigurableFakeProc(stdout_chunks=[b"chunk", asyncio.CancelledError()])

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with pytest.raises(asyncio.CancelledError):
        asyncio.run(_run())

    assert proc.killed is True


def test_stream_tracks_kills_the_process_when_the_generator_is_closed():
    """The way this generator most often ends in practice, and the one that
    used to leave ffmpeg behind: a client disconnect cancels the *outer*
    generator (routes/stream.py's stream_with_completion) at its own yield,
    while this one sits suspended at `yield chunk`. `async for` doesn't
    close its iterator on the way out, so this one is finalised separately,
    which raises GeneratorExit — a BaseException, invisible to both except
    clauses. Observed live 2026-09-14: an ffmpeg still running 19h after a
    play/pause, blocked writing into a stdout nobody read any more and
    holding 5.8MB unread in its connection to the media server."""
    proc = _ConfigurableFakeProc(stdout_chunks=[b"chunk", b"more", b""])

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            audio = stream_tracks(["http://nav/stream"])
            assert await anext(audio) == b"chunk"
            await audio.aclose()

    asyncio.run(_run())

    assert proc.killed is True


def test_stream_tracks_leaves_a_finished_process_alone():
    """The teardown only has something to do while ffmpeg is still running —
    a track that ended normally has already been waited on, and killing it
    again would mean signalling a pid that is no longer ffmpeg's."""
    proc = _ConfigurableFakeProc(stdout_chunks=[b"chunk", b""])

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    asyncio.run(_run())

    assert proc.killed is False


def test_stream_tracks_swallows_a_kill_error_during_cancellation():
    proc = _ConfigurableFakeProc(
        stdout_chunks=[asyncio.CancelledError()], kill_error=RuntimeError("already dead")
    )

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with pytest.raises(asyncio.CancelledError):  # not the kill() error instead
        asyncio.run(_run())


def test_stream_tracks_kills_the_process_and_reraises_on_an_unexpected_error():
    """Propagates rather than silently ending the generator — a genuine
    ffmpeg failure (crash, decode error) is not a natural end either, same
    reasoning as the missing-binary case above."""
    proc = _ConfigurableFakeProc(stdout_chunks=[RuntimeError("pipe broke")])

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with pytest.raises(RuntimeError):
        asyncio.run(_run())

    assert proc.killed is True


@pytest.mark.parametrize(
    "args,content_type",
    [
        (["-acodec", "copy", "-f", "mp3"], "audio/mpeg"),
        (["-acodec", "flac", "-frame_size", "4096", "-f", "flac"], "audio/flac"),
        (list(FALLBACK_FORMAT.ffmpeg_args), FALLBACK_FORMAT.content_type),
    ],
)
def test_stream_tracks_paces_every_tier_via_ffmpeg_readrate(args, content_type):
    """Regression test (2026-08-22). Pacing used to be a hand-rolled
    throttle in stream_tracks() that estimated produced-audio-seconds from
    a bitrate the probe read off ffmpeg's "Duration: ..., bitrate: N kb/s"
    line. That is the *container* bitrate — embedded cover art included —
    while the bytes being counted are audio-only (-vn strips the attached
    picture), so for a track with a large cover the throttle over-delivered
    by exactly that ratio. Measured live: a ~4MB PNG cover (container
    397 kb/s vs. 320 kb/s of audio) made a 411s track finish in 316s and
    left the device's connection idle for 95s — the condition pacing
    existed to prevent in the first place.

    ffmpeg pacing itself against real input timestamps has no bitrate to
    get wrong, so the assertion is simply that every tier's command
    carries it — including the lossless-reencode tier, which under the old
    scheme opted out of pacing entirely (bitrate_bps=None).
    """
    captured: list[str] = []
    proc = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""])

    async def _fake_exec(*cmd, **kwargs):
        captured.extend(cmd)
        return proc

    async def _run():
        fmt = OutputFormat(ffmpeg_args=args, content_type=content_type)
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"], output_format=fmt):
                pass

    asyncio.run(_run())

    assert captured[captured.index("-readrate") + 1] == "1"
    burst = captured.index("-readrate_initial_burst")
    assert captured[burst + 1] == f"{LOOKAHEAD_SECONDS:.0f}"
    # Without a catch-up rate, "1" is a ceiling with no floor: a lead lost
    # to one stall never comes back for the rest of the track, and the
    # device ends up playing at the live edge. See _READRATE_ARGS.
    assert float(captured[captured.index("-readrate_catchup") + 1]) > 1.0
    # Input options, so they must sit before -i or ffmpeg applies them to
    # the output, where they mean something else entirely.
    assert burst < captured.index("-i")
    assert captured.index("-readrate_catchup") < captured.index("-i")


def test_stream_tracks_keeps_readrate_ahead_of_a_resume_seek():
    """-ss is inserted immediately before -i on a resumed track. It must
    land *after* the readrate options, not between them and their values —
    both are input options and the order of the pair matters."""
    captured = []
    proc = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""])

    async def _fake_exec(*cmd, **kwargs):
        captured.extend(cmd)
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"], start_offset=92.075):
                pass

    asyncio.run(_run())

    assert captured[captured.index("-readrate") + 1] == "1"
    assert captured[captured.index("-readrate_initial_burst") + 1] == "15"
    assert captured.index("-readrate_initial_burst") < captured.index("-ss")
    assert captured.index("-ss") < captured.index("-i")


def test_the_lossless_encode_names_its_own_block_size():
    """Without this, a seek into an ALAC source produced no audio at all:
    the flac encoder takes its block size from the first frame it is handed,
    an ALAC frame after `-ss` is shorter than FLAC allows, and the encoder
    refuses to start ("invalid block size: 8"). That is a cast resuming
    mid-track, and every seek the local player makes."""
    args, content_type = lossless_encode_args()

    assert args[args.index("-frame_size") + 1] == "4096"
    assert content_type == "audio/flac"


def test_the_lossless_encode_keeps_a_device_resample_alongside_it():
    """The block size is this encoder's own business; the resample comes
    from the target device's limits and must survive next to it."""
    args, _ = lossless_encode_args(["-ar", "48000"])

    assert "-frame_size" in args
    assert args[args.index("-ar") + 1] == "48000"


def test_stream_tracks_reconnects_to_an_http_source_rather_than_ending_the_encode():
    """A dropped connection to the media server used to end the track at
    whatever second it happened, which reaches the device as a stream that
    stopped. See _HTTP_RECONNECT_ARGS."""
    captured = []
    proc = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""])

    async def _fake_exec(*cmd, **kwargs):
        captured.extend(cmd)
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    asyncio.run(_run())

    assert captured[captured.index("-reconnect") + 1] == "1"
    assert captured[captured.index("-reconnect_on_network_error") + 1] == "1"
    assert captured[captured.index("-reconnect_delay_max") + 1] == "5"
    assert captured.index("-reconnect") < captured.index("-i")
    assert "-reconnect_streamed" not in captured


def test_stream_tracks_leaves_a_non_http_source_without_them():
    """ffmpeg's reconnect options belong to its http protocol and it
    refuses to start at all when they are passed with any other input —
    "Option reconnect not found.", exit 8. A source that isn't a URL must
    therefore carry none of them, not merely gain nothing from them."""
    captured = []
    proc = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""])

    async def _fake_exec(*cmd, **kwargs):
        captured.extend(cmd)
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["/music/a.flac"]):
                pass

    asyncio.run(_run())

    assert not [arg for arg in captured if arg.startswith("-reconnect")]


def test_stream_tracks_swallows_a_kill_error_after_an_unexpected_error():
    proc = _ConfigurableFakeProc(
        stdout_chunks=[RuntimeError("pipe broke")], kill_error=RuntimeError("already dead")
    )

    async def _fake_exec(*cmd, **kwargs):
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(["http://nav/stream"]):
                pass

    with pytest.raises(RuntimeError, match="pipe broke"):  # not the kill() error instead
        asyncio.run(_run())


class TestBundledFfmpegCoversWhatWeOffer:
    """Beacon builds its own minimal ffmpeg — for the Docker image and, since
    it stopped relying on one being installed, for the desktop app too (see
    build/ffmpeg/README.md). `--disable-everything` means every encoder and
    muxer has to be asked for by name, so that list and the formats Beacon
    offers are two places saying the same thing in two languages, with
    nothing tying them together: `aac` was offered as a cast quality for
    months while the image could not encode it, failing with "Unknown
    encoder 'aac'" at the moment somebody cast — and never on a desktop
    install, which used the system ffmpeg instead. These tests are the tie,
    and there is no system ffmpeg to fall back on now.

    All three lossy formats are covered: opus joined them once the build
    started compiling libopus from source (Alpine ships no static one), which
    is also what let it be offered for local playback at all.
    """

    @staticmethod
    def _configure_line(flag: str) -> set[str]:
        flags = Path(__file__).resolve().parents[2] / "build" / "ffmpeg" / "configure-flags"
        for line in flags.read_text().splitlines():
            stripped = line.strip()
            if stripped.startswith(f"--{flag}="):
                return set(stripped.split("=", 1)[1].split(","))
        raise AssertionError(f"no --{flag}= in build/ffmpeg/configure-flags")

    @pytest.mark.parametrize("fmt", ["mp3", "aac", "opus"])
    def test_the_build_can_encode_every_format_the_app_offers(self, fmt):
        codec, muxer = _LOSSY_ENCODERS[fmt]
        assert codec in self._configure_line("enable-encoder")
        assert muxer in self._configure_line("enable-muxer")

    def test_the_build_has_the_filter_replay_gain_needs(self):
        """`-af volume=<gain>` is how every ReplayGain-adjusted stream is
        produced (core/streamer.py, core/audio_analysis.py). configure
        silently ignores a filter name it doesn't recognise, so leaving it
        out builds fine and fails at playback — which is exactly what the
        image shipped with until this test existed."""
        assert "volume" in self._configure_line("enable-filter")


# ── What the target can actually decode ──────────────────────────────────────
# resolve_output_format()'s device_codecs — BaseDelivery.PLAYABLE_CODECS,
# reduced across every active target (core/state.py's playable_codecs()).
# The failure it exists to prevent is silence: a device that accepts a URI,
# starts, and produces nothing.


def test_a_source_the_target_cannot_decode_is_not_copied_to_it():
    """The bug this parameter was added for: an AAC source was copied
    straight to an AirPlay device, which decodes with miniaudio and has
    never been able to play one."""
    fmt = _resolve(
        _info("aac", sample_rate=44100, bitrate_kbps=256, duration=180.0),
        device_codecs=frozenset({"mp3", "flac", "vorbis"}),
    )

    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == REASON_CODEC_NOT_CASTABLE
    # The probe still ran, so the length is still known.
    assert fmt.source_duration == 180.0


def test_a_source_the_target_can_decode_is_still_copied():
    fmt = _resolve(
        _info("aac", sample_rate=44100, bitrate_kbps=256),
        device_codecs=frozenset({"mp3", "aac", "flac", "vorbis"}),
    )

    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "adts"]
    assert fmt.transcode_reason is None


def test_no_device_codecs_leaves_the_copy_tier_exactly_as_it_was():
    """Nothing known about the target (no delivery active) is not the same
    as a target that plays nothing."""
    fmt = _resolve(_info("aac", sample_rate=44100, bitrate_kbps=256))

    assert fmt.ffmpeg_args == ["-acodec", "copy", "-f", "adts"]


def test_a_ceiling_the_target_cannot_decode_is_encoded_as_the_best_it_can():
    """A listener on Opus casting to a Sonos gets AAC, not silence."""
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16),
        max_lossy_format="opus",
        max_lossy_bitrate_kbps=128,
        device_codecs=frozenset({"mp3", "aac", "flac", "vorbis"}),
    )

    assert fmt.ffmpeg_args[:2] == ["-acodec", "aac"]
    assert fmt.content_type == "audio/aac"
    assert fmt.transcode_reason == REASON_QUALITY_LIMIT


def test_a_ceiling_falls_all_the_way_to_mp3_where_that_is_all_there_is():
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16),
        max_lossy_format="opus",
        max_lossy_bitrate_kbps=128,
        device_codecs=frozenset({"mp3", "flac", "vorbis"}),
    )

    assert fmt.ffmpeg_args[:2] == ["-acodec", "libmp3lame"]
    assert fmt.content_type == "audio/mpeg"


def test_the_fallback_keeps_the_bitrate_the_listener_asked_for():
    """A ceiling is a ceiling: somebody who capped their stream at 96k
    because of their connection must not be handed more than that just
    because the format had to change under them."""
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16),
        max_lossy_format="opus",
        max_lossy_bitrate_kbps=96,
        device_codecs=frozenset({"mp3", "aac", "flac", "vorbis"}),
    )

    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-b:a") + 1] == "96k"
    assert fmt.target_bitrate_kbps == 96


def test_a_ceiling_the_target_can_decode_is_left_alone():
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16),
        max_lossy_format="opus",
        max_lossy_bitrate_kbps=128,
        device_codecs=frozenset({"mp3", "aac", "flac", "vorbis", "opus"}),
    )

    assert fmt.ffmpeg_args[:2] == ["-acodec", "libopus"]
    assert fmt.content_type == "audio/ogg"


def test_a_listener_on_mp3_is_never_upgraded_behind_their_back():
    """Falling back is not the same as choosing: mp3 is what somebody picks
    when they want the format nothing argues with."""
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16),
        max_lossy_format="mp3",
        max_lossy_bitrate_kbps=192,
        device_codecs=frozenset({"mp3", "aac", "flac", "vorbis", "opus"}),
    )

    assert fmt.ffmpeg_args[:2] == ["-acodec", "libmp3lame"]


def test_a_target_that_does_not_play_flac_gets_the_mp3_fallback_instead():
    """The lossless tiers' landing place is FLAC; a device that cannot
    decode it must not be sent one for want of anywhere else to go."""
    fmt = _resolve(
        _info("alac", sample_rate=44100, bit_depth=16, duration=90.0),
        device_codecs=frozenset({"mp3"}),
    )

    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == REASON_CODEC_NOT_CASTABLE


def test_a_resampled_source_on_a_target_without_flac_falls_back_too():
    """A source the device *can* decode but not at that sample rate would
    normally be re-encoded to FLAC on the way down. Where FLAC is not on
    the menu either, mp3 is — and the reason stays the device's limit,
    which is what actually forced the conversion."""
    fmt = _resolve(
        _info("aac", sample_rate=96000, bitrate_kbps=256, duration=90.0),
        max_sample_rate=48000,
        device_codecs=frozenset({"mp3", "aac"}),
    )

    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == REASON_DEVICE_LIMIT


def test_a_lossless_source_a_target_cannot_decode_says_so_rather_than_blaming_the_rate():
    """A device that plays no FLAC at all is refused at the copy check
    above, before the resample question is even asked — the codec is the
    honest reason, not the sample rate."""
    fmt = _resolve(
        _info("flac", sample_rate=96000, bit_depth=24, duration=90.0),
        max_sample_rate=48000,
        max_bit_depth=24,
        device_codecs=frozenset({"mp3"}),
    )

    assert fmt.ffmpeg_args == FALLBACK_FORMAT.ffmpeg_args
    assert fmt.transcode_reason == REASON_CODEC_NOT_CASTABLE


# ── stream URL extensions ─────────────────────────────────────────────────────
# The URL a device is handed ends in the output format's extension, because
# plenty of DLNA renderers read that instead of the Content-Type header.


@pytest.mark.parametrize(
    "content_type,expected",
    [
        ("audio/mpeg", "mp3"),
        ("audio/flac", "flac"),
        ("audio/aac", "aac"),
        ("audio/ogg", "ogg"),
        ("audio/mpeg; charset=binary", "mp3"),
        ("AUDIO/FLAC", "flac"),
    ],
)
def test_stream_extension_covers_every_format_we_serve(content_type, expected):
    assert stream_extension(content_type) == expected


@pytest.mark.parametrize("content_type", [None, "", "audio/wav", "application/octet-stream"])
def test_stream_extension_is_none_for_a_type_we_do_not_serve(content_type):
    """No extension is right where a wrong one would be actively harmful —
    the renderers this exists for act on what they read there."""
    assert stream_extension(content_type) is None


def test_every_content_type_we_can_send_has_an_extension():
    """The two tables are the same set of formats seen from either end; a
    tier added to one and not the other would dispatch without an extension
    and nothing would say so."""
    for content_type in _CONTENT_TYPE_FOR_MUXER.values():
        assert stream_extension(content_type) is not None


def test_strip_stream_extension_removes_only_our_own():
    assert strip_stream_extension("abc123.flac") == "abc123"
    assert strip_stream_extension("abc123.mp3") == "abc123"
    assert strip_stream_extension("abc123") == "abc123"
    # Not one of ours: a session id that happens to contain a dot keeps it,
    # rather than being truncated into a different (nonexistent) session.
    assert strip_stream_extension("abc.123") == "abc.123"
    assert strip_stream_extension("abc123.wav") == "abc123.wav"


# ── where the audio sent ends (#56) ──────────────────────────────────────────
# A device stops where the audio it was sent ends. A VBR MP3 without a Xing
# header is listed at whatever its bitrate suggests, and a seek into one
# lands near the asked-for second, so the end of a track is scheduled off
# ffmpeg's own count of what it wrote.

_PROGRESS_REPORT = (
    b"bitrate= 170.2kbits/s\n"
    b"total_size=7198635\n"
    b"out_time_us=339000000\n"
    b"out_time_ms=339000000\n"
    b"out_time=00:05:39.000000\n"
    b"speed=19.1x\n"
    b"progress=end\n"
)


def _run_reporting_ends(proc, ends=None, **kwargs) -> tuple[list[str], list[tuple[int, float]]]:
    captured: list[str] = []
    ends = [] if ends is None else ends

    async def _fake_exec(*cmd, **_):
        captured.extend(cmd)
        return proc

    async def _run():
        with patch("asyncio.create_subprocess_exec", _fake_exec):
            async for _ in stream_tracks(
                ["http://nav/stream"], on_track_end=lambda i, at: ends.append((i, at)), **kwargs
            ):
                pass

    asyncio.run(_run())
    return captured, ends


def test_stream_tracks_reports_where_the_audio_it_wrote_ends():
    proc = _ConfigurableFakeProc(
        stdout_chunks=[b"x" * 1024, b""],
        stderr=b"[in#0/mp3 @ 0x1] Estimating duration from bitrate\n" + _PROGRESS_REPORT,
    )

    captured, ends = _run_reporting_ends(proc, start_offset=93.4)

    assert captured[captured.index("-progress") + 1] == "pipe:2"
    assert ends == [(0, pytest.approx(432.4))]


def test_stream_tracks_counts_an_unseeked_track_from_its_start():
    # Below the half second stream_tracks() seeks at all, nothing was skipped.
    proc = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""], stderr=_PROGRESS_REPORT)

    _, ends = _run_reporting_ends(proc, start_offset=0.3)

    assert ends == [(0, pytest.approx(339.0))]


def test_stream_tracks_reports_no_end_it_did_not_measure():
    without_report = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""], stderr=b"")
    assert _run_reporting_ends(without_report)[1] == []

    # A source that failed before any audio raises instead (see the failure
    # tests above); the report it still writes is no end of anything.
    ends: list[tuple[int, float]] = []
    with pytest.raises(SourceUnavailableError):
        _run_reporting_ends(
            _ConfigurableFakeProc(
                stdout_chunks=[b""], stderr=b"I/O error\n" + _PROGRESS_REPORT, returncode=1
            ),
            ends,
        )
    assert ends == []


def test_stream_tracks_keeps_the_progress_report_out_of_logs_and_failure_reasons(caplog):
    proc = _ConfigurableFakeProc(
        stdout_chunks=[b"x" * 1024, b""],
        stderr=b"[mp3 @ 0x1] Audio packet of size 16 is invalid\n" + _PROGRESS_REPORT,
        returncode=1,
    )

    with caplog.at_level(logging.DEBUG, logger="connect.streamer"):
        _run_reporting_ends(proc)

    assert "Audio packet of size 16" in caplog.text
    assert "out_time" not in caplog.text
    assert "progress=end" not in caplog.text


def _write_vbr_mp3_without_xing(path: Path) -> None:
    """40s of noise, which LAME's VBR codes at a high bitrate, then 40s of a
    sine, which it codes at a low one: a length estimated from the start
    comes out far too short."""
    subprocess.run(
        ["ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "anoisesrc=d=40:c=pink:a=0.3"]
        + ["-f", "lavfi", "-i", "sine=f=440:d=40", "-filter_complex", "[0][1]concat=n=2:v=0:a=1"]
        + ["-c:a", "libmp3lame", "-q:a", "2", "-write_xing", "0", str(path)],
        check=True,
    )


_READRATE_AT = _FFMPEG_BASE_CMD.index(_READRATE_ARGS[0])
_UNPACED_BASE_CMD = (
    _FFMPEG_BASE_CMD[:_READRATE_AT] + _FFMPEG_BASE_CMD[_READRATE_AT + len(_READRATE_ARGS) :]
)


@pytest.mark.skipif(shutil.which("ffmpeg") is None, reason="needs a real ffmpeg")
def test_a_real_vbr_file_ends_where_its_audio_does_not_where_its_bitrate_says(tmp_path):
    mp3 = tmp_path / "vbr.mp3"
    _write_vbr_mp3_without_xing(mp3)
    ends: list[tuple[int, float]] = []

    async def _run():
        async for _ in stream_tracks(
            [str(mp3)],
            start_offset=50.0,
            output_format=OutputFormat(ffmpeg_args=["-acodec", "copy", "-f", "mp3"]),
            on_track_end=lambda i, at: ends.append((i, at)),
        ):
            pass

    # Unpaced, or the test waits out the audio in real time.
    with patch("core.streamer._FFMPEG_BASE_CMD", _UNPACED_BASE_CMD):
        asyncio.run(_run())

    # ffprobe puts this file at about 54s.
    assert ends == [(0, pytest.approx(80.0, abs=0.2))]


# ── the running count (#56) ──────────────────────────────────────────────────


def test_stream_tracks_hands_on_each_progress_report():
    reports = (
        b"total_size=40000\nout_time_us=1000000\nprogress=continue\n"
        b"total_size=80000\nout_time_us=2000000\nprogress=end\n"
    )
    proc = _ConfigurableFakeProc(stdout_chunks=[b"x" * 1024, b""], stderr=reports)
    seen: list[tuple[float, int]] = []

    _run_reporting_ends(proc, on_progress=lambda seconds, size: seen.append((seconds, size)))

    assert seen == [(1.0, 40000), (2.0, 80000)]


# ── Formats ticked for a device ──────────────────────────────────────────────
# resolve_output_format()'s convert_to (core/state.py's conversion_target()):
# where a source may not go as it is, the best format the listener ticked
# instead of the MP3 192 fallback.


def test_a_source_the_device_was_not_ticked_for_becomes_flac_where_flac_is_ticked():
    """#115's receiver with FLAC and MP3 ticked, and an AAC file: decoded
    and kept losslessly rather than encoded lossy a second time."""
    fmt = _resolve(
        _info("aac", sample_rate=44100, bitrate_kbps=256, duration=180.0),
        device_codecs=frozenset({"flac", "mp3"}),
        convert_to=("flac", None),
    )

    assert fmt.content_type == "audio/flac"
    assert fmt.transcode_reason == REASON_CODEC_NOT_CASTABLE
    assert fmt.source_duration == 180.0


def test_a_conversion_to_a_lossy_format_takes_its_bitrate():
    fmt = _resolve(
        _info("vorbis", sample_rate=44100, bitrate_kbps=192, duration=180.0),
        device_codecs=frozenset({"aac", "mp3"}),
        convert_to=("aac", 256),
    )

    assert fmt.content_type == "audio/aac"
    assert fmt.target_bitrate_kbps == 256


def test_replay_gain_converts_to_the_ticked_format_too():
    fmt = _resolve(
        _info("mp3", sample_rate=44100, bitrate_kbps=320, duration=180.0),
        gain=0.5,
        device_codecs=frozenset({"flac", "mp3"}),
        convert_to=("flac", None),
    )

    assert fmt.content_type == "audio/flac"
    assert fmt.transcode_reason == REASON_REPLAY_GAIN


def test_a_ticked_source_is_still_copied():
    fmt = _resolve(
        _info("flac", sample_rate=44100, bit_depth=16, duration=180.0),
        device_codecs=frozenset({"flac", "mp3"}),
        convert_to=("mp3", 320),
    )

    assert "copy" in fmt.ffmpeg_args
