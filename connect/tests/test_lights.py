"""lights/: the Hue bridge client, the DTLS stream, the analysis, the show,
the controller that decides when it runs, and routes/lights.py."""

from __future__ import annotations

import asyncio
import io
import os
import shutil
import socket
import struct
import subprocess
import time
from typing import ClassVar

import httpx
import numpy as np
import pytest

from core.beat_analysis import ANALYSIS_RATE
from core.session import SessionState, registry
from lights import analysis, hue, show
from lights import config as lights_config
from lights.analysis import NO_COLOURS, PictureColours, SongLights, picture_colours
from lights.controller import (
    LOCAL_REPORT_TTL,
    ROTATION_BEATS,
    LightController,
    Source,
    hex_colour,
    palette_for,
    to_hex,
)
from media.base import Track

AREA = "e86ec01f-145f-4ea3-bdc3-02d28439ab0a"
LEFT = hue.Channel(0, -0.5, 0.0, 0.0)
RIGHT = hue.Channel(1, 0.5, 0.0, 0.0)
RED = (1.0, 0.0, 0.0)
BLUE = (0.0, 0.0, 1.0)


def _paired(**overrides) -> lights_config.LightsConfig:
    values = {
        "bridge_host": "10.0.0.2",
        "bridge_id": "001788fffe000001",
        "username": "user",
        "clientkey": "00112233445566778899aabbccddeeff",
        "app_id": "app-id",
        "area_id": AREA,
        "enabled": True,
    }
    values.update(overrides)
    return lights_config.update(**values)


# ── stream message ───────────────────────────────────────────────────────


def test_stream_message_follows_the_huestream_v2_layout():
    msg = hue.stream_message(7, AREA, {0: (1.0, 0.5, 0.0), 3: (0.0, 0.0, 1.0)})
    assert msg[:9] == b"HueStream"
    assert msg[9:11] == bytes([2, 0])  # version 2.0
    assert msg[11] == 7  # sequence
    assert msg[14] == 0  # RGB colour space
    assert msg[16:52] == AREA.encode()
    channels = [struct.unpack(">BHHH", msg[52 + i * 7 : 59 + i * 7]) for i in range(2)]
    assert channels == [(0, 0xFFFF, 0x8000, 0), (3, 0, 0, 0xFFFF)]
    assert len(msg) == 52 + 2 * 7


def test_stream_message_clamps_and_wraps():
    msg = hue.stream_message(300, AREA, {0: (2.0, -1.0, 0.5)})
    assert msg[11] == 300 & 0xFF
    assert struct.unpack(">BHHH", msg[52:59])[1:3] == (0xFFFF, 0)


# ── DTLS ─────────────────────────────────────────────────────────────────


def _free_udp_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


@pytest.mark.skipif(shutil.which("openssl") is None, reason="needs the openssl CLI")
def test_dtls_stream_reaches_a_psk_server_with_hues_cipher():
    """The exact handshake the bridge wants - DTLS 1.2, PSK, AES-128-GCM -
    against OpenSSL's own server, and the payload arrives."""
    key = "00112233445566778899aabbccddeeff"
    port = _free_udp_port()
    server = subprocess.Popen(
        [
            "openssl", "s_server", "-dtls1_2", "-nocert", "-quiet",
            "-psk", key, "-psk_identity", "beacon-app",
            "-cipher", "PSK-AES128-GCM-SHA256", "-accept", str(port),
        ],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
    )  # fmt: skip
    try:
        time.sleep(0.3)
        stream = hue.DtlsStream("127.0.0.1", "beacon-app", bytes.fromhex(key), port=port)
        stream.handshake(timeout=10)
        stream.send(b"hello-bridge\n")
        time.sleep(0.3)
        stream.close()
    finally:
        server.kill()
        out = server.communicate(timeout=5)[0]
    assert b"hello-bridge" in out


@pytest.mark.skipif(shutil.which("openssl") is None, reason="needs the openssl CLI")
def test_dtls_stream_fails_cleanly_on_a_wrong_key():
    port = _free_udp_port()
    server = subprocess.Popen(
        [
            "openssl", "s_server", "-dtls1_2", "-nocert", "-quiet",
            "-psk", "ffeeddccbbaa99887766554433221100", "-psk_identity", "beacon-app",
            "-cipher", "PSK-AES128-GCM-SHA256", "-accept", str(port),
        ],
        stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )  # fmt: skip
    try:
        time.sleep(0.3)
        stream = hue.DtlsStream("127.0.0.1", "beacon-app", bytes(16), port=port)
        with pytest.raises(hue.HueError):
            stream.handshake(timeout=3)
        stream.close()
    finally:
        server.kill()
        server.communicate(timeout=5)


def test_dtls_stream_offers_the_bridge_nothing_but_dtls_1_2():
    """OpenSSL's own server also copes with a DTLS 1.3 offer, the bridge never
    answers one - so this looks at the first packet itself."""
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as bridge:
        bridge.bind(("127.0.0.1", 0))
        bridge.settimeout(2)
        stream = hue.DtlsStream("127.0.0.1", "beacon-app", bytes(16), bridge.getsockname()[1])
        with pytest.raises(hue.HueError):
            stream.handshake(timeout=0.1)
        stream.close()
        record = bridge.recv(65535)

    # 13 bytes of record header, 12 of handshake header, then the hello:
    # version, random, session id, cookie, cipher suites.
    hello = record[25:]
    pos = 34
    pos += 1 + hello[pos]
    pos += 1 + hello[pos]
    length = int.from_bytes(hello[pos : pos + 2], "big")
    suites = hello[pos + 2 : pos + 2 + length]
    assert suites == b"\x00\xa8"  # PSK-AES128-GCM-SHA256, no 1.3 suites


# ── bridge HTTP ──────────────────────────────────────────────────────────


@pytest.fixture
def bridge_http(monkeypatch):
    """Routes every bridge request to a handler instead of the network, and
    records the TLS settings each client was made with."""
    real = httpx.AsyncClient
    seen = {"verify": [], "requests": []}
    handlers: dict = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["requests"].append(request)
        for (method, path), reply in handlers.items():
            if request.method == method and request.url.path == path:
                return reply(request) if callable(reply) else reply
        return httpx.Response(404)

    def factory(*args, verify=True, **kwargs):
        seen["verify"].append(verify)
        return real(transport=httpx.MockTransport(handler))

    monkeypatch.setattr(hue.httpx, "AsyncClient", factory)
    return handlers, seen


async def test_identify_reads_the_bridge_id_over_a_ca_verified_connection(bridge_http):
    handlers, seen = bridge_http
    handlers[("GET", "/api/0/config")] = httpx.Response(200, json={"bridgeid": "001788FFFE298911"})
    bridge = await hue.identify("10.0.0.2")
    assert bridge == hue.Bridge("10.0.0.2", "001788fffe298911")
    ctx = seen["verify"][0]
    # The CA is checked even though the name cannot be yet.
    assert ctx.verify_mode.name == "CERT_REQUIRED"


async def test_identify_raises_for_something_else(bridge_http):
    with pytest.raises(hue.HueError):
        await hue.identify("10.0.0.3")


async def test_pair_waits_for_the_button_then_returns_the_keys(bridge_http):
    handlers, seen = bridge_http
    bridge = hue.Bridge("10.0.0.2", "001788fffe000001")
    handlers[("POST", "/api")] = httpx.Response(
        200, json=[{"error": {"type": 101, "description": "link button not pressed"}}]
    )
    with pytest.raises(hue.LinkButtonNotPressedError):
        await hue.pair(bridge, "connect")

    handlers[("POST", "/api")] = httpx.Response(
        200, json=[{"success": {"username": "u1", "clientkey": "AB" * 16}}]
    )
    handlers[("GET", "/auth/v1")] = httpx.Response(200, headers={"hue-application-id": "app-1"})
    pairing = await hue.pair(bridge, "connect")
    assert pairing == hue.Pairing("u1", "AB" * 16, "app-1")
    assert seen["requests"][-1].headers["hue-application-key"] == "u1"
    # Every authenticated request checks the certificate against the id.
    assert all(ctx.check_hostname for ctx in seen["verify"])


async def test_pair_surfaces_other_refusals(bridge_http):
    handlers, _ = bridge_http
    handlers[("POST", "/api")] = httpx.Response(
        200, json=[{"error": {"type": 7, "description": "invalid value"}}]
    )
    with pytest.raises(hue.HueError) as e:
        await hue.pair(hue.Bridge("10.0.0.2", "x"), "connect")
    assert not isinstance(e.value, hue.LinkButtonNotPressedError)


async def test_list_areas_and_start_stop(bridge_http):
    handlers, seen = bridge_http
    handlers[("GET", "/clip/v2/resource/entertainment_configuration")] = httpx.Response(
        200,
        json={
            "data": [
                {
                    "id": AREA,
                    "metadata": {"name": "Office"},
                    "status": "inactive",
                    "channels": [
                        {"channel_id": 0, "position": {"x": -0.3, "y": 0.2, "z": 1.0}},
                        {"channel_id": 1, "position": {"x": 0.1, "y": 0.9, "z": -0.5}},
                    ],
                }
            ]
        },
    )
    handlers[("PUT", f"/clip/v2/resource/entertainment_configuration/{AREA}")] = httpx.Response(
        200, json={"data": []}
    )
    bridge, pairing = hue.Bridge("10.0.0.2", "id"), hue.Pairing("u", "k", "a")
    [area] = await hue.list_areas(bridge, pairing)
    assert area.name == "Office"
    assert [c.channel_id for c in area.channels] == [0, 1]
    assert area.channels[0].x == -0.3
    assert not area.active

    await hue.set_streaming(bridge, pairing, AREA, True)
    await hue.set_streaming(bridge, pairing, AREA, False)
    bodies = [r.content for r in seen["requests"] if r.method == "PUT"]
    assert bodies == [b'{"action":"start"}', b'{"action":"stop"}']


async def test_get_area_raises_for_an_unknown_area(bridge_http):
    handlers, _ = bridge_http
    handlers[("GET", "/clip/v2/resource/entertainment_configuration/nope")] = httpx.Response(
        200, json={"data": []}
    )
    with pytest.raises(hue.HueError):
        await hue.get_area(hue.Bridge("h", "id"), hue.Pairing("u", "k", "a"), "nope")


# ── analysis ─────────────────────────────────────────────────────────────


def _click_track(bpm: float, seconds: float) -> np.ndarray:
    out = np.zeros(int(seconds * ANALYSIS_RATE), dtype=np.float32)
    n = int(0.02 * ANALYSIS_RATE)
    t = np.arange(n) / ANALYSIS_RATE
    click = np.sin(2 * np.pi * 80 * t) * np.exp(-t / 0.01)
    for beat in range(int(seconds * bpm / 60)):
        start = int(beat * 60 / bpm * ANALYSIS_RATE)
        out[start : start + n] += click[: len(out) - start] * (1.0 if beat % 4 == 0 else 0.6)
    return out


def _beats_heard(song: SongLights, start: float, end: float) -> np.ndarray:
    times = song.beats.times
    within = np.flatnonzero((times >= start) & (times <= end))
    return np.array([song.hit(int(i)) for i in within])


def test_beats_in_a_breakdown_are_not_heard():
    x = _click_track(120, 40)
    x[int(16 * ANALYSIS_RATE) : int(26 * ANALYSIS_RATE)] = 0  # the drums stop
    song = analysis.analyse_samples_for_lights(x)
    assert song.beats is not None
    assert _beats_heard(song, 4, 14).min() > 0.9
    assert _beats_heard(song, 17, 25).max() < 0.1
    assert _beats_heard(song, 28, 38).min() > 0.9


def _with_gap(put_in_gap) -> SongLights:
    """A kick on every beat, with `put_in_gap` in place of it from 16 to 26 s."""
    x = _click_track(120, 40)
    gap = slice(int(16 * ANALYSIS_RATE), int(26 * ANALYSIS_RATE))
    x[gap] = 0
    t = np.arange(gap.stop - gap.start) / ANALYSIS_RATE
    x[gap] = put_in_gap(t)
    return analysis.analyse_samples_for_lights(x)


def test_a_bass_drone_without_drums_does_not_flash():
    song = _with_gap(lambda t: 0.1 * np.sin(2 * np.pi * 55 * t))
    assert song.beats is not None
    assert _beats_heard(song, 17, 25).max() < 0.1


def test_quiet_bass_notes_are_not_heard_like_kicks():
    def notes(t: np.ndarray) -> np.ndarray:
        into_beat = t % 0.5
        return 0.08 * np.sin(2 * np.pi * 55 * t) * np.exp(-into_beat / 0.2)

    song = _with_gap(notes)
    assert _beats_heard(song, 4, 14).min() > 0.9
    assert _beats_heard(song, 17, 25).max() < 0.5


def test_a_clap_without_a_kick_flashes_but_less_than_a_kick():
    rng = np.random.default_rng(1)

    def claps(t: np.ndarray) -> np.ndarray:
        into_beat = t % 0.5
        return 0.5 * rng.standard_normal(len(t)) * np.exp(-into_beat / 0.03)

    song = _with_gap(claps)
    heard = _beats_heard(song, 17, 25)
    assert heard.min() >= analysis.HEARD
    assert heard.max() < 0.7
    assert _beats_heard(song, 4, 14).min() > 0.9


def _lull_of(hits: list[float], period: float = 0.5) -> np.ndarray:
    times = 0.5 + np.arange(len(hits)) * period
    beats = analysis.Beats(times=times, downbeat=0, period=period)
    return analysis.lull_curve(beats, np.array(hits), float(times[-1] + period))


def _at(curve: np.ndarray, seconds: float) -> float:
    return float(curve[int(seconds * analysis.REST_RATE)])


def test_a_gap_of_a_few_beats_is_no_breakdown():
    assert not _lull_of([1.0] * 8 + [0.0] * 7 + [1.0] * 8).any()


def test_a_breakdown_is_risen_into_and_let_go_of_on_the_first_beat_heard():
    curve = _lull_of([1.0] * 8 + [0.0] * 16 + [1.0] * 8)
    start, kick_back = 0.5 + 8 * 0.5, 0.5 + 24 * 0.5
    assert _at(curve, start - 0.1) == 0.0
    assert 0.0 < _at(curve, start + 0.5) < 1.0
    assert _at(curve, kick_back - 0.1) == 1.0
    assert _at(curve, kick_back + 0.01) == 0.0


def test_a_swell_rises_on_an_onset_fades_and_stays_out_of_the_rest_of_the_song():
    rate = analysis.REST_RATE
    lull = np.zeros(20 * rate, np.float32)
    lull[5 * rate : 15 * rate] = 1.0
    full = np.zeros(int(20 * analysis._FPS))
    for seconds in (2.0, 8.0, 12.0, 17.0):
        full[int((seconds - analysis._ENVELOPE_OFFSET) * analysis._FPS)] = 1.0
    swell = analysis.swell_curve(full, lull)
    assert _at(swell, 8.0) > 0.9
    assert 0.1 < _at(swell, 8.5) < _at(swell, 8.0)
    assert _at(swell, 11.0) < 0.01
    assert _at(swell, 2.0) == 0.0
    assert _at(swell, 17.0) == 0.0


def test_faint_onsets_of_a_held_pad_do_not_breathe():
    lull = np.ones(20 * analysis.REST_RATE, np.float32)
    full = np.full(int(20 * analysis._FPS), 0.05)
    # Clear onsets for the first half, only the pad's faint ones after.
    full[: int(10 * analysis._FPS) : 40] = 1.0
    swell = analysis.swell_curve(full, lull)
    assert _at(swell, 5.0) > 0.5
    assert _at(swell, 19.0) < 0.01


def test_what_plays_in_a_breakdown_moves_the_light():
    def stabs(t: np.ndarray) -> np.ndarray:
        # Off the beat, so they do not end the breakdown.
        return 0.05 * np.sin(2 * np.pi * 440 * t) * np.exp(-((t + 0.25) % 1.5) / 0.1)

    song = _with_gap(stabs)
    rest = [song.rest_at(t) for t in np.arange(19, 25, 0.05)]
    assert min(lull for lull, _ in rest) == 1.0
    moving = [swell for _, swell in rest]
    assert max(moving) > 0.5
    assert min(moving) < 0.3
    assert song.rest_at(10) == (0.0, 0.0)


def _punch(hits: dict[float, float], seconds: float = 60) -> np.ndarray:
    punch = np.zeros(int(seconds * analysis._FPS))
    for t, strength in hits.items():
        punch[round((t - analysis._ENVELOPE_OFFSET) * analysis._FPS)] = strength
    # The drums that go on after it, which the hits are measured against.
    punch[int(45 * analysis._FPS) :: int(0.5 * analysis._FPS)] = 1.0
    # A hit takes a few frames to rise and fall.
    return np.maximum(punch, 0.97 * np.maximum(np.roll(punch, 1), np.roll(punch, -1)))


def test_the_drums_coming_in_after_a_hush_are_found_hit_by_hit():
    # Off any grid, and with two too close together to flash on both.
    fill = {40.0: 1.0, 40.45: 1.0, 40.6: 1.0, 40.95: 1.0, 41.3: 1.0, 41.7: 1.0}
    (entry,) = analysis.drum_entries(_punch({30.0: 0.3, **fill}))
    # An even number of them, so the last one is left out.
    assert entry == pytest.approx((40.0, 40.45, 40.95, 41.3), abs=0.01)


def test_the_hush_before_an_entry_begins_with_the_last_strong_hit():
    fill = {40.0: 1.0, 40.45: 1.0, 40.95: 1.0, 41.3: 1.0}
    # A soft one within it does not end it.
    punch = _punch({20.0: 1.0, 30.0: 0.3, **fill})
    hushes = analysis.hushes_before(analysis.drum_entries(punch), punch)
    assert hushes == pytest.approx((20.0,), abs=0.01)
    punch = _punch(fill)
    assert analysis.hushes_before(analysis.drum_entries(punch), punch) == (0.0,)


def test_a_beat_that_simply_goes_on_after_a_breakdown_counts():
    # Dave McCullen's Bitch at 2:27: its first kick is not one of the hardest.
    beat = {40.0: 0.69, 40.42: 1.0, 40.76: 0.8, 41.34: 0.8, 41.8: 1.0, 42.2: 0.7}
    (entry,) = analysis.drum_entries(_punch(beat))
    assert entry == pytest.approx((40.0, 40.42, 40.76, 41.34, 41.8, 42.2), abs=0.01)


def test_a_breakdown_of_a_few_bars_is_hush_enough():
    fill = {40.0: 1.0, 40.5: 1.0, 41.0: 1.0, 41.5: 1.0}
    assert len(analysis.drum_entries(_punch({27.0: 1.0, **fill}))) == 1


@pytest.mark.parametrize(
    "hits",
    [
        # Drums shortly before.
        {30.0: 1.0, 40.0: 1.0, 40.5: 1.0, 41.0: 1.0, 41.5: 1.0},
        # Too few of them.
        {40.0: 1.0, 40.5: 1.0},
        # Soft ones.
        {40.0: 0.7, 40.5: 0.7, 41.0: 0.7, 41.5: 0.7},
    ],
)
def test_other_drums_are_no_entry(hits):
    assert analysis.drum_entries(_punch(hits)) == ()


def test_silence_has_no_drums_coming_in():
    assert analysis.drum_entries(np.zeros(5000)) == ()
    assert analysis.drum_entries(np.zeros(0)) == ()


def test_a_breakdown_without_its_bass_is_not_read_as_quiet():
    t = np.arange(40 * ANALYSIS_RATE) / ANALYSIS_RATE
    pad = 0.1 * np.sin(2 * np.pi * 600 * t)
    bass = 0.8 * np.sin(2 * np.pi * 55 * t) * ((t < 15) | (t >= 25))
    song = analysis.analyse_samples_for_lights((pad + bass).astype(np.float32))
    assert song.energy_at(20) > 0.9


def test_beats_past_the_analysed_part_count_in_full():
    song = SongLights(duration=10, beats=None, energy=np.zeros(0), hits=np.array([0.0, 1.0]))
    assert (song.hit(0), song.hit(1), song.hit(2), song.hit(-1)) == (0.0, 1.0, 1.0, 1.0)
    assert [song.heard_beats(i) for i in (0, 1, 2, 3)] == [0, 1, 2, 3]


def test_a_steady_beat_gets_beats_at_its_tempo_and_bars_on_the_accent():
    song = analysis.analyse_samples_for_lights(_click_track(120, 30))
    assert song.beats is not None
    assert song.beats.bpm == pytest.approx(120, rel=0.02)
    assert song.duration == pytest.approx(30, abs=0.01)
    # Every fourth click is the loud one (_click_track).
    first_bar = int(np.argmin(np.abs(song.beats.times - 4.0)))
    assert song.is_downbeat(first_bar)
    assert not song.is_downbeat(first_bar + 1)


def test_the_count_runs_on_at_the_tempo_before_and_after_the_beats():
    beats = analysis.Beats(times=np.array([1.0, 1.5, 2.0]), downbeat=0, period=0.5)
    song = SongLights(duration=10, beats=beats, energy=np.zeros(0))
    assert song.beat_at(1.6) == (1, pytest.approx(0.1))
    assert song.beat_at(0.7) == (-1, pytest.approx(0.2))
    assert song.beat_at(3.1) == (4, pytest.approx(0.1))


def test_noise_gets_no_beats():
    rng = np.random.default_rng(1)
    song = analysis.analyse_samples_for_lights(
        (rng.standard_normal(ANALYSIS_RATE * 20) * 0.2).astype(np.float32)
    )
    assert song.beats is None


def _resting(lull: float, swell: float = 0.0) -> SongLights:
    beats = analysis.Beats(times=np.arange(0.5, 60, 0.5), downbeat=0, period=0.5)
    n = 60 * analysis.REST_RATE
    return SongLights(
        duration=60,
        beats=beats,
        energy=np.full(60 * analysis.ENERGY_RATE, 0.5, np.float32),
        hits=np.zeros(len(beats.times), np.float32),
        lull=np.full(n, lull, np.float32),
        swell=np.full(n, swell, np.float32),
    )


@pytest.mark.parametrize("style", ["pulse", "party", "chase"])
def test_a_breakdown_stays_lit_and_breathes_with_what_plays(style):
    def level(song: SongLights) -> float:
        return max(show.frame(10.2, song, (RED,), (LEFT,), style)[0])

    dark, lit, breathing = level(_resting(0.0)), level(_resting(1.0)), level(_resting(1.0, 1.0))
    assert lit > dark
    assert breathing == pytest.approx(lit + show._BREATH, abs=0.01)


def test_faint_beats_do_not_flash_on_top_of_a_breakdown():
    faint = _resting(1.0, 1.0)
    faint = SongLights(
        duration=faint.duration,
        beats=faint.beats,
        energy=faint.energy,
        hits=np.full(len(faint.beats.times), 0.45, np.float32),
        lull=faint.lull,
        swell=faint.swell,
    )
    at = 10.02
    assert show.frame(at, faint, (RED,), (LEFT,)) == show.frame(
        at, _resting(1.0, 1.0), (RED,), (LEFT,)
    )


def test_breathing_needs_a_breakdown():
    assert show.frame(10.2, _resting(0.0, 1.0), (RED,), (LEFT,)) == show.frame(
        10.2, _resting(0.0, 0.0), (RED,), (LEFT,)
    )


def test_energy_curve_follows_the_loud_section():
    quiet = np.full(ANALYSIS_RATE * 10, 0.05, dtype=np.float32)
    loud = np.full(ANALYSIS_RATE * 10, 0.5, dtype=np.float32)
    curve = analysis.energy_curve(np.concatenate([quiet, loud]))
    assert len(curve) == 20 * analysis.ENERGY_RATE
    assert curve[5] < 0.2
    assert curve[-5] == pytest.approx(1.0)


def test_energy_curve_of_silence_and_of_nothing():
    assert not analysis.energy_curve(np.zeros(ANALYSIS_RATE * 2, dtype=np.float32)).any()
    assert len(analysis.energy_curve(np.zeros(10, dtype=np.float32))) == 0


def _png(colour: tuple[int, int, int]) -> bytes:
    from PIL import Image

    buf = io.BytesIO()
    Image.new("RGB", (40, 40), colour).save(buf, format="PNG")
    return buf.getvalue()


def _striped_png(*colours: tuple[int, int, int], widths: tuple[int, ...] | None = None) -> bytes:
    from PIL import Image

    widths = widths or (10,) * len(colours)
    img = Image.new("RGB", (sum(widths), 30))
    x = 0
    for colour, width in zip(colours, widths, strict=True):
        img.paste(colour, (x, 0, x + width, 30))
        x += width
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    return buf.getvalue()


def _palette(image: bytes) -> tuple:
    return picture_colours(image).palette


def test_the_palette_takes_the_cover_hue_at_full_value():
    ((r, g, b),) = _palette(_png((120, 20, 20)))
    assert r == pytest.approx(1.0)
    assert g < 0.3 and b < 0.3


def test_the_palette_lists_different_colours_strongest_first():
    palette = _palette(
        _striped_png((200, 30, 30), (30, 60, 200), (30, 180, 60), widths=(20, 10, 5))
    )
    assert len(palette) == 3
    red, blue, green = palette
    assert red[0] == pytest.approx(1.0)
    assert blue[2] == pytest.approx(1.0)
    assert green[1] == pytest.approx(1.0)


def test_shades_of_one_colour_are_one_palette_entry():
    # Red and an orange 36 degrees away: neighbours, not two colours.
    palette = _palette(_striped_png((200, 20, 20), (220, 140, 20), (128, 128, 128)))
    assert len(palette) == 1


def test_a_black_and_white_cover_has_no_colours():
    assert _palette(_png((128, 128, 128))) == ()


def test_an_off_white_cover_has_no_colours():
    # A tint the eye reads as white is not a colour, however far it is
    # brightened - the theme's accent stands in, as for the visualizer.
    assert _palette(_png((242, 246, 250))) == ()


def test_the_accent_is_the_colour_the_app_takes():
    r, g, b = picture_colours(_png((200, 30, 30))).accent
    assert r == pytest.approx(1.0)
    assert g == pytest.approx(b) and g < 0.3


@pytest.mark.parametrize(
    "colour",
    [(60, 40, 30), (128, 128, 128), (250, 250, 250)],
    ids=["dark brown photo", "grey", "white"],
)
def test_a_picture_the_app_keeps_the_theme_for_has_no_accent(colour):
    # The brown has a palette colour all the same: "palette" lights orange.
    assert picture_colours(_png(colour)).accent is None


def test_the_accent_leaves_out_what_is_see_through():
    from PIL import Image

    img = Image.new("RGBA", (40, 40), (30, 60, 200, 255))
    img.paste((200, 30, 30, 0), (0, 0, 30, 40))
    buf = io.BytesIO()
    img.save(buf, format="PNG")
    *_, b = picture_colours(buf.getvalue()).accent
    assert b == pytest.approx(1.0)


async def test_cover_colours_without_a_cover():
    assert await analysis.cover_colours(None) == NO_COLOURS


async def test_analysis_cache_runs_once_and_remembers_failures(monkeypatch):
    calls = []

    async def fake_decode(url):
        calls.append(url)
        return None if "bad" in url else _click_track(120, 10)

    monkeypatch.setattr(analysis, "_decode", fake_decode)
    cache = analysis.AnalysisCache()
    cache.request("a", "http://good")
    cache.request("a", "http://good")
    cache.request("b", "http://bad")
    for _ in range(100):
        if cache.has("a") and cache.has("b"):
            break
        await asyncio.sleep(0.02)
    assert calls == ["http://good", "http://bad"]
    assert cache.get("a") is not None
    assert cache.get("b") is None and cache.has("b")
    cache.request("b", "http://bad")
    await asyncio.sleep(0.05)
    assert calls == ["http://good", "http://bad"]


async def _settled(cache: analysis.AnalysisCache) -> None:
    for _ in range(100):
        if not cache._running:
            return
        await asyncio.sleep(0.01)


async def test_a_failed_decode_is_tried_again_later_a_few_times(monkeypatch):
    calls = []

    async def fake_decode(url):
        calls.append(url)

    monkeypatch.setattr(analysis, "_decode", fake_decode)
    cache = analysis.AnalysisCache()
    for _ in range(analysis._DECODE_ATTEMPTS + 2):
        cache.request("a", "http://flaky")
        await _settled(cache)
        cache.request("a", "http://flaky")  # too soon: no second decode
        await _settled(cache)
        cache._failed["a"] = (cache._failed["a"][0], 0.0)  # the wait is over
    assert len(calls) == analysis._DECODE_ATTEMPTS


async def test_a_decode_that_works_on_the_second_go_is_kept(monkeypatch):
    results = [None, _click_track(120, 10)]

    async def fake_decode(url):
        return results.pop(0)

    monkeypatch.setattr(analysis, "_decode", fake_decode)
    cache = analysis.AnalysisCache()
    cache.request("a", "http://flaky")
    await _settled(cache)
    cache._failed["a"] = (1, 0.0)
    cache.request("a", "http://flaky")
    await _settled(cache)
    assert cache.get("a") is not None
    assert "a" not in cache._failed


async def test_a_failing_analysis_is_not_tried_again(monkeypatch):
    calls = []

    async def fake_decode(url):
        calls.append(url)
        return _click_track(120, 10)

    def broken(samples):
        raise ValueError("no")

    monkeypatch.setattr(analysis, "_decode", fake_decode)
    monkeypatch.setattr(analysis, "analyse_samples_for_lights", broken)
    cache = analysis.AnalysisCache()
    cache.request("a", "http://x")
    await _settled(cache)
    cache._failed["a"] = (cache._failed["a"][0], 0.0)
    cache.request("a", "http://x")
    await _settled(cache)
    assert len(calls) == 1


async def test_only_the_start_of_a_long_song_is_decoded(monkeypatch):
    seen = []

    async def fake_exec(*args, **kwargs):
        seen.extend(args)
        raise OSError("no ffmpeg here")

    monkeypatch.setattr(analysis.asyncio, "create_subprocess_exec", fake_exec)
    assert await analysis._decode("http://music/long") is None
    assert "-t" in seen
    assert float(seen[seen.index("-t") + 1]) == analysis.MAX_ANALYSED_SECONDS


async def test_a_cover_that_cannot_be_fetched_is_worth_another_try(monkeypatch):
    real = httpx.AsyncClient

    def factory(**kwargs):
        kwargs.pop("follow_redirects", None)
        return real(transport=httpx.MockTransport(lambda r: httpx.Response(503)))

    monkeypatch.setattr(analysis.httpx, "AsyncClient", factory)
    assert await analysis.cover_colours("http://music/cover/c1") is None


# ── show ─────────────────────────────────────────────────────────────────


def _song(energy: float = 0.5) -> SongLights:
    """A beat every half second from the start, a bar every fourth."""
    beats = analysis.Beats(times=np.arange(0.0, 60.0, 0.5), downbeat=0, period=0.5)
    return SongLights(
        duration=60, beats=beats, energy=np.full(60 * analysis.ENERGY_RATE, energy, np.float32)
    )


def _level(rgb) -> float:
    return max(rgb)


@pytest.mark.parametrize("style", ["pulse", "party", "chase"])
def test_a_beat_that_is_not_heard_does_not_flash(style):
    silent = SongLights(
        duration=60,
        beats=_song().beats,
        energy=np.full(60 * analysis.ENERGY_RATE, 0.5, np.float32),
        hits=np.zeros(120, np.float32),
    )
    on_beat = show.frame(2.0, silent, (RED, BLUE), (LEFT, RIGHT), style)
    later = show.frame(2.45, silent, (RED, BLUE), (LEFT, RIGHT), style)
    for ch in (0, 1):
        assert _level(on_beat[ch]) == pytest.approx(_level(later[ch]), abs=0.02)


def test_party_colours_hold_while_no_beat_is_heard():
    hits = np.ones(120, np.float32)
    hits[8:16] = 0.0
    song = SongLights(
        duration=60,
        beats=_song().beats,
        energy=np.full(60 * analysis.ENERGY_RATE, 0.5, np.float32),
        hits=hits,
    )

    def colour_at(t):
        out = show.frame(t + 0.4, song, (RED, BLUE), (LEFT,), "party")[0]
        return "red" if out[0] > out[2] else "blue"

    assert colour_at(3.0) != colour_at(3.5)  # beats 6 and 7: heard, swapping
    assert {colour_at(4.0 + 0.5 * i) for i in range(8)} == {colour_at(3.5)}


def test_a_beat_flashes_and_fades_before_the_next():
    song = _song()
    on_beat = show.frame(0.5, song, (RED,), (LEFT,))[0]
    before_next = show.frame(0.95, song, (RED,), (LEFT,))[0]
    assert _level(on_beat) > _level(before_next) + 0.2


def test_the_downbeat_is_stronger_and_whiter():
    song = _song(energy=0.3)
    downbeat = show.frame(2.0, song, (RED,), (LEFT,))[0]
    other = show.frame(2.5, song, (RED,), (LEFT,))[0]
    assert _level(downbeat) >= _level(other)
    assert downbeat[1] > 0  # white mixed into pure red
    assert other[1] == 0


def test_louder_sections_are_brighter():
    quiet = show.frame(0.95, _song(energy=0.1), (RED,), (LEFT,))[0]
    loud = show.frame(0.95, _song(energy=1.0), (RED,), (LEFT,))[0]
    assert _level(loud) > _level(quiet)


def test_left_and_right_take_turns():
    song = _song()
    beat1 = show.frame(0.5, song, (RED,), (LEFT, RIGHT))
    beat2 = show.frame(1.0, song, (RED,), (LEFT, RIGHT))
    assert _level(beat1[1]) > _level(beat1[0])
    assert _level(beat2[0]) > _level(beat2[1])
    # Both sides on the downbeat.
    downbeat = show.frame(2.0, song, (RED,), (LEFT, RIGHT))
    assert _level(downbeat[0]) == pytest.approx(_level(downbeat[1]))


def test_lights_on_one_side_all_pulse():
    song = _song()
    other_left = hue.Channel(2, -0.2, 0, 0)
    beat1 = show.frame(0.5, song, (RED,), (LEFT, other_left))
    assert _level(beat1[0]) == pytest.approx(_level(beat1[2]))


def test_no_beat_follows_loudness_only():
    song = SongLights(duration=10, beats=None, energy=np.array([0.0, 1.0], np.float32))
    quiet = show.frame(0.0, song, (RED,), (LEFT,))[0]
    loud = show.frame(0.3, song, (RED,), (LEFT,))[0]
    assert _level(loud) > _level(quiet)
    # No flashing: steady within the same section.
    assert show.frame(0.26, song, (RED,), (LEFT,))[0] == loud


def test_waiting_for_the_analysis_shows_the_colour_steadily():
    a = show.frame(0.0, None, (RED,), (LEFT, RIGHT))
    b = show.frame(7.3, None, (RED,), (LEFT, RIGHT))
    assert a == b
    assert 0 < _level(a[0]) < 1


@pytest.mark.parametrize("style", show.STYLES)
def test_every_value_stays_in_range(style):
    song = _song(energy=1.0)
    for t in np.linspace(0, 10, 200):
        for rgb in show.frame(float(t), song, ((1.0, 1.0, 1.0),), (LEFT, RIGHT), style).values():
            assert all(0.0 <= c <= 1.0 for c in rgb)


def test_brightness_scales_everything():
    song = _song()
    full = show.frame(0.5, song, (RED,), (LEFT, RIGHT))
    half = show.frame(0.5, song, (RED,), (LEFT, RIGHT), brightness=0.5)
    for cid in full:
        assert _level(half[cid]) == pytest.approx(_level(full[cid]) / 2)


def test_a_palette_is_spread_over_the_lights_from_the_left():
    # Given right first, to show the order comes from the room, not the list.
    lights = show.frame(0.95, _song(), (RED, BLUE), (RIGHT, LEFT))
    assert lights[LEFT.channel_id][0] > 0 and lights[LEFT.channel_id][2] == 0
    assert lights[RIGHT.channel_id][2] > 0 and lights[RIGHT.channel_id][0] == 0


def test_calm_does_not_flash():
    song = _song(energy=0.5)
    levels = [_level(show.frame(t, song, (RED,), (LEFT,), "calm")[0]) for t in (0.5, 0.6, 0.95)]
    assert max(levels) == pytest.approx(min(levels))
    louder = show.frame(0.5, _song(energy=1.0), (RED,), (LEFT,), "calm")[0]
    assert _level(louder) > levels[0]


def test_calm_glides_between_the_palette_colours():
    song = _song()
    start = show.frame(0.0, song, (RED, BLUE), (LEFT,), "calm")[0]
    halfway = show.frame(4.0, song, (RED, BLUE), (LEFT,), "calm")[0]
    assert start[2] == 0
    assert halfway[0] > 0 and halfway[2] > 0


def test_party_swaps_colours_every_beat_and_whitens_the_downbeat():
    song = _song()
    beat1 = show.frame(0.5, song, (RED, BLUE), (LEFT, RIGHT), "party")
    beat2 = show.frame(1.0, song, (RED, BLUE), (LEFT, RIGHT), "party")
    assert (beat1[LEFT.channel_id][0] > 0) != (beat2[LEFT.channel_id][0] > 0)
    downbeat = show.frame(2.0, song, (RED,), (LEFT,), "party")[0]
    assert downbeat[1] > 0 and downbeat[2] > 0


def test_party_with_one_colour_still_has_two():
    song = _song()
    beat1 = show.frame(0.5, song, (RED,), (LEFT,), "party")[0]
    beat2 = show.frame(1.0, song, (RED,), (LEFT,), "party")[0]
    assert beat1.index(max(beat1)) != beat2.index(max(beat2))


def test_party_hits_harder_than_pulse():
    song = _song()

    def contrast(style):
        return _level(show.frame(0.5, song, (RED,), (LEFT,), style)[0]) - _level(
            show.frame(0.95, song, (RED,), (LEFT,), style)[0]
        )

    assert contrast("party") > contrast("pulse")


def _brightest(levels: dict[int, analysis.RGB]) -> int:
    return max(levels, key=lambda cid: _level(levels[cid]))


def test_the_chase_hands_on_left_to_right_one_light_per_beat():
    song = _song()
    middle = hue.Channel(2, 0.0, 0.0, 0.0)
    channels = (RIGHT, middle, LEFT)
    lit = [
        _brightest(show.frame(0.5 * b + 0.05, song, (RED,), channels, "chase")) for b in range(4)
    ]
    assert lit == [LEFT.channel_id, 2, RIGHT.channel_id, LEFT.channel_id]


def test_the_chase_stands_still_through_a_breakdown():
    hits = np.ones(120, np.float32)
    hits[4:12] = 0.0
    song = SongLights(
        duration=60,
        beats=_song().beats,
        energy=np.full(60 * analysis.ENERGY_RATE, 0.5, np.float32),
        hits=hits,
    )
    middle = hue.Channel(2, 0.0, 0.0, 0.0)
    channels = (LEFT, middle, RIGHT)
    order = [ch.channel_id for ch in channels]
    lit_before = order.index(_brightest(show.frame(1.55, song, (RED,), channels, "chase")))
    lit_after = order.index(_brightest(show.frame(6.05, song, (RED,), channels, "chase")))
    # Beats 4-11 were not heard: beat 12 takes the turn after beat 3's.
    assert lit_after == (lit_before + 1) % 3


def test_blend():
    assert show.blend((0, 0, 0), (1, 1, 1), 0.25) == (0.25, 0.25, 0.25)
    assert show.blend((0, 0, 0), (1, 1, 1), 3) == (1, 1, 1)


# ── config ───────────────────────────────────────────────────────────────


def test_config_round_trip_and_file_mode():
    assert not lights_config.get().paired
    cfg = _paired(lead_ms=120, style="party", colour_mode="fixed", fixed_colour="#ff0000")
    assert cfg.ready
    lights_config.reset_cache_for_tests()
    again = lights_config.get()
    assert again == cfg
    path = os.path.join(lights_config._DATA_DIR, lights_config._FILENAME)
    assert os.stat(path).st_mode & 0o777 == 0o600


def test_config_is_not_ready_without_an_area_or_switched_off():
    assert not _paired(area_id="").ready
    assert not _paired(enabled=False).ready


def test_forget_drops_everything():
    _paired()
    lights_config.forget()
    assert lights_config.get() == lights_config.LightsConfig()
    lights_config.reset_cache_for_tests()
    assert not lights_config.get().paired


def test_a_malformed_file_reads_as_unpaired():
    os.makedirs(lights_config._DATA_DIR, exist_ok=True)
    with open(os.path.join(lights_config._DATA_DIR, lights_config._FILENAME), "w") as f:
        f.write("[1, 2]")
    assert lights_config.get() == lights_config.LightsConfig()


def test_unknown_keys_in_the_file_are_ignored():
    os.makedirs(lights_config._DATA_DIR, exist_ok=True)
    with open(os.path.join(lights_config._DATA_DIR, lights_config._FILENAME), "w") as f:
        f.write('{"bridge_host": "h", "from_the_future": 1, "style": "chase"}')
    cfg = lights_config.get()
    assert cfg.bridge_host == "h"
    assert cfg.style == "chase"


def test_a_style_this_version_no_longer_has_falls_back_to_the_default():
    os.makedirs(lights_config._DATA_DIR, exist_ok=True)
    with open(os.path.join(lights_config._DATA_DIR, lights_config._FILENAME), "w") as f:
        f.write('{"bridge_host": "h", "style": "wave", "colour_mode": "disco", "brightness": 40}')
    cfg = lights_config.get()
    assert (cfg.style, cfg.colour_mode) == ("pulse", "palette")
    assert (cfg.bridge_host, cfg.brightness) == ("h", 40)


# ── controller: what to follow ───────────────────────────────────────────


class SonosDelivery:
    def __init__(self, target: str) -> None:
        self.target = target


@pytest.fixture
def sessions(reset_state):
    yield registry
    registry._sessions.clear()


def _casting(session_id: str, speaker: str, song_id: str = "song-1") -> SessionState:
    session = SessionState(session_id)
    st = session.state
    st.is_streaming = True
    st.current_track = Track(id=song_id, title="t", artist="a", duration=200)
    st.active_delivery = SonosDelivery(speaker)
    st.clock.start(10.0)
    registry._sessions[session_id] = session
    return session


def test_follows_a_cast_to_any_speaker(sessions):
    _paired()
    _casting("s1", "Kitchen")
    source = LightController().current_source()
    assert source is not None
    assert (source.session_id, source.song_id) == ("s1", "song-1")
    assert source.position == pytest.approx(10.0, abs=0.5)


def test_a_session_without_a_speaker_is_no_cast(sessions):
    _paired()
    _casting("s1", "Kitchen").state.active_delivery = None
    assert LightController().current_source() is None


def test_ignores_a_paused_cast_and_radio(sessions):
    _paired()
    paused = _casting("s1", "Living Room")
    paused.state.clock.pause(12.0)
    radio = _casting("s2", "Living Room")
    radio.state.radio_info = {"url": "http://station"}
    radio.state.current_track = None
    assert LightController().current_source() is None


def test_nothing_while_switched_off(sessions):
    _paired(enabled=False)
    _casting("s1", "Living Room")
    assert LightController().current_source() is None


def test_local_playback_counts_while_reported(sessions):
    _paired()
    c = LightController()
    c.report_local("phone", "song-9", 30.0, True)
    source = c.current_source()
    assert (source.session_id, source.song_id) == ("phone", "song-9")
    assert source.position == pytest.approx(30.0, abs=0.1)


def test_local_playback_paused_or_gone_quiet_does_not(sessions, monkeypatch):
    _paired()
    c = LightController()
    c.report_local("phone", "song-9", 30.0, False)
    assert c.current_source() is None
    c.report_local("phone", "song-9", 30.0, True)
    c._local["phone"].at -= LOCAL_REPORT_TTL + 1
    assert c.current_source() is None
    c.report_local("phone", "song-9", 30.0, True)
    c.forget_local("phone")
    assert c.current_source() is None


def test_two_computers_playing_do_not_take_turns(sessions):
    _paired()
    c = LightController()

    def followed_after(session_id, playing=True):
        c.report_local(session_id, f"song-{session_id}", 30.0, playing)
        return c.current_source().session_id

    assert followed_after("desk") == "desk"
    assert followed_after("laptop") == "desk"
    assert followed_after("phone") == "desk"
    assert followed_after("laptop") == "desk"
    # Of the two left the phone started last, whoever reported last.
    assert followed_after("desk", playing=False) == "phone"
    assert followed_after("laptop") == "phone"


def test_local_position_moves_on_between_reports(sessions):
    _paired()
    c = LightController()
    c.report_local("phone", "song-9", 30.0, True)
    c._local["phone"].at -= 2.0
    assert c.current_source().position == pytest.approx(32.0, abs=0.1)


def test_a_cast_wins_over_local_playback(sessions):
    _paired()
    _casting("s1", "Living Room")
    c = LightController()
    c.report_local("desk", "song-9", 30.0, True)
    assert c.current_source().session_id == "s1"


def test_of_two_casts_the_newer_one(sessions):
    _paired()
    older = _casting("s1", "Living Room", "old")
    older.state.clock.play_start_time -= 60
    _casting("s2", "Kitchen", "new")
    assert LightController().current_source().song_id == "new"


# ── controller: the stream ───────────────────────────────────────────────


class FakeStream:
    instances: ClassVar[list[FakeStream]] = []
    fail_handshake = False
    fail_send = False

    def __init__(self, host, identity, key, port=hue.STREAM_PORT):
        self.sent: list[bytes] = []
        self.closed = False
        FakeStream.instances.append(self)

    def handshake(self, timeout=5.0):
        if FakeStream.fail_handshake:
            raise hue.HueError("no answer")

    def send(self, payload):
        if FakeStream.fail_send:
            raise ConnectionRefusedError("bridge gone")
        self.sent.append(payload)

    def close(self):
        self.closed = True


@pytest.fixture
def fake_bridge(monkeypatch):
    FakeStream.instances = []
    FakeStream.fail_handshake = False
    FakeStream.fail_send = False
    calls: list[tuple[str, bool]] = []

    async def get_area(bridge, pairing, area_id):
        return hue.Area(area_id, "Office", (LEFT, RIGHT), False)

    async def set_streaming(bridge, pairing, area_id, on):
        calls.append((area_id, on))

    monkeypatch.setattr(hue, "get_area", get_area)
    monkeypatch.setattr(hue, "set_streaming", set_streaming)
    monkeypatch.setattr(hue, "DtlsStream", FakeStream)
    return calls


async def test_streams_while_there_is_something_to_follow(sessions, fake_bridge):
    _paired()
    c = LightController()
    c._song_meta["song-9"] = ("", None)  # skip the lookup
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    assert c.streaming
    assert fake_bridge == [(AREA, True)]
    await asyncio.sleep(0.1)
    sent = FakeStream.instances[0].sent
    assert len(sent) >= 3
    assert sent[0][16:52] == AREA.encode()
    await c.stop()
    assert FakeStream.instances[0].closed
    assert fake_bridge[-1] == (AREA, False)


async def test_keeps_streaming_through_a_short_gap_then_stops(sessions, fake_bridge, monkeypatch):
    _paired()
    c = LightController()
    c._song_meta["song-9"] = ("", None)
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    c.report_local("desk", "song-9", 5.0, False)
    await c._tick()
    assert c.streaming
    c._last_seen_source -= 10
    await c._tick()
    assert not c.streaming
    assert fake_bridge[-1] == (AREA, False)
    await c.stop()


async def test_a_failed_start_waits_before_trying_again(sessions, fake_bridge):
    _paired()
    FakeStream.fail_handshake = True
    c = LightController()
    c._song_meta["song-9"] = ("", None)
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    assert not c.streaming
    assert c.last_error
    # The area was handed back after the failed handshake.
    assert fake_bridge == [(AREA, True), (AREA, False)]
    await c._tick()
    assert len(FakeStream.instances) == 1
    FakeStream.fail_handshake = False
    c._retry_after = 0
    await c._tick()
    assert c.streaming
    assert c.last_error is None
    await c.stop()


async def test_a_changed_setting_does_not_wait_out_a_failed_start(sessions, fake_bridge):
    _paired()
    FakeStream.fail_handshake = True
    c = LightController()
    c._song_meta["song-9"] = ("", None)
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    assert not c.streaming
    FakeStream.fail_handshake = False
    lights_config.update(area_id="other-area")
    c.retry_now()
    await c._tick()
    assert c.streaming
    await c.stop()


async def test_a_dead_render_loop_hands_the_area_back_and_starts_again(sessions, fake_bridge):
    _paired()
    c = LightController()
    c._song_meta["song-9"] = ("", None)
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    FakeStream.fail_send = True
    await asyncio.sleep(0.05)
    await c._tick()
    assert not c.streaming
    assert c.last_error
    assert fake_bridge[-1] == (AREA, False)
    FakeStream.fail_send = False
    c._retry_after = 0
    await c._tick()
    assert c.streaming
    assert len(FakeStream.instances) == 2
    await c.stop()


async def test_switching_off_stops_the_stream(sessions, fake_bridge):
    _paired()
    c = LightController()
    c._song_meta["song-9"] = ("", None)
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    lights_config.update(enabled=False)
    await c._tick()
    assert not c.streaming
    await c.stop()


async def test_a_new_area_restarts_the_stream_there(sessions, fake_bridge):
    _paired()
    c = LightController()
    c._song_meta["song-9"] = ("", None)
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    lights_config.update(area_id="other-area")
    await c._tick()
    assert fake_bridge == [(AREA, True), (AREA, False), ("other-area", True)]
    await c.stop()


def test_frame_uses_the_song_position_plus_the_lead(sessions):
    _paired(lead_ms=100)
    c = LightController()
    c._channels = (LEFT,)
    c._palette = (RED,)
    c._covers["s"] = PictureColours((RED,))
    c._analysis._done["s"] = _song()
    now = time.monotonic()
    # 0.4 s in plus 0.1 s lead lands on the beat at 0.5.
    c._source, c._source_at = Source("x", "s", 0.4), now
    on_beat = c._frame(now)[0]
    c._source, c._source_at = Source("x", "s", 0.3), now
    before = c._frame(now)[0]
    assert _level(on_beat) > _level(before)


async def test_resolve_finds_stream_and_colour(sessions, monkeypatch):
    session = SessionState("s1")
    registry._sessions["s1"] = session

    class Media:
        def get_stream_url(self, song_id):
            return f"http://music/{song_id}"

        def get_track(self, song_id):
            return Track(id=song_id, title="t", artist="a", duration=1, cover_art_id="c1")

        def get_cover_art_url(self, cover_id, internal=False, size=300):
            assert internal
            return f"http://music/cover/{cover_id}"

    session.media = Media()

    async def colours(url):
        assert url == "http://music/cover/c1"
        return PictureColours((RED, BLUE))

    monkeypatch.setattr("lights.controller.cover_colours", colours)
    c = LightController()
    await c._resolve(Source("s1", "song-1", 0.0))
    assert c._song_meta["song-1"] == ("http://music/song-1", "http://music/cover/c1")
    assert c._covers["song-1"] == PictureColours((RED, BLUE))


class _Media:
    def __init__(self, fail_times: int = 0):
        self.fail_times = fail_times
        self.lookups = 0

    def get_stream_url(self, song_id):
        self.lookups += 1
        if self.lookups <= self.fail_times:
            raise ConnectionError("server away")
        return f"http://music/{song_id}"

    def get_track(self, song_id):
        return Track(id=song_id, title="t", artist="a", duration=1, cover_art_id="c1")

    def get_cover_art_url(self, cover_id, internal=False, size=300):
        return f"http://music/cover/{cover_id}"


async def _resolved(c: LightController, song_id: str) -> None:
    for _ in range(100):
        await asyncio.sleep(0.01)
        if song_id not in c._song_meta_pending:
            return


async def test_a_failed_lookup_is_tried_again_after_a_while(sessions, monkeypatch):
    _paired()
    session = SessionState("s1")
    registry._sessions["s1"] = session
    session.media = _Media(fail_times=1)

    async def colours(url):
        return PictureColours((RED,))

    monkeypatch.setattr("lights.controller.cover_colours", colours)
    c = LightController()
    source = Source("s1", "song-1", 0.0)
    c._prepare(source)
    await _resolved(c, "song-1")
    assert "song-1" not in c._song_meta
    c._prepare(source)  # too soon
    await _resolved(c, "song-1")
    assert session.media.lookups == 1
    c._lookup_retry["song-1"] = 0.0
    c._prepare(source)
    await _resolved(c, "song-1")
    assert c._song_meta["song-1"] == ("http://music/song-1", "http://music/cover/c1")
    assert c._covers["song-1"] == PictureColours((RED,))
    c._analysis.cancel_all()


async def test_a_missing_cover_does_not_hold_back_the_beat(sessions, monkeypatch):
    _paired()
    session = SessionState("s1")
    registry._sessions["s1"] = session
    session.media = _Media()
    answers = [None, PictureColours((BLUE,))]

    async def colours(url):
        return answers.pop(0)

    requested = []
    monkeypatch.setattr("lights.controller.cover_colours", colours)
    c = LightController()
    monkeypatch.setattr(c._analysis, "request", lambda song_id, url: requested.append(url))
    source = Source("s1", "song-1", 0.0)
    c._prepare(source)
    await _resolved(c, "song-1")
    assert "song-1" not in c._covers
    c._prepare(source)
    # The stream is known, so the analysis goes ahead without the colour.
    assert requested == ["http://music/song-1"]
    c._lookup_retry["song-1"] = 0.0
    c._prepare(source)
    await _resolved(c, "song-1")
    assert c._covers["song-1"] == PictureColours((BLUE,))
    assert session.media.lookups == 1  # only the cover was fetched again


async def test_the_preview_sets_an_analysis_going_and_then_has_it(sessions, monkeypatch):
    _paired()
    session = SessionState("s1")
    registry._sessions["s1"] = session
    session.media = _Media()

    async def colours(url):
        return PictureColours((RED,))

    requested = []
    monkeypatch.setattr("lights.controller.cover_colours", colours)
    c = LightController()
    monkeypatch.setattr(c._analysis, "request", lambda song_id, url: requested.append(url))
    assert c.preview_song("s1", "song-1") == ("pending", None)
    await _resolved(c, "song-1")
    assert c.preview_song("s1", "song-1") == ("pending", None)
    assert requested[-1] == "http://music/song-1"
    song = SongLights(duration=1.0, beats=None, energy=np.ones(4, np.float32))
    c._analysis._done["song-1"] = song
    assert c.preview_song("s1", "song-1") == ("ready", song)
    c._analysis._done["song-2"] = None
    assert c.preview_song("s1", "song-2") == ("failed", None)


async def test_the_dialog_sees_the_picture_of_the_last_song_followed(sessions, fake_bridge):
    _paired()
    c = LightController()
    assert c.picture is None
    c._song_meta["song-9"] = ("", None)
    c._cover_art_ids["song-9"] = "al-1"
    c._covers["song-9"] = PictureColours((RED, BLUE))
    c.report_local("desk", "song-9", 5.0, True)
    await c._tick()
    c.forget_local("desk")
    await c._tick()
    # Still there after the song stopped.
    assert c.picture == {
        "source": "cover",
        "url": None,
        "cover_art_id": "al-1",
        "colours": ["#ff0000", "#0000ff"],
        "accent": None,
    }
    await c.stop()


def test_the_dialog_sees_the_picture_of_the_song_playing_with_the_lights_off(monkeypatch):
    c = LightController()
    c._last_song_id = "followed-before"
    c._covers["followed-before"] = PictureColours((RED,))
    c._covers["now"] = PictureColours((BLUE,))
    c._pictures["now"] = PICTURE
    c._picture_colours[PICTURE] = PictureColours((GREEN,))
    picture = c.picture_for("desk", "now")
    assert picture["url"] == PICTURE
    assert picture["colours"] == ["#00ff00"]


def test_the_dialog_sets_the_colours_of_a_song_not_seen_yet_going(monkeypatch):
    c = LightController()
    prepared = []
    monkeypatch.setattr(c, "_prepare", lambda source: prepared.append(source))
    assert c.picture_for("desk", "new") is None
    assert prepared == [Source("desk", "new", 0.0)]
    # Known: nothing more to set going.
    c._covers["new"] = PictureColours((RED,))
    c.picture_for("desk", "new")
    assert len(prepared) == 1


def test_the_dialog_sees_the_artist_picture_and_a_colourless_one():
    c = LightController()
    c._last_song_id = "s"
    c._covers["s"] = PictureColours((RED,))
    c._pictures["s"] = PICTURE
    c._picture_colours[PICTURE] = PictureColours(())
    assert c.picture == {
        "source": "artist",
        "url": PICTURE,
        "cover_art_id": None,
        "colours": [],
        "accent": None,
    }
    # While the picture is still being looked at, the cover's colours show.
    c._picture_colours[PICTURE] = None
    assert c.picture["source"] == "cover"


GREEN = (0.0, 1.0, 0.0)
PICTURE = "https://assets.fanart.tv/fanart/music/x/artistbackground/a.jpg"


async def _picture_loaded(c: LightController, url: str) -> None:
    for _ in range(100):
        if c._picture_colours.get(url) is not None:
            return
        await asyncio.sleep(0.01)


async def test_an_artist_picture_in_the_foreground_gives_the_colours(sessions, monkeypatch):
    async def colours(url):
        assert url == PICTURE
        return PictureColours((GREEN,))

    monkeypatch.setattr("lights.controller.fanart_colours", colours)
    c = LightController()
    c._covers["s"] = PictureColours((RED, BLUE))
    assert c._palette_of("s").palette == (RED, BLUE)
    c.set_picture("s", PICTURE)
    await _picture_loaded(c, PICTURE)
    assert c._palette_of("s").palette == (GREEN,)
    # Another song keeps its own cover.
    c._covers["t"] = PictureColours((BLUE,))
    assert c._palette_of("t").palette == (BLUE,)
    # Back to the cover when the app shows it again.
    c.set_picture("s", None)
    assert c._palette_of("s").palette == (RED, BLUE)


def test_the_show_fades_towards_the_pictures_colours(sessions):
    _paired()
    c = LightController()
    c._channels = (LEFT,)
    c._palette = (RED,)
    c._covers["s"] = PictureColours((BLUE,))
    c._pictures["s"] = PICTURE
    c._picture_colours[PICTURE] = PictureColours((GREEN,))
    c._source, c._source_at = Source("x", "s", 0.0), time.monotonic()
    c._frame(time.monotonic())
    ((_, g, b),) = c._palette
    assert g > 0 and b == 0


async def test_a_picture_that_cannot_be_had_leaves_the_cover(sessions, monkeypatch):
    async def colours(url):
        return None

    monkeypatch.setattr("lights.controller.fanart_colours", colours)
    c = LightController()
    c._covers["s"] = PictureColours((RED,))
    c.set_picture("s", PICTURE)
    await asyncio.sleep(0.02)
    assert c._palette_of("s").palette == (RED,)


async def test_a_picture_is_looked_at_once(sessions, monkeypatch):
    calls = []

    async def colours(url):
        calls.append(url)
        return PictureColours((GREEN,))

    monkeypatch.setattr("lights.controller.fanart_colours", colours)
    c = LightController()
    c.set_picture("s", PICTURE)
    c.set_picture("t", PICTURE)
    await _picture_loaded(c, PICTURE)
    c.set_picture("s", PICTURE)
    await asyncio.sleep(0.02)
    assert calls == [PICTURE]


async def test_fanart_colours_come_from_connects_image_store(monkeypatch):
    from core import fanart

    monkeypatch.setattr(fanart, "get_cached_image", lambda url: _png((20, 160, 20)))
    ((r, g, _),) = (await analysis.fanart_colours(PICTURE)).palette
    assert g == pytest.approx(1.0) and r < 0.3


async def test_fanart_colours_fetch_what_is_not_stored_yet(monkeypatch):
    from core import fanart

    stored = {}

    async def fetch(url):
        return _png((20, 20, 160)), "image/png"

    monkeypatch.setattr(fanart, "get_cached_image", lambda url: None)
    monkeypatch.setattr(fanart, "fetch_image", fetch)
    monkeypatch.setattr(fanart, "store_image", lambda url, data: stored.update({url: data}))
    ((*_, b),) = (await analysis.fanart_colours(PICTURE)).palette
    assert b == pytest.approx(1.0)
    assert PICTURE in stored


def test_hex_round_trip():
    assert to_hex((1.0, 0.5, 0.0)) == "#ff8000"
    assert hex_colour("#ff8000") == pytest.approx((1.0, 128 / 255, 0.0))
    assert to_hex(hex_colour("nonsense")) == lights_config.DEFAULT_THEME_COLOUR


def test_the_settings_pick_the_colours():
    picture = PictureColours((RED, BLUE), accent=GREEN)
    assert palette_for(_paired(colour_mode="palette"), picture) == (RED, BLUE)
    assert palette_for(_paired(colour_mode="fixed", fixed_colour="#0000ff"), picture) == (BLUE,)
    theme = _paired(colour_mode="theme", theme_colour="#0000ff", theme_follows_picture=False)
    assert palette_for(theme, picture) == (BLUE,)


def test_a_theme_that_follows_the_picture_takes_the_apps_accent_for_it():
    cfg = _paired(colour_mode="theme", theme_colour="#00ff00", theme_follows_picture=True)
    assert palette_for(cfg, PictureColours((BLUE, RED), accent=RED)) == (RED,)
    # Colours in it, but none the app would take: the theme's.
    assert palette_for(cfg, PictureColours((BLUE, RED))) == (GREEN,)


@pytest.mark.parametrize(
    "picture", [None, NO_COLOURS], ids=["not looked at yet", "black and white"]
)
def test_a_picture_without_colours_gives_the_theme_colour(picture):
    cfg = _paired(colour_mode="palette", theme_colour="#00ff00")
    assert palette_for(cfg, picture) == (GREEN,)
    following = _paired(colour_mode="theme", theme_colour="#00ff00", theme_follows_picture=True)
    assert palette_for(following, picture) == (GREEN,)
    rotate = _paired(colour_mode="rotate", theme_colour="#00ff00")
    assert palette_for(rotate, picture, 3)[0] == pytest.approx(GREEN)


def test_rotation_gives_every_light_its_own_colour_and_turns():
    cfg = _paired(colour_mode="rotate")
    three = palette_for(cfg, PictureColours((RED,)), 3, 0.0)
    assert len(three) == 3
    # Starts at the picture's colour, the others a third of the wheel on.
    assert three[0] == pytest.approx(RED)
    assert three[1] == pytest.approx(GREEN)
    assert three[2] == pytest.approx(BLUE)
    # A third of the way round later, each light has the next one's colour.
    later = palette_for(cfg, PictureColours((RED,)), 3, 1 / 3)
    assert later[0] == pytest.approx(GREEN)
    assert later[2] == pytest.approx(RED)


def _rotating(hits: np.ndarray | None) -> LightController:
    _paired(colour_mode="rotate", lead_ms=0)
    c = LightController()
    c._channels = (LEFT, RIGHT)
    c._covers["s"] = PictureColours((RED,))
    song = _song()
    c._analysis._done["s"] = SongLights(
        duration=song.duration, beats=song.beats, energy=song.energy, hits=hits
    )
    return c


def _turn_after(c: LightController, seconds: float) -> float:
    now = time.monotonic()
    for t in np.arange(0.0, seconds, 0.1):
        c._source, c._source_at = Source("x", "s", float(t)), now
        c._frame(now)
    return c._turn


def test_the_rotation_turns_with_the_beats_heard(sessions):
    c = _rotating(np.ones(120, np.float32))
    # 16 beats at 120 BPM.
    assert _turn_after(c, 8.0) == pytest.approx(16 / ROTATION_BEATS, abs=1 / ROTATION_BEATS)


def test_the_rotation_stands_still_without_a_beat(sessions):
    assert _turn_after(_rotating(np.zeros(120, np.float32)), 8.0) == 0.0
    no_song = _rotating(None)
    no_song._analysis._done.pop("s")
    assert _turn_after(no_song, 8.0) == 0.0


def test_a_new_song_starts_counting_without_a_jump(sessions):
    c = _rotating(np.ones(120, np.float32))
    _turn_after(c, 8.0)
    before = c._turn
    c._analysis._done["t"] = c._analysis._done["s"]
    now = time.monotonic()
    # 30 s into the next song: nothing heard there yet as far as the
    # rotation knows, so it does not leap 60 beats on.
    c._source, c._source_at = Source("x", "t", 30.0), now
    c._frame(now)
    assert c._turn == before


def test_a_seek_back_does_not_turn_the_rotation_back(sessions):
    c = _rotating(np.ones(120, np.float32))
    _turn_after(c, 8.0)
    before = c._turn
    now = time.monotonic()
    c._source, c._source_at = Source("x", "s", 1.0), now
    c._frame(now)
    assert c._turn == before


def test_a_new_palette_fades_in(sessions):
    _paired(colour_mode="palette")
    c = LightController()
    c._channels = (LEFT, RIGHT)
    c._palette = (RED,)
    c._covers["s"] = PictureColours((BLUE, BLUE))
    c._source, c._source_at = Source("x", "s", 0.0), time.monotonic()
    c._frame(time.monotonic())
    assert len(c._palette) == 2
    assert 0 < c._palette[1][2] < 1 and c._palette[1][0] > 0


# ── routes ───────────────────────────────────────────────────────────────


def test_get_unpaired(client):
    body = client.get("/lights").json()
    assert body["paired"] is False
    assert body["areas"] is None


def test_get_paired_lists_the_areas(client, monkeypatch):
    _paired()

    async def list_areas(bridge, pairing):
        assert bridge.bridge_id == "001788fffe000001"
        return [hue.Area(AREA, "Office", (LEFT, RIGHT), False)]

    monkeypatch.setattr(hue, "list_areas", list_areas)
    body = client.get("/lights").json()
    assert body["reachable"] is True
    assert body["areas"] == [{"id": AREA, "name": "Office", "lights": 2}]
    assert body["style"] == "pulse" and body["colour_mode"] == "palette"
    assert body["theme_colour"] == lights_config.DEFAULT_THEME_COLOUR
    # Never the keys.
    assert "clientkey" not in str(body) and "user" not in body


def test_get_with_the_bridge_away(client, monkeypatch):
    _paired()

    async def list_areas(bridge, pairing):
        raise hue.HueError("timeout")

    monkeypatch.setattr(hue, "list_areas", list_areas)
    body = client.get("/lights").json()
    assert body["paired"] is True
    assert body["reachable"] is False


def test_pair_stores_a_new_pairing_and_drops_old_choices(client, monkeypatch):
    _paired(area_id="old-area", style="chase")
    attempts = []

    async def identify(host):
        return hue.Bridge(host, "001788fffe000002")

    async def pair(bridge, name):
        attempts.append(1)
        if len(attempts) < 2:
            raise hue.LinkButtonNotPressedError()
        return hue.Pairing("u2", "CD" * 16, "app-2")

    async def list_areas(bridge, pairing):
        return []

    monkeypatch.setattr(hue, "identify", identify)
    monkeypatch.setattr(hue, "pair", pair)
    monkeypatch.setattr(hue, "list_areas", list_areas)
    monkeypatch.setattr("routes.lights._PAIR_POLL_SECONDS", 0.01)
    body = client.post("/lights/pair", json={"host": "10.0.0.9"}).json()
    assert body["paired"] is True
    assert body["area_id"] is None
    assert body["style"] == "pulse"
    cfg = lights_config.get()
    assert (cfg.bridge_host, cfg.bridge_id, cfg.app_id) == ("10.0.0.9", "001788fffe000002", "app-2")


def test_pair_times_out_without_the_button(client, monkeypatch):
    async def identify(host):
        return hue.Bridge(host, "id")

    async def pair(bridge, name):
        raise hue.LinkButtonNotPressedError()

    monkeypatch.setattr(hue, "identify", identify)
    monkeypatch.setattr(hue, "pair", pair)
    monkeypatch.setattr("routes.lights.PAIR_WAIT_SECONDS", 0.05)
    monkeypatch.setattr("routes.lights._PAIR_POLL_SECONDS", 0.01)
    reply = client.post("/lights/pair", json={"host": "10.0.0.9"})
    assert reply.status_code == 408
    assert reply.json()["detail"] == "link_button"
    assert not lights_config.get().paired


def test_pair_with_no_bridge_there(client, monkeypatch):
    async def identify(host):
        raise hue.HueError("nothing")

    monkeypatch.setattr(hue, "identify", identify)
    reply = client.post("/lights/pair", json={"host": "10.0.0.9"})
    assert reply.status_code == 404


def test_update_needs_a_pairing(client):
    assert client.put("/lights", json={"enabled": True}).status_code == 409


def test_update_stores_the_choices(client, monkeypatch):
    _paired(enabled=False)

    async def list_areas(bridge, pairing):
        return []

    monkeypatch.setattr(hue, "list_areas", list_areas)
    body = client.put(
        "/lights",
        json={
            "enabled": True,
            "lead_ms": 150,
            "area_id": AREA,
            "style": "calm",
            "colour_mode": "fixed",
            "fixed_colour": "#FF8800",
            "brightness": 60,
        },
    ).json()
    assert body["enabled"] is True
    assert body["lead_ms"] == 150
    assert (body["style"], body["colour_mode"]) == ("calm", "fixed")
    assert body["fixed_colour"] == "#ff8800"
    assert body["brightness"] == 60
    cfg = lights_config.get()
    assert (cfg.area_id, cfg.style, cfg.brightness) == (AREA, "calm", 60)


@pytest.mark.parametrize("area_id", ["x", "../light/abc", AREA + "0", AREA.upper()])
def test_an_area_id_has_to_look_like_the_bridges(client, area_id):
    _paired()
    assert client.put("/lights", json={"area_id": area_id}).status_code == 422
    assert lights_config.get().area_id == AREA


def test_an_app_reports_its_theme_colour(client, monkeypatch):
    _paired()
    monkeypatch.setattr(hue, "list_areas", _no_areas)
    body = client.put("/lights", json={"theme_colour": "#2FE08B"}).json()
    assert body["theme_colour"] == "#2fe08b"
    assert client.put("/lights", json={"theme_colour": "teal"}).status_code == 422
    assert (
        client.put("/lights", json={"theme_follows_picture": False}).json()["theme_follows_picture"]
        is False
    )


def test_rotate_is_a_colour_mode(client, monkeypatch):
    _paired()
    monkeypatch.setattr(hue, "list_areas", _no_areas)
    assert client.put("/lights", json={"colour_mode": "rotate"}).json()["colour_mode"] == "rotate"


def test_an_update_leaves_what_it_does_not_name(client, monkeypatch):
    _paired(style="chase", brightness=40)
    monkeypatch.setattr(hue, "list_areas", _no_areas)
    client.put("/lights", json={"enabled": False})
    cfg = lights_config.get()
    assert (cfg.style, cfg.brightness, cfg.enabled) == ("chase", 40, False)


async def _no_areas(bridge, pairing):
    return []


@pytest.mark.parametrize(
    "change",
    [
        {"lead_ms": 99999},
        {"style": "strobe"},
        {"colour_mode": "rainbow"},
        {"fixed_colour": "red"},
        {"fixed_colour": "#12345"},
        {"brightness": 5},
        {"brightness": 101},
    ],
)
def test_update_rejects_values_out_of_range(client, change):
    _paired()
    assert client.put("/lights", json=change).status_code == 422


def test_forget(client):
    _paired()
    assert client.delete("/lights").json() == {"paired": False}
    assert not lights_config.get().paired


def test_local_reports_reach_the_controller(client, monkeypatch):
    from lights.controller import controller

    seen = []
    monkeypatch.setattr(controller, "report_local", lambda *a: seen.append(a))
    monkeypatch.setattr(controller, "forget_local", lambda *a: seen.append(("forget", *a)))
    assert (
        client.post("/lights/local", json={"song_id": "s", "position": 3.5, "playing": True})
    ).status_code == 204
    assert client.delete("/lights/local").status_code == 204
    assert seen[0][1:] == ("s", 3.5, True)
    assert seen[1][0] == "forget"


def test_picture_reports_reach_the_controller(client, monkeypatch):
    from lights.controller import controller

    seen = []
    monkeypatch.setattr(controller, "set_picture", lambda *a: seen.append(a))
    assert client.put("/lights/picture", json={"song_id": "s", "url": PICTURE}).status_code == 204
    assert client.put("/lights/picture", json={"song_id": "s", "url": None}).status_code == 204
    assert seen == [("s", PICTURE), ("s", None)]


def test_the_picture_can_be_asked_for_on_its_own(client, monkeypatch):
    from lights.controller import LightController

    shown = {"source": "cover", "url": None, "cover_art_id": "al-1", "colours": ["#ff0000"]}
    monkeypatch.setattr(LightController, "picture", property(lambda self: shown))
    assert client.get("/lights/picture").json() == {"picture": shown}


def test_the_picture_of_the_song_playing_in_the_app_can_be_asked_for(client, monkeypatch):
    from lights.controller import controller

    asked = []
    shown = {"source": "cover", "url": None, "cover_art_id": "al-2", "colours": []}
    monkeypatch.setattr(controller, "picture_for", lambda *a: asked.append(a) or shown)
    body = client.get("/lights/picture", params={"song_id": "s2"}).json()
    assert body == {"picture": shown}
    assert asked[0][1] == "s2"


def test_a_picture_report_takes_only_fanart_images(client, monkeypatch):
    from lights.controller import controller

    monkeypatch.setattr(controller, "set_picture", lambda *a: pytest.fail("should not be set"))
    for url in ("https://example.com/a.jpg", "http://assets.fanart.tv/a.jpg", "file:///etc/x"):
        reply = client.put("/lights/picture", json={"song_id": "s", "url": url})
        assert reply.status_code == 422


def test_the_preview_gets_the_songs_beats_and_loudness(client, monkeypatch):
    from lights.controller import controller

    song = SongLights(
        duration=2.0,
        beats=analysis.Beats(times=np.array([0.5, 1.0, 1.5]), downbeat=1, period=0.5),
        energy=np.array([0.25, 1.0], np.float32),
        hits=np.array([1.0, 0.2, 0.9], np.float32),
    )
    asked = []
    monkeypatch.setattr(controller, "preview_song", lambda *a: asked.append(a) or ("ready", song))
    # Milkdrop follows the beats with no bridge set up.
    body = client.get("/lights/analysis", params={"song_id": "s"}).json()
    assert asked[0][1] == "s"
    assert body["status"] == "ready"
    assert body["beats"] == {"times": [0.5, 1.0, 1.5], "downbeat": 1, "period": 0.5}
    assert body["energy"] == [0.25, 1.0]
    assert body["hits"] == [1.0, 0.2, 0.9]
    assert body["energy_rate"] == analysis.ENERGY_RATE
    assert body["heard_from"] == analysis.HEARD
    assert body["rest_rate"] == analysis.REST_RATE
    assert body["lull"] is None
    assert body["swell"] is None

    monkeypatch.setattr(controller, "preview_song", lambda *a: ("pending", None))
    assert client.get("/lights/analysis", params={"song_id": "s"}).json() == {"status": "pending"}


def test_local_report_rejects_a_negative_position(client):
    reply = client.post("/lights/local", json={"song_id": "s", "position": -1, "playing": True})
    assert reply.status_code == 422


def test_the_routes_need_the_token(monkeypatch):
    from fastapi.testclient import TestClient

    from main import app

    with TestClient(app) as c:
        assert c.get("/lights").status_code == 401


# ── bridge discovery for the app's button ────────────────────────────────


def test_the_first_look_waits_for_the_search_then_answers_from_memory(client, monkeypatch):
    calls = []

    async def discover(timeout=4.0):
        calls.append(1)
        return [hue.Bridge("10.0.0.2", "001788fffe000001")]

    monkeypatch.setattr(hue, "discover", discover)
    assert client.get("/lights").json()["found"] == [{"host": "10.0.0.2", "id": "001788fffe000001"}]
    assert client.get("/lights").json()["found"][0]["host"] == "10.0.0.2"
    assert len(calls) == 1


def test_an_old_list_is_refreshed_in_the_background(client, monkeypatch):
    from routes import lights as lights_routes

    found = [[], [hue.Bridge("10.0.0.3", "id3")]]

    async def discover(timeout=4.0):
        return found.pop(0)

    monkeypatch.setattr(hue, "discover", discover)
    assert client.get("/lights").json()["found"] == []
    lights_routes._found_at -= lights_routes.DISCOVERY_MAX_AGE_SECONDS + 1
    # Answers with what it had, and looks again meanwhile.
    assert client.get("/lights").json()["found"] == []
    for _ in range(50):
        if client.get("/lights").json()["found"]:
            break
        time.sleep(0.02)
    assert client.get("/lights").json()["found"][0]["host"] == "10.0.0.3"


def test_a_paired_installation_does_not_search(client, monkeypatch):
    _paired()

    async def discover(timeout=4.0):
        raise AssertionError("searched")

    async def list_areas(bridge, pairing):
        return []

    monkeypatch.setattr(hue, "discover", discover)
    monkeypatch.setattr(hue, "list_areas", list_areas)
    assert client.get("/lights").json()["found"] == []


def test_a_failed_search_counts_as_none_found(client, monkeypatch):
    async def discover(timeout=4.0):
        raise OSError("no multicast here")

    monkeypatch.setattr(hue, "discover", discover)
    assert client.get("/lights").json()["found"] == []


async def test_a_song_waiting_in_the_import_folder_is_known_to_no_server(monkeypatch):
    from core import import_songs
    from lights.controller import _look_up

    monkeypatch.setattr(import_songs, "stream_url", lambda media, id: f"http://library/{id}")
    session = SessionState("s1")
    session.media = None  # not asked for a track or a cover
    assert await _look_up(session, "import:a") == ("http://library/import:a", None, None)
