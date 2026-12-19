"""core/loudness.py - measuring songs that come without ReplayGain."""

import asyncio

import numpy as np
import pytest

from core import loudness
from media.base import ReplayGain

RATE = 48000


def _pcm(*parts: tuple[float, float]) -> bytes:
    """Stereo s16le of 997 Hz sines, one (amplitude, seconds) per part."""
    chunks = []
    for amplitude, seconds in parts:
        t = np.arange(int(RATE * seconds)) / RATE
        tone = amplitude * np.sin(2 * np.pi * 997 * t)
        chunks.append(np.repeat(tone[:, None], 2, axis=1))
    samples = np.concatenate(chunks)
    return (samples * 32767).astype("<i2").tobytes()


def _measure(pcm: bytes) -> tuple[float | None, float]:
    meter = loudness._Meter()
    # In pieces that do not line up with anything, as ffmpeg's pipe hands
    # them over.
    for i in range(0, len(pcm), 70001):
        meter.feed(pcm[i : i + 70001])
    meter.finish()
    steps = np.concatenate(meter.steps) if meter.steps else np.zeros(0)
    return loudness.integrated_loudness(steps), meter.peak


def test_a_sine_in_both_channels_reads_its_level():
    """BS.1770: a 997 Hz sine at amplitude A in both channels reads
    20*log10(A) LUFS (K-weighting is near flat there)."""
    lufs, peak = _measure(_pcm((0.1, 10)))
    assert lufs == pytest.approx(-20.0, abs=0.15)
    assert peak == pytest.approx(0.1, abs=1e-3)


def test_quiet_passages_are_gated_out():
    """A long near-silent stretch does not pull the song's loudness down,
    as it would in a plain average."""
    loud, _ = _measure(_pcm((0.1, 10)))
    with_quiet, _ = _measure(_pcm((0.1, 10), (0.0005, 20)))
    assert with_quiet == pytest.approx(loud, abs=0.1)


def test_silence_and_too_short_have_no_loudness():
    assert _measure(_pcm((0.0, 5)))[0] is None
    assert _measure(_pcm((0.1, 0.3)))[0] is None


def test_only_previews_and_external_songs_are_measured():
    assert loudness.measurable("deezer:123")
    assert loudness.measurable("ext:abc")
    assert not loudness.measurable("al-1")
    assert not loudness.measurable(None)


@pytest.fixture
def fresh_cache(monkeypatch):
    monkeypatch.setattr(loudness, "_cache", type(loudness._cache)())
    monkeypatch.setattr(loudness, "_pending", {})


async def test_measures_a_song_once(monkeypatch, fresh_cache):
    calls = []

    async def fake_measure(song_id, url, duration=0.0):
        calls.append((song_id, url))
        await asyncio.sleep(0.01)
        return ReplayGain(track_gain=-8.0, track_peak=0.9)

    monkeypatch.setattr(loudness, "_measure", fake_measure)
    first, second = await asyncio.gather(
        loudness.measure("deezer:1", "http://a"), loudness.measure("deezer:1", "http://a")
    )
    assert first == second == ReplayGain(track_gain=-8.0, track_peak=0.9)
    assert await loudness.measure("deezer:1") == first
    assert calls == [("deezer:1", "http://a")]
    assert loudness.cached("deezer:1") == first


async def test_a_library_song_or_a_failure_is_not_remembered(monkeypatch, fresh_cache):
    async def failing(song_id, url, duration=0.0):
        return None

    monkeypatch.setattr(loudness, "_measure", failing)
    assert await loudness.measure("al-1", "http://a") is None
    assert await loudness.measure("ext:x", "http://a") is None
    assert loudness.cached("ext:x") is None


def test_the_mix_adds_a_measurement_once_it_is_in(monkeypatch, fresh_cache):
    from core.mix_engine import MixItem, item_gain

    waiting = MixItem(song_id="deezer:1", queue_index=0, gain=2.0, measure=True)
    tagged = MixItem(song_id="deezer:1", queue_index=0, gain=0.5)
    assert item_gain(waiting) == 2.0
    loudness._cache["deezer:1"] = ReplayGain(track_gain=-6.0, track_peak=0.9)
    assert item_gain(waiting) == pytest.approx(2.0 * 0.501, abs=1e-3)
    # A song whose gain the app knew is left as it is.
    assert item_gain(tagged) == 0.5


async def test_measures_with_the_real_decoder(tmp_path):
    """Through ffmpeg, as a song is measured for real."""
    path = tmp_path / "tone.raw"
    path.write_bytes(_pcm((0.1, 5)))
    wav = tmp_path / "tone.wav"
    proc = await asyncio.create_subprocess_exec(
        loudness.FFMPEG_BIN,
        "-loglevel",
        "error",
        "-f",
        "s16le",
        "-ar",
        "48000",
        "-ac",
        "2",
        "-i",
        str(path),
        str(wav),
    )
    if await proc.wait() != 0:
        pytest.skip("no ffmpeg")
    gain = await loudness._measure("ext:x", str(wav))
    assert gain.track_gain == pytest.approx(loudness.REFERENCE_LUFS + 20.0, abs=0.15)
    assert gain.track_peak == pytest.approx(0.1, abs=1e-3)


def test_a_preview_song_carries_the_apps_word_that_it_needs_measuring():
    from core.local_mixes import SongEntry
    from core.preview import external_item

    entry = SongEntry(id="deezer:1", queue_index=0, gain=1.5, measure=True, duration=30.0)
    item = external_item(entry)
    assert item.measure and item.gain == 1.5


def test_a_long_song_is_measured_from_stretches_spread_over_it():
    """A DJ set costs no more to measure than a song."""
    windows = loudness._windows(3600.0)
    assert len(windows) == loudness._WINDOWS
    assert sum(length for _, length in windows) <= 180
    starts = [start for start, _ in windows]
    assert starts[0] < 300 and starts[-1] > 3300
    assert all(start + length <= 3600 for start, length in windows)
    # A song is decoded whole, past the length its source states.
    assert loudness._windows(200.0) == [(0.0, loudness._WHOLE_SECONDS)]


async def test_stretches_read_the_same_level_as_the_whole(tmp_path):
    """Ten minutes, loud then quiet: the stretches have to find both."""
    wav = tmp_path / "set.wav"
    raw = tmp_path / "set.raw"
    raw.write_bytes(_pcm((0.1, 300), (0.05, 300)))
    proc = await asyncio.create_subprocess_exec(
        loudness.FFMPEG_BIN,
        "-loglevel",
        "error",
        "-f",
        "s16le",
        "-ar",
        "48000",
        "-ac",
        "2",
        "-i",
        str(raw),
        str(wav),
    )
    if await proc.wait() != 0:
        pytest.skip("no ffmpeg")
    whole, _ = _measure(raw.read_bytes())
    gain = await loudness._measure("ext:set", str(wav), 600.0)
    assert loudness.REFERENCE_LUFS - gain.track_gain == pytest.approx(whole, abs=0.3)


async def test_a_song_waits_for_its_measurement_only_briefly(monkeypatch):
    from core import mix_engine

    async def never(song_id, url=None):
        await asyncio.sleep(60)

    monkeypatch.setattr(loudness, "measure", never)
    monkeypatch.setattr(mix_engine, "_MEASURE_WAIT_SECONDS", 0.05)
    item = mix_engine.MixItem(song_id="ext:slow", queue_index=0, measure=True)
    deck = mix_engine.Deck(item, 0.0, lambda _item: None)
    await asyncio.wait_for(deck._await_loudness("http://a"), 1.0)


async def test_busy_speaker_calls_do_not_hold_up_a_measurement(tmp_path):
    """Device discovery fills asyncio.to_thread()'s pool with blocking
    calls; a measurement queued behind them let a song start before its
    level was known."""
    import os
    import time

    raw = tmp_path / "tone.raw"
    raw.write_bytes(_pcm((0.1, 5)))
    wav = tmp_path / "tone.wav"
    proc = await asyncio.create_subprocess_exec(
        loudness.FFMPEG_BIN,
        "-loglevel",
        "error",
        "-f",
        "s16le",
        "-ar",
        "48000",
        "-ac",
        "2",
        "-i",
        str(raw),
        str(wav),
    )
    if await proc.wait() != 0:
        pytest.skip("no ffmpeg")
    workers = min(32, (os.cpu_count() or 1) + 4)
    busy = [asyncio.ensure_future(asyncio.to_thread(time.sleep, 2)) for _ in range(workers)]
    try:
        start = time.monotonic()
        await loudness._measure("ext:x", str(wav), 5.0)
        assert time.monotonic() - start < 1.5
    finally:
        await asyncio.gather(*busy)
