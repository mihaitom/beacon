"""Tests for core/beat_analysis.py, on synthetic material whose beats are
known exactly: a kick on the downbeat, hats on the other three beats, and a
bass that goes to its next note with every bar."""

import shutil
import wave

import numpy as np
import pytest

import core.beat_analysis as ba
from core import streamer
from core.beat_analysis import (
    ANALYSIS_RATE,
    analyse_region,
    analyse_samples,
    beat_grid,
    sound_bounds,
)
from core.downbeat import find_downbeat, find_phrase

SR = ANALYSIS_RATE


def track(bpm: float, seconds: float, phase: float, downbeat: int = 0, noise=0.02, seed=0):
    rng = np.random.default_rng(seed)
    x = np.zeros(int(seconds * SR), dtype=np.float32)
    n = np.arange(int(0.08 * SR))
    for k in range(int((seconds - phase) * bpm / 60)):
        t = phase + k * 60 / bpm
        if (k - downbeat) % 4 == 0:
            burst = 0.9 * np.sin(2 * np.pi * 55 * n / SR) * np.exp(-n / (0.03 * SR))
        else:
            burst = 0.3 * rng.standard_normal(len(n)) * np.exp(-n / (0.005 * SR))
        i = int(t * SR)
        x[i : i + len(n)] += burst[: len(x) - i]
    x += bassline(len(x), phase + downbeat * 60 / bpm, 240 / bpm)
    return x + noise * rng.standard_normal(len(x)).astype(np.float32)


def bassline(length: int, one: float, bar: float) -> np.ndarray:
    """A held note a bar, with its overtones, changing at `one` and on every
    bar from there."""
    t = np.arange(length) / SR
    notes = np.array([55.0, 73.4, 65.4, 98.0])[np.floor((t - one) / bar).astype(int) % 4]
    turn = np.cumsum(notes) / SR * 2 * np.pi
    return (0.08 * np.sin(turn) + 0.02 * np.sin(4 * turn)).astype(np.float32)


def phase_error(grid, phase: float) -> float:
    return ((grid.phase - phase + grid.period / 2) % grid.period) - grid.period / 2


@pytest.mark.parametrize("bpm", [90, 120, 128, 140])
@pytest.mark.parametrize("phase", [0.0, 0.123, 0.31])
def test_tempo_and_beats_are_found(bpm, phase):
    grid = beat_grid(track(bpm, 30, phase))
    assert grid.bpm == pytest.approx(bpm, abs=0.1)
    assert abs(phase_error(grid, phase)) < 0.005
    assert grid.confidence > 0.8


def _kick_with_hats(bpm: float, seconds: float, kick_shift: float = 0.0) -> np.ndarray:
    """A kick on every beat, and over the last third loud offbeat hi-hats
    that outweigh it across the band - a tech-house section with a rolling
    offbeat. `kick_shift` moves that third's kick by that many beats."""
    rng = np.random.default_rng(1)
    x = np.zeros(int(seconds * SR), dtype=np.float32)
    n = np.arange(int(0.08 * SR))
    # A sine alone has hardly any attack across the band; a real kick does.
    kick = 0.9 * np.sin(2 * np.pi * 55 * n / SR) * np.exp(-n / (0.03 * SR))
    kick += 0.6 * rng.standard_normal(len(n)) * np.exp(-n / (0.002 * SR))
    period = 60 / bpm
    for k in range(int(seconds / period) - 1):
        last_third = k * period > seconds * 2 / 3
        t = k * period + (kick_shift * period if last_third else 0.0)
        i = int(t * SR)
        x[i : i + len(n)] += kick[: len(x) - i]
        if last_third:
            j = int((k + 0.5) * period * SR)
            hat = 0.9 * rng.standard_normal(len(n)) * np.exp(-n / (0.004 * SR))
            x[j : j + len(n)] += hat[: len(x) - j]
    return x + 0.02 * rng.standard_normal(len(x)).astype(np.float32)


def test_a_loud_offbeat_in_one_half_is_not_taken_for_drift():
    grid = beat_grid(_kick_with_hats(128, 60))
    assert grid.bpm == pytest.approx(128, abs=0.1)
    assert abs(phase_error(grid, 0.0)) < 0.03  # on the kick, not the hats
    assert grid.confidence > 0.8


def test_a_kick_that_moves_between_the_halves_still_counts_as_drift():
    grid = beat_grid(_kick_with_hats(128, 60, kick_shift=1 / 3))
    assert grid is None or grid.confidence < 0.5


def _bars_off(grid, one: float) -> float:
    bar = 4 * grid.period
    return ((grid.downbeat - one + bar / 2) % bar) - bar / 2


@pytest.mark.parametrize("downbeat", [0, 1, 3])
def test_the_downbeat_is_the_beat_with_the_kick_and_the_new_note(downbeat):
    bpm, phase = 124, 0.2
    grid = beat_grid(track(bpm, 30, phase, downbeat=downbeat))
    assert abs(_bars_off(grid, phase + downbeat * 60 / bpm)) < 0.01
    assert grid.downbeat_confidence > 0.3


@pytest.mark.parametrize("downbeat", [0, 2, 3])
def test_with_a_kick_on_every_beat_the_bass_tells_the_downbeat(downbeat):
    """House, and most pop to a degree: the kick says nothing about the bar."""
    x = _kick_with_hats(124, 40)
    x += bassline(len(x), downbeat * 60 / 124, 240 / 124)
    grid = beat_grid(x)
    assert abs(_bars_off(grid, downbeat * 60 / 124)) < 0.03
    assert grid.downbeat_confidence > 0.3


def test_a_kick_louder_on_the_three_does_not_move_the_downbeat():
    bpm = 120
    x = _kick_with_hats(bpm, 40)
    x += bassline(len(x), 0.0, 240 / bpm)
    n = np.arange(int(0.08 * SR))
    thump = 0.4 * np.sin(2 * np.pi * 55 * n / SR) * np.exp(-n / (0.03 * SR))
    for t in np.arange(1.0, 39.0, 240 / bpm):
        x[int(t * SR) : int(t * SR) + len(n)] += thump.astype(np.float32)
    assert abs(_bars_off(beat_grid(x), 0.0)) < 0.03


def _held(seconds: float, notes: list[float], one: float, bar: float) -> np.ndarray:
    """A plain tone a bar, going to the next of `notes` at `one`."""
    t = np.arange(int(seconds * SR)) / SR
    hz = np.array(notes)[np.floor((t - one) / bar).astype(int) % len(notes)]
    return np.sin(np.cumsum(hz) / SR * 2 * np.pi)


def test_the_bass_going_on_outweighs_a_chord_change_on_the_three():
    beats = np.arange(0.5, 39, 0.5)
    x = 0.2 * _held(40, [55.0, 73.4, 65.4, 98.0], 0.5, 2.0)
    x += 0.02 * _held(40, [440.0, 587.3, 523.3, 784.0], 1.5, 2.0)
    first, _ = find_downbeat(x, beats, np.ones(len(beats)))
    assert first == 0


@pytest.mark.parametrize("accent", [0, 1, 2, 3])
def test_drums_alone_go_by_their_accent(accent):
    """Notes and chords that never change have no say, however their last
    decimals wobble."""
    beats = np.arange(0.5, 39, 0.5)
    rng = np.random.default_rng(3)
    x = 0.2 * _held(40, [55.0], 0.5, 2.0) + 0.05 * _held(40, [440.0], 0.5, 2.0)
    # The wobble favours another beat than the accent does.
    for t in beats[(accent + 2) % 4 :: 4]:
        i = int(t * SR)
        x[i : i + SR // 4] += 0.004 * np.sin(2 * np.pi * 90 * np.arange(SR // 4) / SR)
    punch = 0.4 + 0.01 * rng.random(len(beats))
    punch[accent::4] = 0.7
    assert find_downbeat(x, beats, punch)[0] == accent


def _sections(first: int, bars: int = 24, bar: float = 2.0) -> np.ndarray:
    """A chord that changes with every fourth bar from `first`, and a little
    with every bar."""
    x = np.zeros(int(bars * bar * SR))
    t = np.arange(int(bar * SR)) / SR
    for k in range(bars):
        section = (k - first) // 4
        hz = [220.0, 330.0, 494.0, 740.0][section % 4]
        tone = 0.2 * np.sin(2 * np.pi * hz * t) + 0.02 * np.sin(2 * np.pi * (880 + 40 * k) * t)
        i = int(k * bar * SR)
        x[i : i + len(t)] = tone
    return x


@pytest.mark.parametrize("first", [0, 1, 2, 3])
def test_a_phrase_starts_where_the_sound_changes_every_four_bars(first):
    assert find_phrase(_sections(first), np.arange(24) * 2.0) == first
    # Louder than the bassline, which repeats every four bars as well.
    song = track(120, 48, 0.0) + 3 * _sections(first).astype(np.float32)
    region = analyse_samples(song, start=30.0)
    off = (region.phrase - 30.0 - first * 2.0) % 8.0
    assert min(off, 8.0 - off) < 0.05


def test_bars_that_are_all_alike_have_no_phrase():
    assert find_phrase(track(120, 48, 0.0), np.arange(24) * 2.0) is None
    # Nor do too few of them.
    assert find_phrase(_sections(1), np.arange(8) * 2.0) is None


def test_the_servers_bpm_settles_which_octave():
    x = track(174, 30, 0.1)
    assert beat_grid(x).bpm == pytest.approx(87, abs=0.2)  # without: the half
    assert beat_grid(x, bpm_hint=174).bpm == pytest.approx(174, abs=0.2)


def test_noise_has_no_trustworthy_grid():
    noise = np.random.default_rng(1).standard_normal(30 * SR).astype(np.float32) * 0.2
    grid = beat_grid(noise)
    assert grid is None or grid.confidence < 0.5


def test_too_little_to_go_on_is_no_grid():
    assert beat_grid(track(120, 3, 0.0)) is None
    assert beat_grid(np.zeros(30 * SR, dtype=np.float32)) is None


def test_grid_helpers_list_beats_and_downbeats_in_a_span():
    grid = ba.BeatGrid(0.5, 0.1, 0.6, 1.0, 1.0)
    assert grid.beats(0, 1.2).tolist() == pytest.approx([0.1, 0.6, 1.1])
    assert grid.downbeats(0, 5).tolist() == pytest.approx([0.6, 2.6, 4.6])


def test_silence_at_either_end_is_found():
    x = np.concatenate([np.zeros(SR // 2), track(120, 4, 0.0, noise=0.0), np.zeros(2 * SR)]).astype(
        np.float32
    )
    start, end = sound_bounds(x)
    assert start == pytest.approx(0.5, abs=0.06)
    # The bass is held to the end of the 4 s track.
    assert end == pytest.approx(4.5, abs=0.06)
    assert sound_bounds(np.zeros(SR, dtype=np.float32)) is None


def ambient(seconds: float, level=0.05):
    """A chord pad with a slow swell: sound, but no beat."""
    t = np.arange(int(seconds * SR)) / SR
    chord = sum(np.sin(2 * np.pi * f * t) for f in (220, 277.2, 329.6, 440))
    return (level * chord * (0.6 + 0.4 * np.sin(2 * np.pi * 0.2 * t))).astype(np.float32)


def test_the_beat_ends_where_an_ambient_tail_begins():
    bpm, bar = 128, 4 * 60 / 128
    x = np.concatenate([track(bpm, 40, 0.1) + ambient(40), ambient(25)])
    region = analyse_samples(x, start=175.0)
    # The tail is sound, but the beat stops with the last bar of drums.
    assert region.sound_end == pytest.approx(240.0, abs=0.1)
    assert 215.1 - bar <= region.beat_end <= 215.1 + 0.01
    assert region.grid.downbeats(region.beat_end - 0.01, region.beat_end + 0.01).size == 1


def test_a_tail_longer_than_the_beat_leaves_the_grid_trusted():
    x = np.concatenate([track(128, 24, 0.1) + ambient(24), ambient(36)])
    grid = analyse_samples(x, start=0.0).grid
    assert grid.bpm == pytest.approx(128, abs=0.1)
    assert grid.confidence > 0.8


def without_bass(x):
    spectrum = np.fft.rfft(x)
    spectrum[np.fft.rfftfreq(len(x), 1 / SR) < 300] = 0
    return np.fft.irfft(spectrum, len(x)).astype(np.float32)


def test_the_beat_starts_where_drums_and_bass_come_in():
    bar = 4 * 60 / 128
    # A rhythmic intro without bass, a breakdown with bass but no drums, then
    # the beat - all on one grid.
    full = track(128, 60, 0.1)
    x = without_bass(full[: 15 * SR])
    breakdown = 0.3 * np.sin(2 * np.pi * 55 * np.arange(15 * SR) / SR).astype(np.float32)
    x = np.concatenate([x, breakdown, full[30 * SR :]])
    region = analyse_samples(x, start=0.0)
    assert 30.0 <= region.beat_start <= 30.0 + bar
    assert region.beat_end > 55.0


def test_a_lone_hit_in_the_tail_does_not_carry_the_beat():
    x = np.concatenate([track(128, 40, 0.1), ambient(25)])
    x[int(55 * SR) : int(55.08 * SR)] += track(128, 1, 0.0, noise=0.0)[: int(0.08 * SR)]
    assert analyse_samples(x, start=0.0).beat_end < 41.0


def faded(x, start: float, drop_db: float):
    """`x` from `start` on turned down to `drop_db` by its end, evenly in
    dB - the way a fade-out is mastered onto a record."""
    gain = np.ones(len(x), dtype=np.float32)
    i = int(start * SR)
    gain[i:] = 10 ** (np.linspace(0.0, drop_db, len(x) - i) / 20)
    return x * gain


def test_the_beat_ends_where_a_fade_out_begins():
    """Mixed inside the fade, the old song would already be well down by
    the bass swap; a DJ mixes out before it."""
    bar = 4 * 60 / 128
    region = analyse_samples(faded(track(128, 60, 0.1), 40.0, -30.0), start=0.0)
    assert 40.0 - 0.01 <= region.beat_end <= 40.0 + 2 * bar


def test_a_song_that_gets_quieter_without_fading_out_has_no_fade():
    """A decrescendo: clearly quieter by the end, but nowhere near gone."""
    region = analyse_samples(faded(track(128, 60, 0.1), 40.0, -9.0), start=0.0)
    assert region.beat_end > 60.0 - 2 * 4 * 60 / 128


def test_a_beat_from_start_to_end_spans_the_whole_bars():
    region = analyse_samples(track(128, 40, 0.1), start=0.0)
    assert region.beat_start < 0.1 + 4 * 60 / 128
    assert 40.0 - 4 * 60 / 128 <= region.beat_end <= 40.0


def test_a_region_is_reported_in_the_songs_own_seconds():
    region = analyse_samples(track(120, 30, 0.25), start=100.0)
    assert (region.start, region.end) == pytest.approx((100.0, 130.0))
    assert abs(phase_error(region.grid, 100.25)) < 0.005


@pytest.mark.skipif(shutil.which("ffmpeg") is None, reason="needs a real ffmpeg")
async def test_a_real_file_is_decoded_and_analysed(tmp_path, monkeypatch):
    monkeypatch.setattr(streamer, "FFMPEG_BIN", "ffmpeg")
    x = track(128, 40, 0.3, noise=0.01)
    path = tmp_path / "t.wav"
    with wave.open(str(path), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(SR)
        w.writeframes((np.clip(x, -1, 1) * 32767).astype("<i2").tobytes())
    region = await analyse_region(str(path), 10.0, 25.0)
    assert region.start == 10.0 and region.end == pytest.approx(35.0, abs=0.01)
    assert region.grid.bpm == pytest.approx(128, abs=0.1)
    assert abs(phase_error(region.grid, 0.3)) < 0.006


async def test_a_source_that_cannot_be_read_is_no_analysis(monkeypatch):
    monkeypatch.setattr(streamer, "FFMPEG_BIN", "/nonexistent/ffmpeg")
    assert await analyse_region("x", 0, 10) is None
