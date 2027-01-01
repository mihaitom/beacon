"""Tests for playback endpoints: /play, /stop, /pause, /resume, /status."""

import asyncio
import contextlib
import logging
import time
from unittest.mock import AsyncMock, patch

import pytest

from core.cast_position import (
    ORPHANED_TRACK_GRACE_SECONDS,
    PROVISIONAL_STARTUP_DELAY,
    apply_position_offset,
    finish_orphaned_track,
    resync_position_once,
    resync_position_periodically,
    start_position_sync,
)
from core.claims import claims
from core.playback_clock import POSITION_RESYNC_THRESHOLD
from core.radio_position import RadioPositionTracker
from core.session import build_status_dict, compute_position, mark_interrupted
from core.state import StreamConnection, stream_url
from core.stream_format import ProbedStream, content_type_from_extension
from core.streamer import FALLBACK_FORMAT, OutputFormat
from delivery import (
    AirPlayDelivery,
    BaseDelivery,
    ChromecastDelivery,
    DeliveryManager,
    SonosDelivery,
)
from media import SubsonicClient, Track
from routes.playback import QUEUE_TOPUP_DEDUP_WINDOW

# ── /status ──────────────────────────────────────────────────────────────────


def test_status_initial(client):
    r = client.get("/status")
    assert r.status_code == 200
    body = r.json()
    assert body["streaming"] is False
    assert body["paused"] is False
    assert body["targets"] == []
    assert body["current_song"] is None
    assert body["total_songs"] == 0


def test_status_reflects_state(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.is_paused = True
    r = client.get("/status")
    body = r.json()
    assert body["streaming"] is True
    assert body["paused"] is True


def test_status_reports_stream_info_default(client):
    """Nothing has ever been dispatched — current_output_format is still the
    FALLBACK_FORMAT default, and stream_info should say so plainly rather
    than omitting the key."""
    body = client.get("/status").json()
    info = body["stream_info"]
    assert info["label"] == "mp3-192k (fallback)"
    assert info["content_type"] == "audio/mpeg"
    assert info["transcoding"] is True
    assert info["source_codec"] is None
    assert info["source_sample_rate"] is None
    assert info["source_bit_depth"] is None
    assert info["source_bitrate_kbps"] is None
    assert info["target_sample_rate"] is None
    assert info["target_bit_depth"] is None
    # The shared default instance carries no reason — it was never resolved
    # for a particular track (see core/streamer.py's _fallback()).
    assert info["transcode_reason"] is None
    assert info["active_connections"] == 0
    # Not asserted as exactly 0.0: core/loop_health.py's history is
    # process-wide, not per-test, and the real monitor_loop_lag() task runs
    # for as long as any TestClient's lifespan is active in this same
    # process — a genuinely idle loop still reports a real, if tiny,
    # non-negative float. Its own exact-value behavior is
    # test_loop_health.py's job, not this endpoint's.
    assert info["loop_lag"] >= 0.0


def test_status_reports_stream_info_for_a_copy_tier_dispatch(client, default_session):
    default_session.state.current_output_format = OutputFormat(
        ffmpeg_args=["-acodec", "copy", "-f", "mp3"],
        content_type="audio/mpeg",
        label="mp3 (copy)",
        source_codec="mp3",
        source_sample_rate=44100,
        source_bit_depth=None,
        source_bitrate_kbps=320,
    )
    default_session.state.active_stream_connections = 1
    body = client.get("/status").json()
    info = body["stream_info"]
    assert info["label"] == "mp3 (copy)"
    assert info["transcoding"] is False
    assert info["source_codec"] == "mp3"
    assert info["source_sample_rate"] == 44100
    assert info["source_bitrate_kbps"] == 320
    assert info["transcode_reason"] is None
    assert info["active_connections"] == 1


def test_status_reports_stream_info_for_a_resampled_dispatch_as_transcoding(
    client, default_session
):
    # "→ flac (resampled for device limit)" carries no "(copy)" substring —
    # must read as transcoding even though the source was FLAC too.
    default_session.state.current_output_format = OutputFormat(
        ffmpeg_args=["-acodec", "flac", "-f", "flac", "-ar", "48000"],
        content_type="audio/flac",
        label="flac → flac (resampled for device limit)",
        source_codec="flac",
        source_sample_rate=96000,
        source_bit_depth=24,
        target_sample_rate=48000,
        transcode_reason="device_limit",
        other_reasons=("replay_gain",),
    )
    body = client.get("/status").json()
    info = body["stream_info"]
    assert info["transcoding"] is True
    # What it's being turned into, and why — the section used to show only
    # that *something* was being transcoded.
    assert info["target_sample_rate"] == 48000
    assert info["target_bit_depth"] is None
    assert info["transcode_reason"] == "device_limit"
    assert info["transcode_reasons"] == ["device_limit", "replay_gain"]


# ── /play ─────────────────────────────────────────────────────────────────────


def test_play_rejects_when_never_configured(client, default_session):
    default_session.authenticated = False
    # No /config call ever happened for this session, so it's not
    # authenticated yet — see core/session.py's require_authenticated_session.
    r = client.post("/play", json={"song_ids": ["abc"]})
    assert r.status_code == 401


def test_play_rejects_empty_track_list(client):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    r = client.post("/play", json={"song_ids": []})
    assert "error" in r.json()


def test_play_rejects_when_media_server_has_no_base_url(client, default_session):
    """Distinct from test_play_rejects_when_never_configured above: this
    session IS authenticated (default_session's own fixture default) but
    session.media itself has no base_url — the state right after a
    fresh SessionState() before its first-ever /config, still passing
    require_authenticated_session's own (weaker) check."""
    assert default_session.media.base_url == ""

    r = client.post("/play", json={"song_ids": ["1"]})

    assert r.status_code == 200
    assert "error" in r.json()


def test_play_fetches_track_and_sets_state(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})

    track = Track(
        id="1",
        title="Test Song",
        artist="Test Artist",
        duration=180,
        cover_art_id="cover-1",
    )
    with patch.object(default_session.media, "get_track", return_value=track):
        r = client.post("/play", json={"song_ids": ["1"]})

    assert r.status_code == 200
    body = r.json()
    assert body["status"] == "playing"
    assert default_session.state.is_streaming is True
    assert default_session.state.current_track is not None
    assert default_session.state.current_track.title == "Test Song"


def test_play_stops_the_radio_metadata_watch_when_switching_from_radio(client, default_session):
    """A cast session switching from radio to a song still goes through
    /play (never /play-url again) - see routes/playback.py's own comment on
    st.radio_info there."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "https://example.com/stream.mp3",
            },
        )
    assert default_session.state.radio_info is not None

    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180)
    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(default_session, "stop_radio_metadata_watch") as stop,
    ):
        r = client.post("/play", json={"song_ids": ["1"]})

    assert r.status_code == 200
    stop.assert_called_once()


def test_play_does_not_touch_the_radio_metadata_watch_when_nothing_was_playing(
    client, default_session
):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180)
    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(default_session, "stop_radio_metadata_watch") as stop,
    ):
        client.post("/play", json={"song_ids": ["1"]})
    stop.assert_not_called()


def test_play_with_paused_claims_the_target_without_dispatching(client, default_session):
    """Picking a speaker while paused. None of these cast protocols has a
    "load without playing", so this was a /play followed straight by a
    /pause — a burst of sound on the speaker the listener just picked, and
    a GET /stream connection the following /resume throws away anyway."""
    from core.claims import claims

    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180)

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        r = client.post(
            "/play",
            json={
                "song_ids": ["1"],
                "start_position": 42.0,
                "paused": True,
                "target_name": "TV",
                "target_type": "chromecast",
            },
        )

    assert r.json()["status"] == "paused"
    play.assert_not_awaited()
    st = default_session.state
    # Everything an ordinary paused session has: the track loaded, the
    # speaker claimed and reported as a target, the clock frozen exactly
    # where playback is meant to pick up.
    assert st.current_track is not None
    assert st.is_streaming is True
    assert st.clock.is_paused is True
    assert st.clock.resume_offset == 42.0
    assert compute_position(default_session) == 42.0
    assert claims.owner_of("chromecast", "TV") == default_session.session_id
    assert build_status_dict(default_session)["targets"] == [
        {
            "name": "TV",
            "type": "chromecast",
            "volume": None,
            "muted": None,
            "volume_push": False,
            "supports_radio_position": True,
            "device_repeat": None,
        }
    ]


def test_status_says_a_relayed_sonos_has_no_radio_position_to_watch(client, default_session):
    """The half of this the frontend could never have worked out for
    itself, back when it kept its own list of capable device types:
    delivery/sonos.py rewrites a Beacon-hosted station onto
    x-rincon-mp3radio://, and a Sonos dispatched that way reports a flat
    0.00s — a fact about the URL this session is dispatching, not about
    Sonos. See core/state.py's supports_radio_position()."""
    from delivery import SonosDelivery

    st = default_session.state
    st.active_delivery = SonosDelivery("Küche")

    st.radio_info = {"url": "http://stream.example.com/live.mp3", "relayed": True}
    assert build_status_dict(default_session)["targets"][0]["supports_radio_position"] is False

    # The same speaker, the same station, sent straight to the device
    # (PlayUrlRequest.cast_directly): plain http://, and a real position.
    st.radio_info = {"url": "http://stream.example.com/live.mp3"}
    assert build_status_dict(default_session)["targets"][0]["supports_radio_position"] is True


def test_resume_dispatches_a_target_claimed_by_a_paused_play(client, default_session):
    """The other half: /resume replays active_delivery from scratch, which
    is what actually starts the speaker reserved above."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180)

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        client.post(
            "/play",
            json={
                "song_ids": ["1"],
                "start_position": 42.0,
                "paused": True,
                "target_name": "TV",
                "target_type": "chromecast",
            },
        )
        play.assert_not_awaited()
        client.post("/resume")

    play.assert_awaited_once()
    assert default_session.state.clock.is_paused is False
    # From where it was reserved, not from the top of the track.
    assert default_session.state.clock.resume_offset == 42.0


def test_play_without_paused_still_dispatches(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180)

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        r = client.post(
            "/play",
            json={"song_ids": ["1"], "target_name": "TV", "target_type": "chromecast"},
        )

    assert r.json()["status"] == "playing"
    play.assert_awaited_once()
    assert default_session.state.clock.is_paused is False


def test_play_with_start_position_seeds_resume_offset_and_elapsed(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})

    track = Track(
        id="1",
        title="Test Song",
        artist="Test Artist",
        duration=180,
        cover_art_id="cover-1",
    )
    with patch.object(default_session.media, "get_track", return_value=track):
        r = client.post("/play", json={"song_ids": ["1"], "start_position": 42.0})

    assert r.status_code == 200
    assert default_session.state.clock.resume_offset == 42.0
    elapsed = compute_position(default_session)
    assert 41.5 < elapsed <= 42.0 + 0.5


def test_play_clamps_start_position_to_track_duration(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})

    track = Track(
        id="1",
        title="Test Song",
        artist="Test Artist",
        duration=180,
        cover_art_id="cover-1",
    )
    with patch.object(default_session.media, "get_track", return_value=track):
        r = client.post("/play", json={"song_ids": ["1"], "start_position": 999.0})

    assert r.status_code == 200
    assert default_session.state.clock.resume_offset == 180.0


# ── seq ordering (out-of-order dispatch protection) ─────────────────────────
# See SessionState.play_seq/play_lock's comments and playback.ts's
# dispatchSeq — the frontend hands out a strictly increasing seq per
# /play(-url) dispatch so a request that's already been superseded (e.g. the
# first of two rapid Next clicks, if its response happens to land after the
# second's) never overwrites state or reaches the target device with a
# now-stale command.


def test_play_drops_request_with_stale_seq(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track_a = Track(id="a", title="A", artist="Artist", duration=180, cover_art_id="cover-a")
    track_b = Track(id="b", title="B", artist="Artist", duration=180, cover_art_id="cover-b")

    def get_track(track_id):
        return track_a if track_id == "a" else track_b

    with patch.object(default_session.media, "get_track", side_effect=get_track):
        # seq=2 arrives (and is accepted) first — as if it were dispatched
        # after seq=1 but its response/processing simply got there sooner.
        r2 = client.post("/play", json={"song_ids": ["b"], "seq": 2})
        assert r2.json()["status"] == "playing"
        assert default_session.state.current_track.id == "b"

        # seq=1 arrives after — it's older than what's already been
        # accepted, so it must not overwrite the newer track.
        r1 = client.post("/play", json={"song_ids": ["a"], "seq": 1})
        assert r1.json()["status"] == "superseded"
        assert default_session.state.current_track.id == "b"


def test_play_without_seq_is_never_treated_as_stale(client, default_session):
    # seq=0 (the default — any caller not sending one, e.g. other tests
    # above) always opts out of the staleness check, regardless of
    # session.play_seq's current value.
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180, cover_art_id="c")
    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1"], "seq": 5})
        r = client.post("/play", json={"song_ids": ["1"]})
    assert r.json()["status"] == "playing"


def test_play_url_drops_request_with_stale_seq(client, default_session):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r2 = client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Station B",
                "url": "https://example.com/b.mp3",
                "seq": 2,
            },
        )
        assert r2.json()["status"] == "playing"

        r1 = client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Station A",
                "url": "https://example.com/a.mp3",
                "seq": 1,
            },
        )
    assert r1.json()["status"] == "superseded"
    assert default_session.state.radio_info["title"] == "Station B"
    # The stale dispatch must never have reached the device at all.
    play.assert_awaited_once()


def test_play_returns_error_for_unfetchable_track(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})

    with patch.object(default_session.media, "get_track", side_effect=RuntimeError("not found")):
        r = client.post("/play", json={"song_ids": ["bad"]})

    assert "error" in r.json()


# ── Format detection threading (resolve_output_format) ─────────────────────
# conftest.py's autouse _stub_output_format fixture makes /play resolve the
# plain mp3 fallback by default; these tests override it to exercise the
# actual threading of a non-fallback decision through to the delivery call
# and session.state — see core/streamer.py's resolve_output_format().


def test_play_passes_resolved_content_type_to_target_and_caches_it(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")
    flac_copy = OutputFormat(
        ffmpeg_args=["-acodec", "copy", "-f", "flac"], content_type="audio/flac"
    )

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch("routes.playback.resolve_output_format", AsyncMock(return_value=flac_copy)),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play_mock,
    ):
        r = client.post(
            "/play",
            json={"song_ids": ["1"], "target_name": "TV", "target_type": "chromecast"},
        )

    assert r.json()["status"] == "playing"
    assert play_mock.call_args.args[-1] == "audio/flac"
    assert default_session.state.current_output_format is flac_copy


def test_play_passes_the_requests_gain_to_resolve_output_format(client, default_session):
    """Regression test: resolve_output_format() needs to know the
    ReplayGain multiplier up front to rule out a stream-copy tier that
    can't actually apply it (see that function's own comment) — /play's
    own req.gain, not some other default, is what must reach it."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch(
            "routes.playback.resolve_output_format", AsyncMock(return_value=FALLBACK_FORMAT)
        ) as resolve_mock,
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
    ):
        client.post(
            "/play",
            json={
                "song_ids": ["1"],
                "target_name": "TV",
                "target_type": "chromecast",
                "gain": 0.8,
            },
        )

    assert resolve_mock.call_args.kwargs["gain"] == 0.8


def test_play_sets_current_track_before_dispatching_to_target(client, default_session):
    """Regression test: a fast-responding device can open its own GET
    /stream/{session_id} connection back to us before target.play() below
    even returns — audio_stream() must already see the new track by then
    (session.state.current_track set before the dispatch, not after), or
    the device gets a 204 "No track loaded" and just never plays it
    (observed live with Sonos)."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")
    seen_current_track_ids = []

    async def fake_play(*_args, **_kwargs):
        current = default_session.state.current_track
        seen_current_track_ids.append(current.id if current else None)

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(ChromecastDelivery, "play", new=AsyncMock(side_effect=fake_play)),
    ):
        r = client.post(
            "/play",
            json={"song_ids": ["1"], "target_name": "TV", "target_type": "chromecast"},
        )

    assert r.json()["status"] == "playing"
    assert seen_current_track_ids == ["1"]


def test_play_rolls_back_state_when_delivery_dispatch_fails(client, default_session):
    """The state-before-dispatch reordering above (see the previous test)
    must not leave a track/delivery marked "current" when target.play()
    actually fails — otherwise the next periodic /events tick would report
    the new (never-started) track as playing instead of the old one."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    old_track = Track(id="old", title="Old", artist="Artist", duration=180, cover_art_id="c")
    new_track = Track(id="new", title="New", artist="Artist", duration=200, cover_art_id="c")

    with (
        patch.object(default_session.media, "get_track", return_value=old_track),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
    ):
        client.post(
            "/play", json={"song_ids": ["old"], "target_name": "TV", "target_type": "chromecast"}
        )
    assert default_session.state.current_track.id == "old"

    with (
        patch.object(default_session.media, "get_track", return_value=new_track),
        patch.object(
            ChromecastDelivery, "play", new=AsyncMock(side_effect=RuntimeError("unreachable"))
        ),
    ):
        r = client.post(
            "/play", json={"song_ids": ["new"], "target_name": "TV", "target_type": "chromecast"}
        )

    assert "error" in r.json()
    assert default_session.state.current_track.id == "old"
    assert default_session.state.is_streaming is True
    # The failed dispatch's queue (["new"]) must not have overwritten the
    # still-actually-playing "old" track's own queue.
    assert default_session.state.queue == ["old"]
    assert default_session.state.queue_index == 0


def test_play_rollback_leaves_an_idle_session_as_it_was(client, default_session):
    """A failed dispatch from a session that was not casting must leave it
    not casting - no delivery, not streaming - with its preview and its
    clock untouched."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    st = default_session.state
    st.preview = {"song_id": "preview"}
    generation = st.clock.play_generation
    track = Track(id="new", title="New", artist="Artist", duration=200, cover_art_id="c")

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(
            ChromecastDelivery, "play", new=AsyncMock(side_effect=RuntimeError("unreachable"))
        ),
    ):
        r = client.post(
            "/play", json={"song_ids": ["new"], "target_name": "TV", "target_type": "chromecast"}
        )

    assert "error" in r.json()
    assert st.active_delivery is None
    assert st.is_streaming is False
    assert st.preview == {"song_id": "preview"}
    assert st.clock.play_generation == generation


# ── Queue auto-advance seeding (see core/queue_advance.py's advance_or_end()) ──────


def test_play_seeds_queue_from_song_ids(client, default_session):
    """/play's song_ids becomes session.state.queue verbatim — the whole
    remaining queue, not just the track actually dispatched — so
    core/queue_advance.py's advance_or_end() can auto-advance through it
    without needing the frontend to re-dispatch each track itself."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        r = client.post("/play", json={"song_ids": ["1", "2", "3"]})

    assert r.json()["status"] == "playing"
    assert default_session.state.queue == ["1", "2", "3"]
    assert default_session.state.queue_index == 0


def test_play_dispatches_track_at_queue_index(client, default_session):
    """queue_index picks which song_ids entry is the one actually dispatched
    (and stored as current) — the whole point of song_ids now carrying
    already-played history too, not just current+upcoming (see
    AppState.queue's comment)."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="2", title="Song 2", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track) as get_track:
        r = client.post("/play", json={"song_ids": ["1", "2", "3"], "queue_index": 1})

    assert r.json()["status"] == "playing"
    get_track.assert_called_once_with("2")
    assert default_session.state.queue == ["1", "2", "3"]
    assert default_session.state.queue_index == 1


def test_play_refuses_a_target_claimed_by_another_session(client, default_session):
    """/play shares _claim_or_takeover() with /play-url (see that endpoint's
    own identical test) — a device already claimed elsewhere is refused
    rather than silently stolen, unless force=True."""
    import asyncio

    from core.claims import claims

    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")
    asyncio.run(claims.claim("chromecast", "TV", "other-session"))

    with patch.object(default_session.media, "get_track", return_value=track):
        r = client.post(
            "/play",
            json={
                "song_ids": ["1"],
                "target_name": "TV",
                "target_type": "chromecast",
            },
        )

    assert r.json()["error"] == "device_in_use"
    assert default_session.state.is_streaming is False


def test_play_clamps_out_of_range_queue_index(client, default_session):
    """An out-of-range queue_index (a confused/outdated client) falls back to
    0 instead of raising or dispatching nothing."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track) as get_track:
        r = client.post("/play", json={"song_ids": ["1", "2"], "queue_index": 5})

    assert r.json()["status"] == "playing"
    get_track.assert_called_once_with("1")
    assert default_session.state.queue_index == 0


def test_update_queue_replaces_the_whole_queue(client, default_session):
    """POST /queue fully replaces session.state.queue/queue_index (history
    included) after a renderer-side reorder/add/remove — without this,
    advance_or_end() would keep auto-advancing through whatever /play
    originally seeded, and no *other* client sharing this session would ever
    see the edit (see build_status_dict())."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2", "3"]})

    r = client.post("/queue", json={"song_ids": ["0", "1", "3", "2"], "queue_index": 1})

    assert r.json()["status"] == "ok"
    assert default_session.state.queue == ["0", "1", "3", "2"]
    assert default_session.state.queue_index == 1


def test_update_queue_ignores_duplicate_autoplay_topup(client, default_session):
    """Two frontends sharing a cast session can both notice the queue
    running low off the same mirrored SSE status and race to top it up —
    each does its own getSimilarSongs2() round trip and then POSTs its own
    full (identically-prefixed) queue here. Without the dedup guard, the
    second POST to take session.play_lock would silently clobber the
    first's addition; instead it's dropped and the first client's own
    top-up stands (see _is_duplicate_queue_topup())."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2"]})

    r1 = client.post(
        "/queue", json={"song_ids": ["1", "2", "3"], "queue_index": 0, "autoplay_topup": True}
    )
    r2 = client.post(
        "/queue", json={"song_ids": ["1", "2", "4"], "queue_index": 0, "autoplay_topup": True}
    )

    assert r1.json()["status"] == "ok"
    assert r2.json()["status"] == "duplicate"
    assert default_session.state.queue == ["1", "2", "3"]


def test_update_queue_applies_play_next_right_after_a_topup(client, default_session):
    """ "Play next" right after an Autoplay top-up inserts behind the current
    song, so it extends the pre-top-up queue exactly like a racing second
    top-up would. It is not one, and must not be dropped as one."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1"]})

    client.post(
        "/queue", json={"song_ids": ["1", "2", "3"], "queue_index": 0, "autoplay_topup": True}
    )
    r = client.post("/queue", json={"song_ids": ["1", "9", "2", "3"], "queue_index": 0})

    assert r.json()["status"] == "ok"
    assert default_session.state.queue == ["1", "9", "2", "3"]


def test_update_queue_still_applies_a_real_edit_right_after_a_topup(client, default_session):
    """The dedup guard only ever suppresses a *second* extension of the same
    prior queue — a genuine edit (a reorder, here) that doesn't share that
    exact shape must still go through untouched, even landing right after a
    top-up."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2"]})

    client.post("/queue", json={"song_ids": ["1", "2", "3"], "queue_index": 0})
    r = client.post("/queue", json={"song_ids": ["2", "1", "3"], "queue_index": 1})

    assert r.json()["status"] == "ok"
    assert default_session.state.queue == ["2", "1", "3"]


def test_update_queue_stops_suppressing_a_late_racer_once_the_window_passes(
    client, default_session
):
    """A racer's extension of the *pre*-top-up queue is only recognized and
    dropped as a duplicate within QUEUE_TOPUP_DEDUP_WINDOW of the first
    top-up landing — arriving late enough after that, it's no longer treated
    as the same race and goes through like any other edit (see
    _is_duplicate_queue_topup(); this doesn't claim a request this stale is
    actually *desirable* to apply, only that the guard's window has to end
    somewhere rather than remembering one top-up's base forever)."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2"]})

    topup = {"queue_index": 0, "autoplay_topup": True}
    with patch("routes.playback.time.time", return_value=1000.0):
        client.post("/queue", json={"song_ids": ["1", "2", "3"], **topup})

    with patch("routes.playback.time.time", return_value=1000.0 + QUEUE_TOPUP_DEDUP_WINDOW + 1):
        r = client.post("/queue", json={"song_ids": ["1", "2", "4"], **topup})

    assert r.json()["status"] == "ok"
    assert default_session.state.queue == ["1", "2", "4"]


def test_update_queue_advances_play_seq_when_one_is_given(client, default_session):
    """A nonzero seq updates session.play_seq the same way /play and
    /play-url's own dispatch does — shared ordering across all three, since
    each of them writes session.state.queue/queue_index (see QueueRequest.seq)."""
    assert default_session.play_seq == 0

    client.post("/queue", json={"song_ids": ["1", "2"], "seq": 5})

    assert default_session.play_seq == 5


def test_update_queue_is_noop_without_an_active_queue(client, default_session):
    """Nothing playing yet (session.state.queue still empty, e.g. before the
    first /play) — silently does nothing rather than seeding a queue with no
    current track at its head."""
    r = client.post("/queue", json={"song_ids": ["1", "2"]})

    assert r.json()["status"] == "ok"
    assert default_session.state.queue == []


def test_update_queue_rejects_stale_seq(client, default_session):
    """A /queue edit carrying a lower seq than a dispatch this session already
    accepted is dropped — same ordering /play/-url already rely on, since all
    three write session.state.queue/queue_index (see PlayRequest.seq)."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2"], "seq": 10})

    r = client.post("/queue", json={"song_ids": ["1", "9"], "seq": 5})

    assert r.json()["status"] == "superseded"
    # The stale request's own song_ids never got applied.
    assert default_session.state.queue == ["1", "2"]


def test_status_reports_the_newest_dispatch_so_a_late_clock_is_not_stale(client, default_session):
    """connect numbers its own moves of the queue by the server's clock
    (core/queue_jump.py). A device whose clock runs behind numbered its
    clicks below that and had them dropped, Autoplay switching itself back
    off (#121). The status says what the session took, and a request
    numbered above it goes through."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")
    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2"], "seq": 10})
    # What a jump from Home Assistant leaves behind: the server's time.
    default_session.play_seq = 2_000_000_000_000

    reported = client.get("/status").json()["play_seq"]
    r = client.post(
        "/queue",
        json={"song_ids": ["1", "2"], "autoplay_enabled": True, "seq": reported + 1},
    )

    assert reported == 2_000_000_000_000
    assert r.json()["status"] == "ok"
    assert default_session.state.autoplay_enabled is True


def test_status_reports_queue(client, default_session):
    """build_status_dict() (GET /status and the SSE /events stream) surfaces
    the full queue/current index/count so every client sharing this session
    can mirror it, not just whichever one dispatched /play."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="2", title="Song 2", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post("/play", json={"song_ids": ["1", "2", "3"], "queue_index": 1})

    body = client.get("/status").json()
    assert body["queue"] == ["1", "2", "3"]
    assert body["current_song_index"] == 1
    assert body["total_songs"] == 3


def test_play_and_queue_sync_shuffle_repeat_and_original_queue(client, default_session):
    """/play and /queue both store+broadcast shuffle/repeat_mode/
    original_queue alongside the queue itself — standing preferences every
    client sharing the session should see, and (for shuffle) needs the same
    original_queue to revert to when toggling shuffle off locally."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post(
            "/play",
            json={
                "song_ids": ["2", "1", "3"],
                "queue_index": 1,
                "original_queue": ["1", "2", "3"],
                "shuffle": True,
                "repeat_mode": "all",
            },
        )

    assert default_session.state.original_queue == ["1", "2", "3"]
    assert default_session.state.shuffle is True
    assert default_session.state.repeat_mode == "all"

    r = client.post(
        "/queue",
        json={
            "song_ids": ["1", "2", "3"],
            "queue_index": 0,
            "original_queue": ["1", "2", "3"],
            "shuffle": False,
            "repeat_mode": "one",
        },
    )
    assert r.json()["status"] == "ok"
    assert default_session.state.shuffle is False
    assert default_session.state.repeat_mode == "one"

    body = client.get("/status").json()
    assert body["original_queue"] == ["1", "2", "3"]
    assert body["shuffle"] is False
    assert body["repeat_mode"] == "one"


def test_status_reports_autoplay_so_every_client_can_show_the_truth(client, default_session):
    """Autoplay decides whether the backend tops the queue up on its own
    (maybe_autoplay_topup in core/queue_advance.py), and it only ever changes on
    /play and /queue. A client that sends neither — a phone doing nothing
    but transport commands — used to have no way to learn the session was
    topping up, and showed its own stored setting instead."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")

    assert client.get("/status").json()["autoplay_enabled"] is False

    with patch.object(default_session.media, "get_track", return_value=track):
        client.post(
            "/play",
            json={"song_ids": ["1"], "queue_index": 0, "autoplay_enabled": True},
        )

    assert client.get("/status").json()["autoplay_enabled"] is True

    client.post(
        "/queue",
        json={"song_ids": ["1"], "queue_index": 0, "autoplay_enabled": False},
    )

    assert client.get("/status").json()["autoplay_enabled"] is False


def test_resume_reuses_cached_content_type_without_reprobing(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")
    aac_copy = OutputFormat(ffmpeg_args=["-acodec", "copy", "-f", "adts"], content_type="audio/aac")

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch("routes.playback.resolve_output_format", AsyncMock(return_value=aac_copy)),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
    ):
        client.post(
            "/play",
            json={"song_ids": ["1"], "target_name": "TV", "target_type": "chromecast"},
        )

    default_session.state.clock.is_paused = True

    with (
        patch(
            "routes.playback.resolve_output_format",
            AsyncMock(
                side_effect=AssertionError(
                    "resume must not re-probe — it should reuse the cached format"
                )
            ),
        ),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as resume_play,
    ):
        r = client.post("/resume")

    assert r.status_code == 200
    assert resume_play.call_args.args[-1] == "audio/aac"


def test_play_url_resets_cached_format_to_fallback(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Song", artist="Artist", duration=180, cover_art_id="c")
    flac_copy = OutputFormat(
        ffmpeg_args=["-acodec", "copy", "-f", "flac"], content_type="audio/flac"
    )

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch("routes.playback.resolve_output_format", AsyncMock(return_value=flac_copy)),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
    ):
        client.post(
            "/play",
            json={"song_ids": ["1"], "target_name": "TV", "target_type": "chromecast"},
        )
    assert default_session.state.current_output_format is flac_copy

    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Radio",
                "url": "http://example.com/radio.mp3",
            },
        )

    assert default_session.state.current_output_format is FALLBACK_FORMAT


# ── /play-url URL scheme ─────────────────────────────────────────────────────
# For AirPlay this URL is fetched server-side (see delivery/airplay.py), not
# just handed to the device — restricted to http(s) so it can't be used to
# make the backend read e.g. a local file:// path.


def test_play_url_rejects_non_http_scheme(client, default_session):
    r = client.post(
        "/play-url",
        json={
            "target_name": "TV",
            "target_type": "chromecast",
            "title": "Test",
            "url": "file:///etc/passwd",
        },
    )
    assert "error" in r.json()
    assert default_session.state.is_streaming is False


def test_play_url_rejects_when_no_target_resolves(client, default_session):
    """No targets/target_name given, and nothing already casting to fall
    back to (see resolve_target()'s `previous` parameter) — there's simply
    nothing for this to dispatch to."""
    r = client.post(
        "/play-url",
        json={"title": "Radio", "url": "http://example.com/radio.mp3"},
    )
    assert r.json() == {"error": "No target configured"}
    assert default_session.state.is_streaming is False


def test_play_url_accepts_https_scheme(client, default_session):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r = client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "https://example.com/stream.mp3",
            },
        )
    assert r.json()["status"] == "playing"
    play.assert_awaited_once()


def test_play_url_starts_the_radio_metadata_watch(client, default_session):
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(default_session, "start_radio_metadata_watch") as start,
    ):
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "https://example.com/stream.mp3",
                "cast_directly": True,
            },
        )
    start.assert_called_once_with("https://example.com/stream.mp3")


# ── playlist-file radio URLs ─────────────────────────────────────────────────
# Regression coverage for a Sonos answering a bare `UPnP Error 800` with
# nothing pointing at the cause: the station's URL was a .m3u playlist file
# naming where the audio really is, not the audio (see
# core/playlist_url.py). Resolved here rather than trusted from the caller
# because getting it wrong is invisible from the device's side.


def test_play_url_resolves_a_playlist_url_before_handing_it_to_the_device(client, default_session):
    stream = "http://dispatcher.rndfnk.com/br/br24/live/mp3/mid"
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
        patch("routes.playback.resolve_stream_url", new=AsyncMock(return_value=stream)) as resolve,
        patch.object(default_session, "start_radio_metadata_watch") as start,
    ):
        r = client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "B5 aktuell",
                "url": "http://streams.br.de/b5aktuell_2.m3u",
                "cast_directly": True,
            },
        )

    resolve.assert_awaited_once_with("http://streams.br.de/b5aktuell_2.m3u")
    play.assert_awaited_once_with(stream, "B5 aktuell", content_type="audio/mpeg")
    # Everything downstream has to agree on the resolved URL, or a
    # reconnect replays the playlist file and the status reports a
    # different station than the one the device was given.
    assert default_session.state.radio_info["url"] == stream
    start.assert_called_once_with(stream)
    assert r.json()["url"] == stream


def test_play_url_reports_the_resolved_url_so_the_client_can_match_it(client, default_session):
    """The frontend compares its own station's URL against what the status
    reports; a mismatch makes every status tick look like a station change.
    """
    stream = "http://dispatcher.rndfnk.com/br/br24/live/mp3/mid"
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch("routes.playback.resolve_stream_url", new=AsyncMock(return_value=stream)),
    ):
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "B5 aktuell",
                "url": "http://streams.br.de/b5aktuell_2.m3u",
            },
        )

    assert build_status_dict(default_session)["radio"]["url"] == stream


# ── radio content-type guessing ──────────────────────────────────────────────
# Regression coverage for a Sonos speaker refusing an AAC stream outright
# (UPnP ERROR_UNSUPPORTED_FORMAT) after every delivery's play() defaulted
# content_type to "audio/mpeg" regardless of what the radio URL actually
# was — see content_type_from_extension()'s own docstring.


def test_guess_radio_content_type_from_known_extensions():
    assert content_type_from_extension("https://x.example/stream.aac") == "audio/aac"
    assert content_type_from_extension("https://x.example/stream.mp3") == "audio/mpeg"
    assert content_type_from_extension("https://x.example/stream.ogg") == "audio/ogg"
    assert content_type_from_extension("https://x.example/stream.opus") == "audio/ogg"
    assert content_type_from_extension("https://x.example/stream.flac") == "audio/flac"


def test_guess_radio_content_type_defaults_to_mp3_for_no_or_unknown_extension():
    # The common case — most Icecast mounts carry no extension at all — and
    # the same fallback delivery/base.py's own play() already used, so
    # nothing regresses for a URL this can't say anything more specific about.
    assert content_type_from_extension("https://x.example/live") == "audio/mpeg"
    assert content_type_from_extension("https://x.example/stream.weird") == "audio/mpeg"


def test_guess_radio_content_type_ignores_a_query_string():
    assert content_type_from_extension("https://x.example/stream.aac?token=abc&t=1") == "audio/aac"


def test_play_url_announces_the_content_type_the_station_itself_declares(client, default_session):
    """The regression this whole path exists for, one layer deeper than it
    used to be: the URL says `.aac`, the server says `audio/aacp` (HE-AAC),
    and announcing the extension's own `audio/aac` is what a Sonos rejects
    with ERROR_UNSUPPORTED_FORMAT — for a stream it plays fine once told
    the truth. See core/stream_format.py."""
    url = "https://playerservices.streamtheworld.com/api/livestream-redirect/OWR_INTERNATIONAL_ADP.aac"
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
        patch(
            "routes.playback.probe_stream", new=AsyncMock(return_value=ProbedStream("audio/aacp"))
        ) as probe,
    ):
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "OWR International",
                "url": url,
                "cast_directly": True,
            },
        )

    probe.assert_awaited_once_with(url)
    play.assert_awaited_once_with(url, "OWR International", content_type="audio/aacp")
    # Recorded so every later reconnect/join announces the same thing
    # rather than probing again or falling back to the guess.
    assert default_session.state.radio_info["content_type"] == "audio/aacp"


def test_play_url_releases_the_claim_when_delivery_fails(client, default_session):
    """See /play's identical comment: a failed dispatch must not leave the
    device locked to this session (device_in_use for every other client)
    with nothing actually playing on it."""
    from core.claims import claims

    with patch.object(
        ChromecastDelivery, "play", new=AsyncMock(side_effect=RuntimeError("unreachable"))
    ):
        r = client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "https://example.com/stream.mp3",
            },
        )

    # Classified rather than the library's raw text — see
    # delivery/errors.py. The technical line still travels as `detail`.
    assert r.json() == {
        "error": "delivery_failed",
        "reason": "unknown",
        "device": "TV",
        "detail": "unreachable",
    }
    assert claims.owner_of("chromecast", "TV") is None


# ── Phase 2 takeover (force=True) ───────────────────────────────────────────


def test_play_url_rejects_claimed_target_without_force(client, default_session, caplog):
    import asyncio
    import logging

    from core.claims import claims

    asyncio.run(claims.claim("chromecast", "TV", "other-session"))

    with caplog.at_level(logging.INFO, logger="connect.playback"):
        r = client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "http://example.com/stream.mp3",
            },
        )

    body = r.json()
    assert body["error"] == "device_in_use"
    assert default_session.state.is_streaming is False
    # Logged even when refused — a radio start attempt shouldn't go
    # completely silent just because the device was already claimed.
    messages = "\n".join(rec.message for rec in caplog.records)
    assert "Radio 'Test'" in messages


def test_play_url_with_force_displaces_other_sessions_claim(client, default_session):
    import asyncio

    from core.claims import claims
    from core.session import registry
    from delivery import ChromecastDelivery

    other = asyncio.run(registry.get_or_create("other-session"))
    other.state.is_streaming = True
    other_delivery = ChromecastDelivery("TV")
    other.state.active_delivery = other_delivery
    asyncio.run(claims.claim("chromecast", "TV", "other-session"))

    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()) as other_stop,
    ):
        r = client.post(
            "/play-url",
            json={
                "force": True,
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "http://example.com/stream.mp3",
            },
        )

    assert r.json()["status"] == "playing"
    other_stop.assert_awaited_once()
    assert other.state.active_delivery is None
    assert other.state.is_streaming is False
    assert claims.owner_of("chromecast", "TV") == default_session.session_id


# ── Duplicate-dispatch cooldown ─────────────────────────────────────────────
# Backend-side safety net for a client (buggy or otherwise) that re-issues
# /play or /play-url for the same target in a tight loop — see
# _is_duplicate_dispatch()'s docstring and the frontend regression it backs
# up (use-connect-playback.ts's radio auto-forward effect used to do exactly
# this, spamming Sonos with SetAVTransportURI/Play roughly every 500ms).


def test_play_url_does_not_redispatch_same_target_and_url_within_cooldown(client, default_session):
    body = {
        "target_name": "TV",
        "target_type": "chromecast",
        "title": "Test",
        "url": "http://example.com/stream.mp3",
    }
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play_mock:
        r1 = client.post("/play-url", json=body)
        r2 = client.post("/play-url", json=body)

    assert r1.json()["status"] == "playing"
    # Still reports success — a suppressed duplicate isn't an error — but the
    # device itself only actually gets told to play once.
    assert r2.json()["status"] == "playing"
    play_mock.assert_awaited_once()


def test_play_url_redispatches_once_the_cooldown_has_elapsed(client, default_session):
    body = {
        "target_name": "TV",
        "target_type": "chromecast",
        "title": "Test",
        "url": "http://example.com/stream.mp3",
    }
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play_mock:
        client.post("/play-url", json=body)
        default_session.state.last_dispatch_at -= 2.0
        client.post("/play-url", json=body)

    assert play_mock.await_count == 2


def test_play_url_redispatches_immediately_for_a_different_url(client, default_session):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play_mock:
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Test",
                "url": "http://example.com/stream.mp3",
                "cast_directly": True,
            },
        )
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Other",
                "url": "http://example.com/other.mp3",
                "cast_directly": True,
            },
        )

    assert play_mock.await_count == 2


def test_play_does_not_redispatch_same_target_and_track_within_cooldown(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180, cover_art_id="c")
    body = {
        "target_name": "TV",
        "target_type": "chromecast",
        "song_ids": ["1"],
    }
    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play_mock,
    ):
        client.post("/play", json=body)
        client.post("/play", json=body)

    play_mock.assert_awaited_once()


def test_stop_clears_dispatch_key_so_the_next_play_is_not_suppressed(client, default_session):
    """A real /stop between two identical dispatches means the second one is
    a genuine restart, not a runaway duplicate — must not be swallowed just
    because it happens to land inside the cooldown window."""
    body = {
        "target_name": "TV",
        "target_type": "chromecast",
        "title": "Test",
        "url": "http://example.com/stream.mp3",
    }
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play_mock,
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()),
    ):
        client.post("/play-url", json=body)
        client.post("/stop")
        client.post("/play-url", json=body)

    assert play_mock.await_count == 2


# ── /stop ─────────────────────────────────────────────────────────────────────


def test_stop_resets_state(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 60, "")

    r = client.post("/stop")
    assert r.status_code == 200
    assert r.json()["status"] == "stopped"
    assert default_session.state.is_streaming is False
    assert default_session.state.current_track is None


def test_a_play_the_speaker_refuses_leaves_the_one_playing_in_place(client, default_session):
    """And the refusing one free for everybody else."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    st = default_session.state
    with (
        patch.object(
            default_session.media, "get_track", return_value=Track("1", "Song", "Artist", 60, "")
        ),
        patch.object(default_session.media, "get_stream_url", return_value="u/1"),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        body = {"song_ids": ["1"], "target_type": "chromecast"}
        client.post("/play", json={**body, "target_name": "TV"})
        playing = st.active_delivery
        play.side_effect = RuntimeError("no")
        assert "error" in client.post("/play", json={**body, "target_name": "Kitchen"}).json()

    assert st.active_delivery is playing
    assert claims.owner_of("chromecast", "Kitchen") is None


def test_stop_stops_the_speaker(client, default_session):
    """Without it the session is over for Beacon and the music plays on."""
    default_session.state.is_streaming = True
    default_session.state.active_delivery = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "stop", new=AsyncMock()) as stop:
        client.post("/stop")
    stop.assert_awaited_once()


def test_stop_stops_the_radio_metadata_watch(client, default_session):
    with patch.object(default_session, "stop_radio_metadata_watch") as stop:
        client.post("/stop")
    stop.assert_called_once()


def test_stop_wakes_the_visualizer_supervisor(client, default_session):
    """Playback genuinely ending is one of the things the visualizer's
    analysis has to follow (see core/visualizer_feed.py). It would notice on
    its own within a tick; this just makes it immediate — and only after
    is_streaming is already False, which is what it actually reads."""
    notified = []
    default_session.visualizer.notify = lambda: notified.append(default_session.state.is_streaming)

    client.post("/stop")

    assert notified == [False]


def test_stop_clears_queue(client, default_session):
    default_session.state.queue = ["1", "2", "3"]
    default_session.state.queue_index = 1

    client.post("/stop")

    assert default_session.state.queue == []
    assert default_session.state.queue_index == 0


def test_stop_is_idempotent(client, default_session):
    r1 = client.post("/stop")
    r2 = client.post("/stop")
    assert r1.json()["status"] == "stopped"
    assert r2.json()["status"] == "stopped"


def test_stop_ends_the_session_even_when_the_device_fails_to_stop(client, default_session):
    """Otherwise the session stays "playing" and the speaker stays claimed,
    and every further /stop fails the same way."""
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Song", "Artist", 60, "")
    st.active_delivery = SonosDelivery("Küche")
    with (
        patch.object(SonosDelivery, "stop", new=AsyncMock(side_effect=RuntimeError("gone"))),
        patch("routes.playback.claims.release_all_for_session", new=AsyncMock()) as release,
    ):
        r = client.post("/stop")

    assert r.status_code == 200
    assert st.is_streaming is False
    assert st.active_delivery is None
    release.assert_awaited_once()


# ── /pause + /resume ──────────────────────────────────────────────────────────


def test_pause_sets_paused_flag(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 30

    r = client.post("/pause")
    assert r.status_code == 200
    assert r.json()["paused"] is True
    assert default_session.state.clock.is_paused is True
    assert default_session.state.clock.paused_elapsed > 0


def test_resume_clears_paused_flag(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    default_session.state.clock.is_paused = True
    default_session.state.clock.paused_elapsed = 30.0
    default_session.state.clock.play_start_time = time.time() - 30

    r = client.post("/resume")
    assert r.status_code == 200
    assert r.json()["paused"] is False
    assert default_session.state.clock.is_paused is False


def test_resume_tells_the_other_clients(client, default_session):
    """The remote and the other windows hear of it from the broadcast alone."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    client.post("/pause")
    q = default_session.event_bus.subscribe()

    client.post("/resume")

    heard = [q.get_nowait() for _ in range(q.qsize())]
    assert heard and heard[-1]["paused"] is False


def test_pause_resume_roundtrip_with_position_offset(client, default_session):
    """resume_offset must be the raw position so resume doesn't double-apply
    the device's buffering lag (a negative position_offset)."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.play_start_time = time.time() - 30
    default_session.state.clock.position_offset = -4.0

    r = client.post("/pause")
    assert r.json()["paused"] is True
    assert abs(default_session.state.clock.paused_elapsed - 26.0) < 1.0
    assert abs(default_session.state.clock.resume_offset - 30.0) < 1.0

    client.post("/resume")
    assert abs(default_session.state.clock.position_offset - (-4.0)) < 0.01


def test_resume_is_a_no_op_while_already_playing(client, default_session):
    """Regression for a real prod symptom (2026-08-20): a duplicate /resume
    call — observed from a stray OS media-key/media-widget action arriving
    after a real one already took effect, see mediaSession.ts's own fix —
    landing while the track is already playing must not reseek: clock.
    resume() unconditionally jumps back to resume_offset, which is only
    ever updated by pause()/seek_to(), so an extra resume() mid-track
    discarded everything actually played since the *last real* pause and
    forced a needless fresh /stream reconnect on top — read live as
    playback/lyrics repeatedly snapping back near the last pause point."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.play_start_time = time.time() - 45
    default_session.state.clock.resume_offset = 3.5  # frozen at a much earlier pause

    r = client.post("/resume")
    assert r.status_code == 200
    assert r.json()["paused"] is False
    # Untouched — a real reseek-to-resume_offset would have moved this to
    # ~44.9s ago instead.
    assert abs(default_session.state.clock.play_start_time - (time.time() - 45)) < 1.0


def test_resume_then_resync_does_not_corrupt_position_offset_after_deep_pause(
    client, default_session
):
    """Integration-level regression for the same real prod bug
    test_resume_re_zeroes_track_start_position_to_resume_offset covers at
    the PlaybackClock level: /resume reconnects the stream (fresh -ss seek),
    and a Sonos device resets its own reported position on exactly that
    kind of reconnect — periodic resync polling shortly after must not
    misread that as the *track* itself having jumped back near its start."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.active_delivery = SonosDelivery("Arbeitszimmer")
    default_session.state.clock.position_offset = -1.15
    default_session.state.clock.pause(145.6)

    with patch.object(SonosDelivery, "play", new=AsyncMock()):
        client.post("/resume")

    # Sonos resetting its own position counter on the fresh reconnect —
    # ~8s in, matching how long it took this resync check to land.
    with patch.object(SonosDelivery, "get_position", new=AsyncMock(return_value=8.0)):
        asyncio.run(
            resync_position_once(
                default_session,
                default_session.state.active_delivery,
                default_session.state.clock.play_generation,
            )
        )

    # Must stay a small, plausible correction — not off by ~145s (the
    # pre-resume elapsed position), the way the unfixed bug corrupted it to.
    assert default_session.state.clock.position_offset > -10.0


def test_resume_schedules_immediate_position_offset_recalibration(client, default_session):
    """/resume's reconnect restarts the stream near 0 again, re-incurring
    the device's startup-buffering delay exactly like /seek's reconnect
    does — /resume must schedule the same immediate apply_position_offset()
    recalibration /seek does, not just the ongoing periodic resync (see
    that function's own docstring). Regression test: without this,
    position_offset stayed whatever it was before the pause for up to
    POSITION_RESYNC_INTERVAL after every resume while casting."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.active_delivery = SonosDelivery("Küche")
    default_session.state.clock.pause(30.0)

    with (
        patch.object(SonosDelivery, "play", new=AsyncMock()),
        patch("core.cast_position.apply_position_offset", new=AsyncMock()) as apply_offset,
        patch("core.cast_position.resync_position_periodically", new=AsyncMock()),
    ):
        r = client.post("/resume")

    assert r.status_code == 200
    apply_offset.assert_called_once_with(
        default_session,
        default_session.state.active_delivery,
        default_session.state.clock.play_generation,
    )


def test_resume_restarts_radio_position_tracker_at_the_new_generation(client, default_session):
    """Regression test, reported live 2026-09-02: PlaybackClock.resume()
    bumps play_generation, the same way seek_to() does — and
    core/radio_position.py's RadioPositionTracker self-terminates the
    instant it notices a generation mismatch (see its own docstring),
    exactly like resync_position_periodically does. Without restarting it
    here, a pause/resume during a radio dispatch (observed live: a Sonos
    auto-pauses/resumes seconds into its own dispatch, apparently routine)
    leaves the tracker dead for good — radio_buffering stuck True forever
    even though playback resumes completely normally."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.radio_info = {"title": "Chill FM", "url": "http://stream.example"}
    default_session.state.active_delivery = SonosDelivery("Küche")
    default_session.state.clock.pause(0.0)

    with (
        patch.object(SonosDelivery, "play", new=AsyncMock()),
        patch("core.cast_position.apply_position_offset", new=AsyncMock()),
        patch("core.cast_position.resync_position_periodically", new=AsyncMock()),
        patch("routes.playback.RadioPositionTracker") as tracker_cls,
    ):
        r = client.post("/resume")

    assert r.status_code == 200
    tracker_cls.assert_called_once_with(
        default_session,
        default_session.state.active_delivery,
        default_session.state.clock.play_generation,
    )
    tracker_cls.return_value.start.assert_called_once()
    assert default_session.radio_position_tracker is tracker_cls.return_value


def test_resume_skips_radio_position_tracker_for_relayed_sonos(client, default_session):
    """Regression test, reported live 2026-09-04: delivery/sonos.py's own
    _dispatch_uri() rewrites Beacon's own relay URL onto Sonos's
    x-rincon-mp3radio:// scheme (added to fix Sonos-only dropouts while
    relayed — see that function's own docstring), and a Sonos dispatched
    that way reports position 0.00s for the whole run. Restarting the
    tracker here anyway would leave radio_buffering stuck True forever
    instead of it simply never existing — the same fallback Sonos radio
    had before 2026-09-02, now deliberately reinstated for exactly this
    case (see core/state.py's first_radio_position_delivery())."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.radio_info = {
        "title": "Chill FM",
        "url": "http://stream.example",
        "relayed": True,
    }
    default_session.state.active_delivery = SonosDelivery("Küche")
    default_session.state.clock.pause(0.0)

    with (
        patch.object(SonosDelivery, "play", new=AsyncMock()),
        patch("core.cast_position.apply_position_offset", new=AsyncMock()),
        patch("core.cast_position.resync_position_periodically", new=AsyncMock()),
        patch("routes.playback.RadioPositionTracker") as tracker_cls,
    ):
        r = client.post("/resume")

    assert r.status_code == 200
    tracker_cls.assert_not_called()
    assert default_session.radio_position_tracker is None


def test_resume_does_not_touch_radio_position_tracker_for_a_track(client, default_session):
    """The tracker is radio-only (st.radio_info) — a track resume must not
    construct one at all."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.active_delivery = SonosDelivery("Küche")
    default_session.state.clock.pause(30.0)

    with (
        patch.object(SonosDelivery, "play", new=AsyncMock()),
        patch("core.cast_position.apply_position_offset", new=AsyncMock()),
        patch("core.cast_position.resync_position_periodically", new=AsyncMock()),
        patch("routes.playback.RadioPositionTracker") as tracker_cls,
    ):
        r = client.post("/resume")

    assert r.status_code == 200
    tracker_cls.assert_not_called()


def test_pause_without_configured_media_returns_error(client, default_session):
    """A session that never received /config — e.g. freshly re-created after
    the backend reaped the previous one during a long idle period (see
    core/session.py's SESSION_IDLE_TIMEOUT) — must not silently report
    "paused": true with nothing actually paused; the frontend relies on this
    error to detect the loss and reset to disconnected."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 30

    r = client.post("/pause")
    assert r.status_code == 200
    assert "error" in r.json()
    assert default_session.state.clock.is_paused is False


def test_resume_without_configured_media_returns_error(client, default_session):
    default_session.state.clock.is_paused = True
    default_session.state.clock.paused_elapsed = 30.0

    r = client.post("/resume")
    assert r.status_code == 200
    assert "error" in r.json()
    assert default_session.state.clock.is_paused is True


def test_pause_delegates_to_the_active_delivery(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 30
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "pause", new=AsyncMock()) as pause:
        r = client.post("/pause")

    assert r.json()["paused"] is True
    pause.assert_awaited_once()


def test_pause_reports_a_device_that_fails_to_pause_and_keeps_playing(client, default_session):
    """This used to surface as a 500, with the app still showing "playing"
    and nothing saying why."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 30
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "pause", new=AsyncMock(side_effect=OSError("no route"))):
        r = client.post("/pause")

    body = r.json()
    assert body["error"] == "delivery_failed"
    assert body["reason"] == "unreachable"
    assert default_session.state.clock.is_paused is False


def test_resume_returns_an_error_when_the_delivery_reconnect_fails(client, default_session):
    """Matches /play's contract: a JSON {"error": ...} body, not an
    unhandled exception surfacing as a 500 — the device may have gone
    unreachable while paused."""
    default_session.media = SubsonicClient("http://nav")
    default_session.state.clock.is_paused = True
    default_session.state.clock.paused_elapsed = 30.0
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(
        ChromecastDelivery, "play", new=AsyncMock(side_effect=RuntimeError("unreachable"))
    ):
        r = client.post("/resume")

    # Classified rather than the library's raw text — see
    # delivery/errors.py. The technical line still travels as `detail`.
    assert r.json() == {
        "error": "delivery_failed",
        "reason": "unknown",
        "device": "TV",
        "detail": "unreachable",
    }


def test_seek_returns_an_error_when_the_delivery_reconnect_fails(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(
        ChromecastDelivery, "play", new=AsyncMock(side_effect=RuntimeError("unreachable"))
    ):
        r = client.post("/seek", json={"position": 30.0})

    # Classified rather than the library's raw text — see
    # delivery/errors.py. The technical line still travels as `detail`.
    assert r.json() == {
        "error": "delivery_failed",
        "reason": "unknown",
        "device": "TV",
        "detail": "unreachable",
    }


# ── /seek with position_offset ────────────────────────────────────────────────


def test_seek_accounts_for_position_offset(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.position_offset = -4.0

    r = client.post("/seek", json={"position": 50.0})
    assert r.status_code == 200
    # raw wall-clock position should be 50 - (-4) = 54
    assert abs(default_session.state.clock.resume_offset - 54.0) < 0.01

    elapsed = compute_position(default_session)
    assert abs(elapsed - 50.0) < 0.5


def test_seek_near_zero_clamps_raw_position(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.position_offset = 4.0

    client.post("/seek", json={"position": 1.0})
    assert default_session.state.clock.resume_offset == 0.0


# ── /resume + /seek reconnect to radio's own URL, not the track /stream proxy ──
# Radio has no track loaded (current_track stays None — see /play-url), so
# reconnecting via the FFmpeg /stream/{session_id} proxy 204s with nothing to
# play. Regression coverage for that: both must replay radio_info["url"].


def test_resume_reconnects_to_radio_url_not_stream_proxy(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.radio_info = {"title": "Radio FM", "url": "http://stream/radio"}
    default_session.state.active_delivery = ChromecastDelivery("TV")
    default_session.state.clock.is_paused = True

    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r = client.post("/resume")

    assert r.status_code == 200
    play.assert_awaited_once_with(
        "http://stream/radio", "Radio FM", "", None, None, "", "audio/mpeg"
    )


def test_seek_while_playing_reconnects_to_radio_url(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.radio_info = {"title": "Radio FM", "url": "http://stream/radio"}
    default_session.state.active_delivery = ChromecastDelivery("TV")
    default_session.state.clock.is_paused = False

    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        client.post("/seek", json={"position": 0})

    play.assert_awaited_once_with(
        "http://stream/radio", "Radio FM", "", None, None, "", "audio/mpeg"
    )


def test_resume_reconnects_with_the_guessed_content_type_for_an_aac_station(
    client, default_session
):
    # Same regression as test_play_url_passes_the_guessed_content_type_to_the_delivery,
    # for the reconnect path — a resume/seek must not revert an AAC station
    # back to the wrong "audio/mpeg" declaration that started this.
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.radio_info = {"title": "Radio FM", "url": "http://stream/radio.aac"}
    default_session.state.active_delivery = ChromecastDelivery("TV")
    default_session.state.clock.is_paused = True

    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        client.post("/resume")

    play.assert_awaited_once_with(
        "http://stream/radio.aac", "Radio FM", "", None, None, "", "audio/aac"
    )


def test_resume_still_uses_stream_proxy_for_a_regular_track(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.active_delivery = ChromecastDelivery("TV")
    default_session.state.clock.is_paused = True

    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        client.post("/resume")

    url = play.call_args.args[0]
    assert url.startswith("http://") and "/stream/" in url


async def test_start_position_sync_calibrates_and_keeps_resyncing(default_session):
    """Every dispatch path relies on this one call for both: the calibration
    right after the start, and the resync for the rest of the track."""
    target = ChromecastDelivery("TV")
    generation = default_session.state.clock.play_generation
    with (
        patch("core.cast_position.apply_position_offset", new=AsyncMock()) as apply_offset,
        patch("core.cast_position.resync_position_periodically", new=AsyncMock()) as resync,
    ):
        start_position_sync(default_session, target)
        await asyncio.sleep(0)

    apply_offset.assert_awaited_once_with(default_session, target, generation)
    resync.assert_awaited_once_with(default_session, target, generation)


# ── apply_position_offset ──────────────────────────────────────────────────────


class _FixedOffsetDelivery(BaseDelivery):
    """A delivery that can only estimate its own delay. No real one does any
    more — AirPlay was the last, and now derives a position from what it has
    pushed — but FIXED_OFFSET stays as the fallback for a protocol that
    can't, so its branch keeps its own coverage rather than riding on
    whichever delivery happens to use it."""

    FIXED_OFFSET: float = 2.0

    async def play(self, *args, **kwargs) -> None:
        pass

    async def stop(self) -> None:
        pass


def test_apply_position_offset_uses_a_declared_fixed_offset(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = _FixedOffsetDelivery("estimating-device")
    import asyncio

    asyncio.run(apply_position_offset(default_session, target, generation=1))

    assert default_session.state.clock.position_offset == -_FixedOffsetDelivery.FIXED_OFFSET


def test_apply_position_offset_measures_airplay_instead_of_estimating(default_session):
    """Regression guard for the switch away from AirPlay's FIXED_OFFSET.

    AirPlay derives a real position now (see AirPlayDelivery.get_position()),
    so it must take the *measuring* branch. The trap this guards against is
    the half-done version of that change: keeping a FIXED_OFFSET alongside
    the new get_position() short-circuits apply_position_offset() before it
    ever polls, and the measurement is silently never used.

    The numbers are picked so a measured offset can't be mistaken for
    either of the two constants that would otherwise produce one: 3s of
    wall clock against a device 0.5s in lands near -3.0, which is neither
    the old FIXED_OFFSET (-2.0, what a leftover estimate would give) nor
    PROVISIONAL_STARTUP_DELAY (-1.0, what polling that never got a reading
    would leave behind)."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 3.0
    default_session.state.clock.play_generation = 1

    target = AirPlayDelivery("HomePod")
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.5)):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # ~3.5s of wall clock by the time the first poll lands (incl. the 0.5s
    # poll delay) against a device 0.5s in.
    assert -3.3 < default_session.state.clock.position_offset < -2.7


def test_apply_position_offset_calibrates_for_sonos(default_session):
    """Device lags behind the wall clock -> position_offset must be negative."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 5.0
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Küche")
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=1.5)):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # device is ~1.5s in, wall-clock elapsed ~5.5s (incl. the 0.5s poll delay) -> offset ~-4s
    assert -4.5 < default_session.state.clock.position_offset < -3.5


def test_apply_position_offset_ignores_implausible_reading_then_calibrates(
    default_session,
):
    """Regression test: a device reporting a position far ahead of the wall
    clock this early (observed with a DLNA renderer reporting a stale ~56s
    reading mere seconds into a brand new stream) must not get calibrated in
    as a bogus large offset — keep polling for a plausible reading instead."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Wohnzimmer")
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(side_effect=[56.0, 1.5])):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # Must have used the second (plausible) reading, not the bogus first one —
    # a -53s-ish offset would mean this assertion range is wrong.
    assert -1.5 < default_session.state.clock.position_offset < 1.5


def test_apply_position_offset_calibrates_correctly_with_start_position(
    default_session,
):
    """Regression test: connecting mid-track (start_position > 0) must not
    corrupt the calibration. device_pos is relative to the post-seek FFmpeg
    stream (starts near 0), not to the track, so it must be compared against
    wall-clock time since the stream was requested — not since track-relative
    play_start_time, which is backdated by start_position.
    """
    start_position = 10.0
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - start_position
    default_session.state.clock.track_start_position = start_position
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Arbeitszimmer")
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=1.0)):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # device is ~1s into the post-seek stream, ~0.5s of that is the poll delay
    # -> offset should be a small buffering correction, NOT ~-start_position (-10s).
    assert -2.0 < default_session.state.clock.position_offset < 2.0


class TestWholeSecondPositions:
    """A Sonos or DLNA device tells its position in whole seconds, cut off.
    Taken at its word, the lyrics ran up to a second behind the sound."""

    LAG = 1.37

    @pytest.fixture
    def speaker(self, default_session, monkeypatch):
        """Playing LAG seconds behind a clock that only sleep() moves on."""
        now = [1000.0]

        async def sleep(seconds):
            now[0] += seconds

        monkeypatch.setattr("time.time", lambda: now[0])
        monkeypatch.setattr("asyncio.sleep", sleep)
        st = default_session.state
        st.is_streaming = True
        st.clock.start(0.0)
        speaker = SonosDelivery("Küche")
        st.active_delivery = speaker

        async def get_position():
            return int(max(0.0, now[0] - 1000.0 - self.LAG))

        monkeypatch.setattr(speaker, "get_position", get_position)
        monkeypatch.setattr(speaker, "current_uri", AsyncMock(return_value=None))
        monkeypatch.setattr(speaker, "has_stopped", AsyncMock(return_value=False))
        monkeypatch.setattr(speaker, "describe_transport", AsyncMock(return_value=None))
        return speaker

    def test_measures_to_a_fraction_of_a_second(self, default_session, speaker):
        clock = default_session.state.clock
        asyncio.run(apply_position_offset(default_session, speaker, clock.play_generation))
        assert clock.position_offset == pytest.approx(-self.LAG, abs=0.05)

    def test_a_connection_it_only_probes_does_not_move_the_clock(
        self, default_session, speaker, monkeypatch
    ):
        """A Sonos opens a second one at the start of a stream and never plays
        it, but routes/stream.py takes each new one for a reconnect."""
        st = default_session.state
        generation = st.clock.play_generation
        speaker.stream_peer = "speaker"
        played = StreamConnection(generation=generation, peer="speaker")
        st.open_streams = [played]
        told = speaker.get_position

        async def probing_meanwhile():
            if len(st.open_streams) == 1 and time.time() > 1001.0:
                st.open_streams.append(
                    StreamConnection(
                        generation=generation,
                        start=1.0,
                        peer="speaker",
                        last_handoff=played.last_handoff - 1,
                    )
                )
                st.clock.restream_from(1.0)
            return await told()

        monkeypatch.setattr(speaker, "get_position", probing_meanwhile)
        asyncio.run(apply_position_offset(default_session, speaker, generation))
        assert len(st.open_streams) == 2
        assert st.clock.position_offset == pytest.approx(-self.LAG, abs=0.05)

    def test_resync_leaves_an_exact_clock_alone(self, default_session, speaker):
        clock = default_session.state.clock
        clock.set_fixed_offset(-self.LAG - 0.05)

        async def check_all_over_a_second():
            await asyncio.sleep(5)
            for _ in range(20):
                await resync_position_once(default_session, speaker, clock.play_generation)
                await asyncio.sleep(0.05)

        asyncio.run(check_all_over_a_second())
        assert clock.position_offset == -self.LAG - 0.05
        # Nor when the reading is a little old by the time it is here.
        clock.set_fixed_offset(-self.LAG + 0.05)
        asyncio.run(check_all_over_a_second())
        assert clock.position_offset == -self.LAG + 0.05

    def test_a_pause_while_measuring_ends_it(self, default_session, speaker, monkeypatch):
        clock = default_session.state.clock
        told = speaker.get_position

        async def paused_after_a_while():
            position = await told()
            if position >= 1:
                clock.is_paused = True
            return position

        monkeypatch.setattr(speaker, "get_position", paused_after_a_while)
        asyncio.run(apply_position_offset(default_session, speaker, clock.play_generation))
        assert clock.position_offset != pytest.approx(-self.LAG, abs=0.05)


class TestStandsAsideForTheRadioTracker:
    """core/radio_position.py's tracker polls a station's device on its own
    schedule and calibrates the clock from those readings — so for that one
    delivery these two must not ask the same device the same question
    again. A DLNA get_position() is a real SOAP round trip; both polling at
    0.5s for the first ten seconds of a station doubled exactly the traffic
    that tracker's idle interval exists to bring down."""

    def _radio_on(self, session, delivery):
        session.state.is_streaming = True
        session.state.clock.start(0.0)
        session.state.active_delivery = delivery
        session.state.radio_info = {"url": "http://station", "title": "S", "relayed": True}

    def test_the_one_shot_calibration_leaves_a_tracked_device_alone(self, default_session):
        delivery = ChromecastDelivery("TV")
        self._radio_on(default_session, delivery)
        default_session.radio_position_tracker = RadioPositionTracker(
            default_session, delivery, default_session.state.clock.play_generation
        )

        with patch.object(delivery, "get_position", new=AsyncMock(return_value=4.0)) as read:
            asyncio.run(
                apply_position_offset(
                    default_session, delivery, default_session.state.clock.play_generation
                )
            )

        read.assert_not_awaited()
        # Not even the provisional guess: the tracker's own first reading is
        # what sets this now, and a guess written here would be overwritten
        # by it a fraction of a second later anyway.
        assert default_session.state.clock.position_offset == 0.0

    def test_it_still_measures_a_device_no_tracker_covers(self, default_session):
        """A relayed Sonos and an AirPlay station both get no tracker at all
        (core/state.py's first_radio_position_delivery), so for them this is
        still the only thing measuring — and a second delivery alongside a
        tracked one is too."""
        delivery = ChromecastDelivery("TV")
        other = SonosDelivery("Küche")
        self._radio_on(default_session, delivery)
        default_session.radio_position_tracker = RadioPositionTracker(
            default_session, other, default_session.state.clock.play_generation
        )

        with patch.object(delivery, "get_position", new=AsyncMock(return_value=4.0)) as read:
            asyncio.run(
                apply_position_offset(
                    default_session, delivery, default_session.state.clock.play_generation
                )
            )

        read.assert_awaited()

    def test_the_periodic_resync_retires_for_a_tracked_device(self, default_session):
        delivery = ChromecastDelivery("TV")
        self._radio_on(default_session, delivery)
        default_session.radio_position_tracker = RadioPositionTracker(
            default_session, delivery, default_session.state.clock.play_generation
        )

        with patch.object(delivery, "get_position", new=AsyncMock(return_value=4.0)) as read:
            asyncio.run(
                asyncio.wait_for(
                    resync_position_periodically(
                        default_session, delivery, default_session.state.clock.play_generation
                    ),
                    timeout=1.0,
                )
            )

        read.assert_not_awaited()


def test_apply_position_offset_returns_when_nothing_supports_position(default_session):
    """Neither a declared FIXED_OFFSET nor a SUPPORTS_POSITION delivery —
    nothing this function can do anything with, must give up immediately
    rather than loop forever waiting for a reading that can never come."""

    class _NoPositionDelivery(BaseDelivery):
        async def play(self, *args, **kwargs) -> None:
            pass

        async def stop(self) -> None:
            pass

    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = _NoPositionDelivery("mystery-device")
    import asyncio

    asyncio.run(
        asyncio.wait_for(apply_position_offset(default_session, target, generation=1), timeout=1.0)
    )

    assert default_session.state.clock.position_offset == 0.0


def test_apply_position_offset_keeps_polling_while_no_reading_yet(default_session):
    """None ('no reading yet', very common right at track start) must not
    be treated the same as a bogus/negative reading to give up on — just
    keep polling for the next one."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Küche")
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(side_effect=[None, 1.0])):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # Used the second, real reading — didn't give up after the first poll
    # came back empty.
    assert default_session.state.clock.position_offset != -PROVISIONAL_STARTUP_DELAY


def test_apply_position_offset_stops_polling_once_streaming_stops_between_polls(
    default_session,
):
    """Playback can stop externally while this is waiting out a poll
    interval (not while a get_position() call is actually in flight — see
    the dedicated in-flight regression test below) — the top-of-loop
    freshness check must notice on the very next iteration and give up,
    rather than keep polling for the rest of the 10s deadline."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Küche")
    import asyncio

    async def _stop_shortly_after():
        await asyncio.sleep(0.2)
        default_session.state.is_streaming = False

    async def _run():
        await asyncio.gather(
            apply_position_offset(default_session, target, generation=1),
            _stop_shortly_after(),
        )

    with patch.object(target, "get_position", new=AsyncMock(return_value=5.0)):
        asyncio.run(_run())

    # Left at the provisional startup-delay guess set before polling began —
    # never got a plausible reading to calibrate a real offset from.
    assert default_session.state.clock.position_offset == -PROVISIONAL_STARTUP_DELAY


def test_apply_position_offset_discards_stale_reading_that_arrives_after_being_superseded(
    default_session,
):
    """A /play, /seek, or /resume landing while get_position() was still in
    flight must not have its now-stale reading calibrate the *new* stream's
    clock — regression test for the exact race that used to read live as a
    freshly-restarted track's displayed position getting stuck near 0:00
    (see resync_position_once()'s identical guard/comment, which already
    covered this for the periodic resync but not this one-shot startup
    calibration)."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Küche")
    import asyncio

    async def _fake_get_position():
        # A newer /seek completing while this request was in flight.
        default_session.state.clock.play_generation = 2
        return 5.0

    with patch.object(target, "get_position", new=_fake_get_position):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # Left at the provisional guess, not calibrated from the stale reading
    # meant for a generation that's no longer current.
    assert default_session.state.clock.position_offset == -PROVISIONAL_STARTUP_DELAY


def test_apply_position_offset_abandons_fixed_offset_branch_on_track_change(default_session):
    """The FIXED_OFFSET branch must honor the same generation guard as the
    SUPPORTS_POSITION branch below it — a stale task from a superseded
    generation must not stomp the *current* track's clock with a delay
    estimate meant for a track that isn't playing anymore."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    # A new /play already bumped the generation by the time this task gets
    # to run — same setup as test_apply_position_offset_abandons_on_track_change.
    default_session.state.clock.play_generation = 2

    target = _FixedOffsetDelivery("estimating-device")
    import asyncio

    asyncio.run(apply_position_offset(default_session, target, generation=1))

    assert default_session.state.clock.position_offset == 0.0


def test_apply_position_offset_retries_after_a_transient_get_position_error(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    default_session.state.clock.play_generation = 1

    target = SonosDelivery("Küche")
    import asyncio

    with patch.object(
        target,
        "get_position",
        new=AsyncMock(side_effect=[RuntimeError("SOAP fault"), 0.5]),
    ):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    # Used the second, successful reading rather than aborting on the
    # first transient failure.
    assert default_session.state.clock.position_offset != 0.0


def test_apply_position_offset_abandons_on_track_change(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time()
    # A new /play already bumped the generation by the time the
    # calibration task gets to run its first poll.
    default_session.state.clock.play_generation = 2

    target = SonosDelivery("Küche")
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=5.0)):
        asyncio.run(apply_position_offset(default_session, target, generation=1))

    assert default_session.state.clock.position_offset == 0.0


# ── resync_position_once / resync_position_periodically ───────────────────
# Regression coverage for "let me poll the device's own position so an
# external seek — scrubbing on the device's own remote/app instead of
# through Beacon — doesn't leave the displayed position stuck on the old
# wall-clock model" (apply_position_offset above deliberately only
# calibrates once, at track start — see its own docstring).


def test_resync_position_once_ignores_small_drift(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 10.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=10.2)):
        asyncio.run(resync_position_once(default_session, target, 0))

    # 0.2s off wall-clock is ordinary jitter, not a real change — must not
    # have recalibrated at all.
    assert default_session.state.clock.position_offset == 0.0


def test_resync_position_once_keeps_the_reading_for_the_stream_diagnostics(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 10.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=10.2)):
        asyncio.run(resync_position_once(default_session, target, 0))

    generation, at, position, _ = default_session.state.device_reading
    assert (generation, position) == (0, 10.2)
    assert at == pytest.approx(time.time(), abs=1.0)


def _open_connection(session, peer: str, start: float, read_ago: float) -> StreamConnection:
    conn = StreamConnection(
        generation=session.state.clock.play_generation,
        start=start,
        peer=peer,
        last_handoff=time.monotonic() - read_ago,
    )
    session.state.open_streams.append(conn)
    return conn


def _resync_against(session, target, device_pos: float) -> None:
    import asyncio

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=device_pos)),
        patch.object(target, "current_uri", new=AsyncMock(return_value=None)),
        patch.object(target, "describe_transport", new=AsyncMock(return_value=None)),
    ):
        asyncio.run(resync_position_once(session, target, session.state.clock.play_generation))


def test_resync_position_once_ignores_a_probe_connection(default_session):
    """A Sonos starts a stream with GET, HEAD, GET and plays the first
    connection; the second, taken for a reconnect from 2s, re-based the
    clock's stream frame, and everything following the clock ran 2s ahead
    of the sound for the rest of the track."""
    st = default_session.state
    st.is_streaming = True
    st.clock.start(0.0)
    st.clock.play_start_time = time.time() - 100.0
    st.clock.restream_from(2.0)
    target = SonosDelivery("Küche")
    target.stream_peer = "10.0.0.5"
    st.active_delivery = target
    _open_connection(default_session, "10.0.0.5", start=0.0, read_ago=0.0)
    _open_connection(default_session, "10.0.0.5", start=2.0, read_ago=98.0)

    _resync_against(default_session, target, 100.0)

    # Device and clock agree once both count from the connection it plays.
    assert st.clock.track_start_position == 0.0
    assert st.clock.position_offset == pytest.approx(0.0, abs=0.1)


def test_resync_position_once_follows_a_reconnect_the_device_plays(default_session):
    """The other way round: a device that really moved to its new
    connection is measured against that one, even while the old one is
    still open."""
    st = default_session.state
    st.is_streaming = True
    st.clock.start(0.0)
    st.clock.play_start_time = time.time() - 52.0
    target = SonosDelivery("Küche")
    target.stream_peer = "10.0.0.5"
    st.active_delivery = target
    _open_connection(default_session, "10.0.0.5", start=0.0, read_ago=2.0)
    _open_connection(default_session, "10.0.0.5", start=50.0, read_ago=0.0)

    # Two seconds into the stream from 50s: where the clock already is.
    _resync_against(default_session, target, 2.0)

    assert st.clock.track_start_position == 50.0
    assert st.clock.position_offset == pytest.approx(0.0, abs=0.1)


def test_resync_position_once_ignores_another_devices_connection(default_session):
    st = default_session.state
    st.is_streaming = True
    st.clock.start(0.0)
    st.clock.play_start_time = time.time() - 30.0
    target = SonosDelivery("Küche")
    target.stream_peer = "10.0.0.5"
    st.active_delivery = target
    _open_connection(default_session, "10.0.0.5", start=0.0, read_ago=1.0)
    _open_connection(default_session, "10.0.0.9", start=20.0, read_ago=0.0)

    _resync_against(default_session, target, 30.0)

    assert st.clock.track_start_position == 0.0


@pytest.mark.parametrize("old_still_open", [False, True])
def test_resync_position_once_follows_a_late_reconnect_in_a_long_mix(
    default_session, old_still_open
):
    """A mix cast to a Sonos, long past its start: the probe connection from
    the stream's beginning is still open and unread, and the device has
    just reconnected deep into the stream (its position starts over at 0).
    The clock has to stay on the reconnect, not fall back to the probe -
    a clock off by that much holds back every song change follow() makes
    (core/mix_cast.py), while the speaker plays the next song."""
    st = default_session.state
    st.is_streaming = True
    st.mix = object()
    st.clock.start(0.0)
    reconnect_at = 2900.0
    st.clock.play_start_time = time.time() - (reconnect_at + 5.0)
    target = SonosDelivery("Küche")
    target.stream_peer = "10.0.0.5"
    st.active_delivery = target
    # The probe, unread since the stream began.
    _open_connection(default_session, "10.0.0.5", start=2.0, read_ago=reconnect_at + 3.0)
    if old_still_open:
        # The connection played until the drop, not yet noticed as closed.
        _open_connection(default_session, "10.0.0.5", start=0.0, read_ago=6.0)
    # The reconnect, as _on_first_audio() re-bases the clock on it.
    _open_connection(default_session, "10.0.0.5", start=reconnect_at, read_ago=0.0)
    st.clock.restream_from(reconnect_at)
    elapsed_before = st.clock.elapsed()

    _resync_against(default_session, target, 5.0)

    assert st.clock.track_start_position == reconnect_at
    assert st.clock.position_offset == pytest.approx(0.0, abs=0.1)
    assert st.clock.elapsed() == pytest.approx(elapsed_before, abs=0.1)


def test_resync_position_once_ignores_small_drift_on_top_of_large_offset(default_session):
    """Regression for a real prod symptom: once a track has a legitimately
    large standing offset (here -6.0s, e.g. from an earlier real device
    pause), a *further* small drift on top of it must stay ignored the same
    way test_resync_position_once_ignores_small_drift's fresh-offset case
    does — comparing the raw device/wall-clock delta against
    POSITION_RESYNC_THRESHOLD on its own (instead of how much it would
    actually *change* position_offset) recalibrated on every single ~8s
    check once the standing offset itself exceeded the threshold, forever,
    which read live as the position UI jittering nonstop for the rest of
    the track."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 40.0
    default_session.state.clock.position_offset = -6.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    # wall_elapsed ≈ 40.0s; device at 34.3s is delta=-5.7s from that — past
    # POSITION_RESYNC_THRESHOLD on its own, but only 0.3s away from the
    # already-applied -6.0s offset.
    with patch.object(target, "get_position", new=AsyncMock(return_value=34.3)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == -6.0


def test_resync_position_once_recalibrates_on_forward_seek(default_session):
    """A device position well *ahead* of the wall-clock model must still be
    trusted here — unlike apply_position_offset's startup-only guard, this
    is exactly the "skipped forward on the device itself" case this exists
    to catch, not a stale reading to reject."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 10.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=40.0)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset > POSITION_RESYNC_THRESHOLD


def test_resync_position_once_recalibrates_on_backward_seek(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 40.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=10.0)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset < -POSITION_RESYNC_THRESHOLD


def test_resync_position_once_logs_what_the_device_says_about_a_jump(default_session, caplog):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 40.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=3.0)),
        patch.object(target, "current_uri", new=AsyncMock(return_value=None)),
        patch.object(
            target, "describe_transport", new=AsyncMock(return_value="play_mode=REPEAT_ONE")
        ),
        caplog.at_level(logging.INFO),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert "device reports play_mode=REPEAT_ONE" in caplog.text


def test_resync_position_once_still_recalibrates_when_the_device_cannot_describe_itself(
    default_session,
):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 40.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=3.0)),
        patch.object(target, "current_uri", new=AsyncMock(return_value=None)),
        patch.object(target, "describe_transport", new=AsyncMock(side_effect=OSError("gone"))),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset < -POSITION_RESYNC_THRESHOLD


def test_resync_position_once_ignores_reading_past_track_duration(default_session):
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.play_start_time = time.time() - 10.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=500.0)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == 0.0


def test_resync_position_once_ignores_a_reset_to_zero_once_wall_clock_is_past_duration(
    default_session,
):
    """Regression for a real prod symptom: once the wall clock has already
    reached the track's own duration (the ffmpeg-done-early overrun window
    routes/stream.py's _fire_track_end polls through), SonosDelivery's
    get_position() reporting a bare 0:00:00 — what a stopped/idle transport
    with nothing playing looks like, indistinguishable from a genuine
    rewind-to-the-start at the value level alone — must not be trusted as a
    real seek. Recalibrating onto it corrupts position_offset by roughly the
    entire elapsed wall-clock duration, which clock.seconds_until() (read
    directly by _fire_track_end) then reports as a ballooning "remaining"
    estimate instead of ever reaching zero — observed live as a track never
    auto-advancing and its displayed position visibly snapping back to
    0:00 (2026-08-20)."""
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.play_start_time = time.time() - 320.0
    default_session.state.clock.position_offset = -1.07
    target = SonosDelivery("Arbeitszimmer")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.0)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == -1.07


def test_resync_position_once_still_recalibrates_a_real_rewind_well_before_duration(
    default_session,
):
    """The guard above is specifically about wall_elapsed already being at/
    past the track's own duration — a genuine rewind-to-the-start mid-track
    (well short of duration) must still recalibrate normally."""
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.play_start_time = time.time() - 40.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.0)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset < -POSITION_RESYNC_THRESHOLD


def _resync_with_readings(session, target, readings):
    """resync_position_once() once per reading, the wall clock 8s further on
    each time, the way resync_position_periodically() calls it."""
    import asyncio

    st = session.state
    for reading in readings:
        st.clock.play_start_time -= 8.0
        with (
            patch.object(target, "get_position", new=AsyncMock(return_value=reading)),
            patch.object(target, "current_uri", new=AsyncMock(return_value=None)),
            patch.object(target, "describe_transport", new=AsyncMock(return_value=None)),
        ):
            asyncio.run(resync_position_once(session, target, st.clock.play_generation))


def test_resync_position_once_keeps_the_clock_on_a_device_stuck_at_its_first_position(
    default_session,
):
    """A LinkPlay renderer reports 0:00:00 for as long as it plays. Every
    reading was taken for a rewind and pulled the clock back by the whole
    time played (#94)."""
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Song", "Artist", 180, "")
    st.clock.play_start_time = time.time()
    target = SonosDelivery("Küche")
    st.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.0)):
        asyncio.run(apply_position_offset(default_session, target, st.clock.play_generation))
    calibrated = st.clock.position_offset

    _resync_with_readings(default_session, target, [0.0, 0.0, 0.0, 0.0])

    assert st.clock.position_offset == calibrated


def test_resync_position_once_follows_a_rewind_once_the_position_has_moved(default_session):
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Song", "Artist", 180, "")
    st.clock.play_start_time = time.time()
    st.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    st.active_delivery = target

    _resync_with_readings(default_session, target, [8.0, 16.0, 24.0, 8.0])

    assert st.clock.position_offset < -POSITION_RESYNC_THRESHOLD


def test_resync_position_once_starts_over_for_a_new_stream(default_session):
    """A position that moved on the last track says nothing about this one:
    the first reading of the new stream is taken, the repeats are not."""
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Song", "Artist", 180, "")
    st.clock.play_start_time = time.time()
    st.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    st.active_delivery = target
    st.first_device_reading = (st.clock.play_generation - 1, "Küche", 0.0, True)

    _resync_with_readings(default_session, target, [0.0, 0.0, 0.0])

    assert st.clock.position_offset == pytest.approx(-8.0, abs=1.0)


def test_resync_position_once_ignores_a_stop_where_the_audio_sent_ends_after_a_seek(
    default_session,
):
    """A VBR file listed at 455s whose audio, from a seek to 93.4s, ran out
    after 339s: the device stops at 0:00 well short of the listed length,
    which was taken for a rewind and recalibrated every 8s, so the track
    never advanced (#56). The clock is compared in the track's own frame,
    seek included, against where the audio sent ends."""
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Crunchy Granola Suite", "Neil Diamond", 455, "")
    st.clock.start(93.4)
    st.clock.play_start_time -= 340.0
    st.clock.position_offset = -0.9
    st.sent_audio_end = (st.clock.play_generation, 93.4 + 339.0)
    target = SonosDelivery("Study")
    st.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.0)):
        asyncio.run(resync_position_once(default_session, target, st.clock.play_generation))

    assert st.clock.position_offset == -0.9


def test_resync_position_once_ignores_negative_reading(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 10.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=-1.0)):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == 0.0


def test_resync_position_once_ignores_get_position_failure(default_session):
    default_session.state.is_streaming = True
    default_session.state.clock.play_start_time = time.time() - 10.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(side_effect=OSError("unreachable"))):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == 0.0


def test_resync_position_once_discards_reading_superseded_while_in_flight(default_session):
    """Regression for a real prod symptom: get_position() is a genuine
    device round trip (SonosDelivery._get_device()'s SSDP discovery in
    particular), long enough for a /play, /seek, or /resume to land and
    reset the clock for a brand new stream while it was still awaiting a
    reading from the *old* one — e.g. restarting the current track
    mid-playback via the Previous button. Comparing that stale reading
    against the freshly-reset clock must not recalibrate at all, the same
    way a generation mismatch checked *before* the call already prevents
    (see resync_position_periodically's own guard) — observed live as a
    freshly-restarted track's displayed position getting stuck near 0:00."""
    default_session.state.is_streaming = True
    default_session.state.current_track = Track("1", "Song", "Artist", 180, "")
    default_session.state.clock.play_start_time = time.time() - 120.0
    default_session.state.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    async def stale_get_position() -> float:
        # By the time this (the old stream's reading) resolves, a restart
        # has already reset the clock for a brand new stream — same as
        # clock.start(0) would.
        default_session.state.clock.play_generation += 1
        default_session.state.clock.play_start_time = time.time()
        default_session.state.clock.position_offset = 0.0
        return 118.0  # the *old* stream's position, nowhere near the new one

    with patch.object(target, "get_position", new=AsyncMock(side_effect=stale_get_position)):
        asyncio.run(resync_position_once(default_session, target, 0))  # generation 0, now stale

    # Must stay exactly what the restart set it to — not recalibrated
    # against the old stream's leftover reading.
    assert default_session.state.clock.position_offset == 0.0


def test_resync_position_periodically_returns_immediately_without_position(default_session):
    """No SUPPORTS_POSITION delivery at all -> must return before ever
    sleeping/polling, not loop forever waiting for a reading that can never
    come (such a delivery declares a FIXED_OFFSET instead)."""
    default_session.state.is_streaming = True
    target = _FixedOffsetDelivery("estimating-device")
    import asyncio

    asyncio.run(
        asyncio.wait_for(
            resync_position_periodically(default_session, target, generation=1), timeout=1.0
        )
    )


def test_resync_position_periodically_skips_a_relayed_sonos(default_session):
    """Regression coverage: delivery/sonos.py's own _dispatch_uri() rewrites
    a beacon-hosted radio URL onto x-rincon-mp3radio:// (2026-09-04, fixing
    Sonos-only audio dropouts while relayed), and a Sonos dispatched that
    way reports position 0.00s for the whole run. Recalibrating position_
    offset against that constant every POSITION_RESYNC_INTERVAL would pin
    elapsed() near 0 forever — must return immediately instead, without
    ever polling get_position() at all."""
    default_session.state.is_streaming = True
    default_session.state.radio_info = {"title": "Chill FM", "url": "http://x", "relayed": True}
    target = SonosDelivery("Küche")

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.0)) as get_position:
        asyncio.run(
            asyncio.wait_for(
                resync_position_periodically(default_session, target, generation=1), timeout=1.0
            )
        )
    get_position.assert_not_called()


def test_resync_position_periodically_skips_a_proxied_sonos(default_session):
    """Same as above, for the direct-cast retry fallback
    (retry_radio_via_proxy()) that also ends up pointing a Sonos at
    Beacon's own endpoint without `relayed` itself being true."""
    default_session.state.is_streaming = True
    default_session.state.radio_info = {"title": "Chill FM", "url": "http://x", "proxied": True}
    target = SonosDelivery("Küche")

    with patch.object(target, "get_position", new=AsyncMock(return_value=0.0)) as get_position:
        asyncio.run(
            asyncio.wait_for(
                resync_position_periodically(default_session, target, generation=1), timeout=1.0
            )
        )
    get_position.assert_not_called()


async def test_resync_position_periodically_still_polls_a_direct_cast_sonos(default_session):
    """The one case that must keep working: direct-cast (PlayUrlRequest.
    cast_directly) keeps plain http:// and real position feedback."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_generation = 1
    default_session.state.radio_info = {"title": "Chill FM", "url": "http://x", "relayed": False}
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target

    with (
        patch("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01),
        patch("core.cast_position.resync_position_once", new=AsyncMock()) as resync_once,
    ):
        await _run_briefly(resync_position_periodically(default_session, target, generation=1))
    resync_once.assert_called()


async def test_resync_position_periodically_still_polls_a_sonos_playing_a_track(default_session):
    """radio_info is None for a queued track — the skip must not
    accidentally apply there, Sonos tracks always use plain http:// and
    have always had real position feedback."""
    default_session.state.is_streaming = True
    default_session.state.clock.play_generation = 1
    default_session.state.radio_info = None
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target

    with (
        patch("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01),
        patch("core.cast_position.resync_position_once", new=AsyncMock()) as resync_once,
    ):
        await _run_briefly(resync_position_periodically(default_session, target, generation=1))
    resync_once.assert_called()


def test_resync_position_periodically_stops_on_generation_mismatch(default_session, monkeypatch):
    monkeypatch.setattr("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01)
    default_session.state.is_streaming = True
    # A new /play (or /seek, or /resume) already bumped the generation by
    # the time this task gets to run its first check.
    default_session.state.clock.play_generation = 2
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=5.0)) as get_position:
        asyncio.run(
            asyncio.wait_for(
                resync_position_periodically(default_session, target, generation=1), timeout=1.0
            )
        )
    get_position.assert_not_called()


async def _run_briefly(coro) -> None:
    """Runs `coro` (expected to loop forever) for a short bounded window,
    then cancels it — used below to assert on behavior *during* a few loop
    iterations of resync_position_periodically(), which otherwise never
    returns on its own within a single test."""
    task = asyncio.ensure_future(coro)
    try:
        await asyncio.wait_for(asyncio.shield(task), timeout=0.05)
    except TimeoutError:
        pass
    finally:
        task.cancel()
        with contextlib.suppress(asyncio.CancelledError):
            await task


async def test_resync_position_periodically_calls_resync_once_per_interval(
    default_session, monkeypatch
):
    monkeypatch.setattr("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01)
    default_session.state.is_streaming = True
    default_session.state.clock.play_generation = 1
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target

    with patch("core.cast_position.resync_position_once", new=AsyncMock()) as resync_once:
        await _run_briefly(resync_position_periodically(default_session, target, generation=1))

    resync_once.assert_awaited()


async def test_resync_position_periodically_stops_once_its_device_is_dropped(
    default_session, monkeypatch
):
    """The prod 2026-08-29 13:09 bug: moving a cast from one room to another
    (join the new one, /device-stop the old one) leaves this task polling the
    room that was just stopped. It has to retire itself on that, because
    /device-stop deliberately does not touch play_generation — nothing about
    the stream changed, only who receives it — so the generation check alone
    never fires."""
    monkeypatch.setattr("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01)
    st = default_session.state
    st.is_streaming = True
    st.clock.play_generation = 1
    stopped = SonosDelivery("Arbeitszimmer")
    remaining = SonosDelivery("Wohnzimmer")
    st.active_delivery = DeliveryManager.from_deliveries([stopped, remaining])

    with patch("core.cast_position.resync_position_once", new=AsyncMock()) as resync_once:
        # Drop `stopped` out of the session the way /device-stop does.
        st.active_delivery = remaining
        await _run_briefly(resync_position_periodically(default_session, stopped, generation=1))

    resync_once.assert_not_awaited()


async def test_resync_position_periodically_keeps_polling_a_device_still_targeted(
    default_session, monkeypatch
):
    """Mirror of the test above — stopping some *other* device must not
    retire the task for one this session is still playing to."""
    monkeypatch.setattr("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01)
    st = default_session.state
    st.is_streaming = True
    st.clock.play_generation = 1
    kept = SonosDelivery("Wohnzimmer")
    st.active_delivery = DeliveryManager.from_deliveries([kept, SonosDelivery("Küche")])

    with patch("core.cast_position.resync_position_once", new=AsyncMock()) as resync_once:
        st.active_delivery = kept
        await _run_briefly(resync_position_periodically(default_session, kept, generation=1))

    resync_once.assert_awaited()


def test_resync_position_once_discards_a_device_dropped_while_in_flight(default_session):
    """get_position() is a real device round trip (a fresh SSDP discover,
    easily a second) — a /device-stop landing inside that window must not
    recalibrate off the stopped device's reading, same as the generation
    guard next to it. Without this, the 0:00:00 a stopped Sonos reports
    would drag position_offset by the whole elapsed time."""
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Song", "Artist", 180, "")
    st.clock.play_start_time = time.time() - 40.0
    st.clock.position_offset = 0.0
    stopped = SonosDelivery("Arbeitszimmer")
    st.active_delivery = stopped

    async def _drop_then_report() -> float:
        # Exactly what /device-stop does mid-round-trip: hand the session to
        # the remaining device, leave play_generation alone.
        st.active_delivery = SonosDelivery("Wohnzimmer")
        return 0.0

    with patch.object(stopped, "get_position", new=AsyncMock(side_effect=_drop_then_report)):
        asyncio.run(resync_position_once(default_session, stopped, 0))

    assert st.clock.position_offset == 0.0


# Somebody else putting something on the speaker - another app, another
# Beacon - drops its position to ~0 exactly like a rewind on the speaker
# itself; only the URI it plays tells the two apart (issue #56).


def _rewound_on_the_device(default_session):
    st = default_session.state
    st.is_streaming = True
    st.current_track = Track("1", "Song", "Artist", 171, "")
    st.clock.play_start_time = time.time() - 56.0
    st.clock.position_offset = 0.0
    target = SonosDelivery("Küche")
    st.active_delivery = target
    return target


def test_resync_leaves_the_clock_alone_when_the_device_plays_something_else(
    default_session, caplog
):
    target = _rewound_on_the_device(default_session)

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=7.0)),
        patch.object(
            target, "current_uri", new=AsyncMock(return_value="http://10.0.0.9:8000/other.mp3")
        ),
        caplog.at_level("INFO", logger="connect.playback"),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == 0.0
    assert "other.mp3" in caplog.text


def _stopped_by_itself(default_session, target):
    """One resync finds it playing at 56s, the next one stopped at 0:00."""
    own = stream_url(default_session.session_id, "audio/mpeg")
    with (
        patch.object(target, "get_position", new=AsyncMock(side_effect=[56.0, 0.0])),
        patch.object(target, "current_uri", new=AsyncMock(return_value=own)),
        patch.object(target, "has_stopped", new=AsyncMock(return_value=True)),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))
        default_session.state.clock.play_start_time -= 8.0
        asyncio.run(resync_position_once(default_session, target, 0))


def test_a_device_that_stopped_does_not_pull_the_clock_to_its_start(default_session):
    target = _rewound_on_the_device(default_session)
    _stopped_by_itself(default_session, target)
    assert default_session.state.clock.elapsed() == pytest.approx(64.0, abs=0.5)


def test_an_interruption_is_resumed_from_where_the_device_last_played(default_session):
    target = _rewound_on_the_device(default_session)
    _stopped_by_itself(default_session, target)
    asyncio.run(mark_interrupted(default_session))
    assert default_session.state.clock.resume_offset == pytest.approx(56.0, abs=0.5)


def test_one_of_several_speakers_stopping_does_not_say_where_the_others_are(default_session):
    target = _rewound_on_the_device(default_session)
    default_session.state.active_delivery = DeliveryManager([target, SonosDelivery("Bad")])
    _stopped_by_itself(default_session, target)
    asyncio.run(mark_interrupted(default_session))
    assert default_session.state.clock.resume_offset == pytest.approx(64.0, abs=0.5)


def test_resync_follows_a_rewind_on_this_sessions_own_stream(default_session):
    target = _rewound_on_the_device(default_session)
    own = stream_url(default_session.session_id, "audio/mpeg")

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=7.0)),
        patch.object(target, "current_uri", new=AsyncMock(return_value=own)),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert default_session.state.clock.position_offset == pytest.approx(-49.0, abs=0.5)


def test_resync_counts_the_uri_lookup_as_time_the_device_played_on(default_session):
    """The URI is a second device round trip after the position was read;
    calibrating the old reading against the later clock would put the
    offset off by however long that took."""
    target = _rewound_on_the_device(default_session)
    st = default_session.state
    own = stream_url(default_session.session_id)

    async def _slow_lookup():
        st.clock.play_start_time -= 3.0  # three seconds pass
        return own

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=7.0)),
        patch.object(target, "current_uri", new=AsyncMock(side_effect=_slow_lookup)),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert st.clock.position_offset == pytest.approx(-49.0, abs=0.5)


def test_resync_discards_a_reading_superseded_during_the_uri_lookup(default_session):
    target = _rewound_on_the_device(default_session)
    st = default_session.state

    async def _seek_meanwhile():
        st.clock.play_generation += 1
        return stream_url(default_session.session_id)

    with (
        patch.object(target, "get_position", new=AsyncMock(return_value=7.0)),
        patch.object(target, "current_uri", new=AsyncMock(side_effect=_seek_meanwhile)),
    ):
        asyncio.run(resync_position_once(default_session, target, 0))

    assert st.clock.position_offset == 0.0


def test_resync_position_periodically_skips_polling_while_paused(default_session, monkeypatch):
    monkeypatch.setattr("core.cast_position.POSITION_RESYNC_INTERVAL", 0.01)
    default_session.state.is_streaming = True
    default_session.state.clock.play_generation = 1
    default_session.state.clock.is_paused = True
    target = SonosDelivery("Küche")
    default_session.state.active_delivery = target
    import asyncio

    with patch.object(target, "get_position", new=AsyncMock(return_value=5.0)) as get_position:
        asyncio.run(
            _run_briefly(resync_position_periodically(default_session, target, generation=1))
        )
    get_position.assert_not_called()


# ── a track end nobody reported ──────────────────────────────────────────────


def _orphaned_session(session, *, duration=229, elapsed=None, connections=0):
    """A session in the state a superseded-but-still-feeding stream leaves
    behind: the track played to its end, the generator that fed it declined
    to report that (older play_generation, see core/queue_advance.py's
    advance_or_end), and nothing else did either."""
    st = session.state
    session.media = SubsonicClient("http://nav")
    st.is_streaming = True
    st.track_ended = False
    st.current_track = Track("1", "Hypnotize", "The Notorious B.I.G.", duration, "")
    st.active_delivery = SonosDelivery("Arbeitszimmer")
    st.active_stream_connections = connections
    past = duration + ORPHANED_TRACK_GRACE_SECONDS + 5 if elapsed is None else elapsed
    st.clock.play_start_time = time.time() - past
    return st


def test_finishes_a_track_whose_end_was_never_reported(default_session):
    """The whole point: without this, `ended` never reaches any client, so
    playback stays "playing" forever — the visualizer freezes on its last
    frame and the resync loop keeps polling a stopped speaker."""
    st = _orphaned_session(default_session)

    assert asyncio.run(finish_orphaned_track(default_session, st.clock.play_generation)) is True
    assert st.track_ended is True
    assert st.is_streaming is False


def test_leaves_a_track_alone_while_a_stream_connection_is_still_open(default_session):
    """A device still pulling bytes is still playing, however far past the
    nominal duration the wall clock has got — a duration read from a VBR
    file's own header can simply be wrong."""
    st = _orphaned_session(default_session, connections=1)

    assert asyncio.run(finish_orphaned_track(default_session, st.clock.play_generation)) is False
    assert st.track_ended is False
    assert st.is_streaming is True


def test_leaves_a_track_alone_until_well_past_its_end(default_session):
    """The normal end (core/queue_advance.py's advance_or_end) fires within a
    second or two of the duration, and the ffmpeg-done-early overrun window
    sits right at it — this backstop must not race either of them."""
    st = _orphaned_session(default_session, elapsed=230)

    assert asyncio.run(finish_orphaned_track(default_session, st.clock.play_generation)) is False
    assert st.track_ended is False


def test_leaves_radio_alone(default_session):
    """A station has no duration to be past and no end to report."""
    st = _orphaned_session(default_session)
    st.current_track = Track("radio", "Some station", "", 0, "")

    assert asyncio.run(finish_orphaned_track(default_session, st.clock.play_generation)) is False
    assert st.track_ended is False


def test_play_dispatches_a_url_ending_in_the_output_formats_extension(client, default_session):
    """What the device is told to expect and what the URL says it will get
    come from the same resolved format — a renderer reading the URL rather
    than the Content-Type header has to arrive at the same answer."""
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    track = Track(id="1", title="Test Song", artist="Test Artist", duration=180)
    flac = OutputFormat(ffmpeg_args=["-acodec", "copy", "-f", "flac"], content_type="audio/flac")

    with (
        patch.object(default_session.media, "get_track", return_value=track),
        patch("routes.playback.resolve_output_format", new=AsyncMock(return_value=flac)),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        client.post(
            "/play",
            json={"song_ids": ["1"], "target_name": "TV", "target_type": "chromecast"},
        )

    url, *_ = play.await_args.args
    assert url.endswith("/stream/default.flac")
    assert play.await_args.args[-1] == "audio/flac"


# ── playback_error_reporter ──────────────────────────────────────────────────


async def test_a_track_cut_off_part_way_is_offered_to_resume(default_session):
    from delivery import AirPlayDelivery
    from delivery.base import PlaybackFailure
    from routes.playback import playback_error_reporter

    default_session.state.is_streaming = True
    failure = PlaybackFailure(AirPlayDelivery("HomePod"), ConnectionError("gone"), interrupted=True)
    with patch.object(default_session.event_bus, "broadcast", new=AsyncMock()) as broadcast:
        await playback_error_reporter(default_session)(failure)

    status = broadcast.await_args.args[0]
    assert status["interrupted"] is True
    assert status.get("delivery_error") is None
    assert default_session.state.is_streaming is False


async def test_a_start_that_never_happened_says_why_without_offering_to_resume(default_session):
    """AirPlay's play() has already answered "playing" by the time the device
    refuses the stream, so this broadcast is the only way the app hears of it."""
    from pyatv import exceptions as pyatv_exceptions

    from delivery import AirPlayDelivery
    from delivery.base import PlaybackFailure
    from routes.playback import playback_error_reporter

    default_session.state.is_streaming = True
    refusal = pyatv_exceptions.AuthenticationError("not authenticated")
    failure = PlaybackFailure(AirPlayDelivery("HomePod"), refusal, interrupted=False)
    with patch.object(default_session.event_bus, "broadcast", new=AsyncMock()) as broadcast:
        await playback_error_reporter(default_session)(failure)

    status = broadcast.await_args.args[0]
    assert not status.get("interrupted")
    assert status["delivery_error"]["reason"] == "needs_pairing"
    assert status["delivery_error"]["device"] == "HomePod"
    assert default_session.state.is_streaming is False


def test_a_failed_resume_stays_paused_and_can_be_tried_again(client, default_session):
    default_session.media = SubsonicClient("http://nav")
    st = default_session.state
    st.active_delivery = ChromecastDelivery("TV")
    st.clock.start(0.0)
    st.clock.position_offset = -2.0
    st.clock.pause(30.0)
    play = AsyncMock(side_effect=RuntimeError("unreachable"))

    with (
        patch.object(ChromecastDelivery, "play", new=play),
        patch.object(default_session.event_bus, "broadcast", new=AsyncMock()) as broadcast,
    ):
        client.post("/resume")
        assert st.clock.is_paused
        assert st.clock.elapsed() == 30.0
        assert st.clock.resume_offset == 32.0
        broadcast.assert_awaited_once()
        client.post("/resume")

    assert play.await_count == 2
