"""Tests for casting with transitions on (core/mix_cast.py and its hooks
in routes/playback.py and routes/stream.py).

The mix itself is core/mix_engine.py's and is tested there. What matters
here is the session around it: that a mix is set up only when asked for,
that the clock counts stream time and the position is mapped back to a
song, that song changes are followed and the end is reported, and that
anything done by hand starts a new mix.

Decks are replaced with silent stand-ins: nothing here may start ffmpeg.
"""

import asyncio
from dataclasses import replace
from unittest.mock import AsyncMock, patch

import pytest

import core.mix_engine as me
from core import mix_cast, queue_advance
from core.cast_position import finish_orphaned_track, resync_position_once
from core.mix_engine import MixEngine, MixItem
from core.mix_timeline import SAMPLE_RATE
from core.queue_jump import advance_now, jump_to
from core.session import build_status_dict, compute_position
from core.state import CastListen
from core.stream_disconnect import resume_after_interruption
from core.streamer import FALLBACK_FORMAT, REASON_TRANSITIONS, OutputFormat, resolve_mix_format
from delivery import ChromecastDelivery, DlnaDelivery
from media import Track
from media.base import ReplayGain

SR = SAMPLE_RATE
TRACKS = {
    str(i): Track(id=str(i), title=f"Song {i}", artist="Artist", duration=180, album="Album")
    for i in range(1, 5)
}
GAPLESS = {"mode": "gapless", "crossfade_seconds": 10}


class SilentDeck:
    """A deck whose decoder never delivers - enough for everything here."""

    def __init__(self, item, start, url_fn=None):
        self.item = item
        self.start = start
        self.produced = False
        self.decoder_done = False
        self.closed = False

    @property
    def position(self):
        return self.start

    @property
    def finished(self):
        return False

    @property
    def available(self):
        return 0

    def discard(self, frames):
        pass

    def open(self):
        pass

    def close(self):
        self.closed = True

    def take(self, frames):
        return b""


@pytest.fixture(autouse=True)
def _silent_decks(monkeypatch):
    monkeypatch.setattr(me, "Deck", SilentDeck)


@pytest.fixture
def media(client, default_session):
    client.post("/config", json={"url": "http://nav:4533", "credential": "x"})
    with (
        patch.object(default_session.media, "get_track", side_effect=lambda i: TRACKS[i]),
        patch.object(default_session.media, "get_stream_url", side_effect=lambda i: f"u/{i}"),
    ):
        yield
    default_session.stop_mix()


def _play(client, **extra):
    body = {
        "song_ids": ["1", "2", "3"],
        "target_name": "TV",
        "target_type": "chromecast",
        "transitions": GAPLESS,
        **extra,
    }
    return client.post("/play", json=body)


# ── /play ──────────────────────────────────────────────────────────────────


def test_without_transitions_no_mix_is_ever_made(client, default_session, media):
    for song, transitions in (("1", None), ("2", {"mode": "off"})):
        with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
            _play(client, song_ids=[song], transitions=transitions)
        assert default_session.state.mix is None
        assert play.await_args.args[4] == 180.0
        assert default_session.state.clock.resume_offset == 0.0


def test_with_transitions_one_endless_stream_is_dispatched(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r = _play(client, start_position=30)
    assert r.json()["status"] == "playing"
    st = default_session.state
    assert st.mix is not None and st.mix.started
    assert st.mix.first.song_id == "1" and st.mix.start_position == 30
    url, *_rest = play.await_args.args
    # No length: the stream goes on with the queue.
    assert play.await_args.args[4] is None
    assert url.endswith(".aac")
    assert build_status_dict(default_session)["stream_info"]["transcode_reason"] == (
        REASON_TRANSITIONS
    )
    # The clock counts stream time from 0; the position is the song's.
    assert st.clock.elapsed() < 1.0
    assert compute_position(default_session) == pytest.approx(30, abs=1.0)


def test_the_first_song_plays_at_the_gain_it_was_sent_with(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client, gain=0.5, song_hints={"1": {"gain": 0.9}, "2": {"gain": 0.7}})
    st = default_session.state
    assert st.mix.first.gain == 0.5
    assert st.song_hints["2"]["gain"] == 0.7


def test_a_refused_dispatch_leaves_the_previous_mix_playing(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    first = default_session.state.mix
    with patch.object(ChromecastDelivery, "play", new=AsyncMock(side_effect=OSError("gone"))):
        r = _play(client, song_ids=["3"])
    assert "error" in r.json()
    assert default_session.state.mix is first and not first.stopped


def test_a_new_play_ends_the_previous_mix(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
        first = default_session.state.mix
        _play(client, song_ids=["3"])
    assert first.stopped
    assert default_session.state.mix.first.song_id == "3"


def test_playing_without_transitions_after_a_mix_ends_it(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
        first = default_session.state.mix
        _play(client, song_ids=["3"], transitions=None)
    assert first.stopped and default_session.state.mix is None


def test_a_duplicate_play_keeps_the_mix_the_device_is_reading(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client)
        first = default_session.state.mix
        _play(client)
    play.assert_awaited_once()
    assert default_session.state.mix is first and not first.stopped


@pytest.mark.parametrize("first, second", [(GAPLESS, None), (None, GAPLESS)])
def test_switching_transitions_right_after_a_play_reaches_the_device(
    client, default_session, media, first, second
):
    """The same song on the same device, but a different stream: taken for a
    repeated request, the device went on reading one that was not there."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client, transitions=first)
        _play(client, transitions=second)
    assert play.await_count == 2


def test_a_play_right_after_another_mix_took_the_device_reaches_it(
    client, default_session, media, no_waveforms
):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client)
        client.post("/seek", json={"position": 60})
        _play(client)
    assert play.await_count == 3
    assert default_session.state.mix.start_position == 0


def test_a_paused_play_holds_the_mix_without_starting_it(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client, paused=True, start_position=42)
    play.assert_not_awaited()
    st = default_session.state
    assert not st.mix.started
    assert compute_position(default_session) == 42.0


# ── By hand: pause, resume, seek, skip, stop ───────────────────────────────


def test_pause_freezes_the_mix_at_its_stream_time(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    with patch.object(ChromecastDelivery, "pause", new=AsyncMock()):
        client.post("/pause")
    st = default_session.state
    assert st.mix.paused
    # Stream time, not the song's position (which is 0 here as well): a
    # second at most, the startup delay the clock assumes for a new stream.
    assert st.clock.is_paused and st.clock.resume_offset <= 1.5


def test_resume_starts_a_new_mix_where_the_pause_was(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client, paused=True, start_position=42)
        first = default_session.state.mix
        client.post("/resume")
    play.assert_awaited_once()
    st = default_session.state
    assert first.stopped
    assert st.mix.first.song_id == "1" and st.mix.start_position == 42.0
    assert st.mix.started and not st.clock.is_paused


def test_seek_starts_a_new_mix_from_the_same_song(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client)
        first = default_session.state.mix
        r = client.post("/seek", json={"position": 99})
    assert r.json() == {"position": 99}
    assert play.await_count == 2
    assert first.stopped
    assert default_session.state.mix.start_position == 99


def test_seek_while_paused_stays_paused(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client, paused=True)
        client.post("/seek", json={"position": 60})
    play.assert_not_awaited()
    st = default_session.state
    assert st.clock.is_paused
    assert compute_position(default_session) == 60.0


def test_stop_ends_the_mix(client, default_session, media):
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()),
    ):
        _play(client)
        mix = default_session.state.mix
        client.post("/stop")
    assert mix.stopped and default_session.state.mix is None


def test_a_queue_edit_reaches_the_mix(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    with patch.object(MixEngine, "queue_changed") as changed:
        client.post(
            "/queue",
            json={"song_ids": ["1", "3"], "queue_index": 0, "song_hints": {"3": {"gain": 0.8}}},
        )
    changed.assert_called_once()
    assert default_session.state.song_hints["3"]["gain"] == 0.8


def test_play_and_queue_remember_the_replay_gain_mode(client, default_session, media):
    """For the songs connect starts by itself. A client that does not send
    it leaves the mode alone rather than switching ReplayGain off."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client, replay_gain_mode="album")
    assert default_session.state.replay_gain_mode == "album"
    client.post("/queue", json={"song_ids": ["1", "3"], "queue_index": 0})
    assert default_session.state.replay_gain_mode == "album"
    client.post(
        "/queue", json={"song_ids": ["1", "3"], "queue_index": 0, "replay_gain_mode": "song"}
    )
    assert default_session.state.replay_gain_mode == "song"


async def test_a_party_skip_starts_a_new_mix_at_the_next_song(default_session):
    st = default_session.state
    st.queue, st.queue_index, st.is_streaming = ["1", "2"], 0, True
    st.active_delivery = ChromecastDelivery("TV")
    st.mix = MixEngine(MixItem("1", 0, payload=TRACKS["1"]), 0.0, AsyncMock(), AsyncMock())
    with (
        patch.object(default_session.media, "get_track", side_effect=lambda i: TRACKS[i]),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        assert await advance_now(default_session)
    play.assert_awaited_once()
    assert st.mix.first.song_id == "2" and st.queue_index == 1
    default_session.stop_mix()


async def test_resuming_after_an_interruption_starts_where_it_stopped(default_session):
    st = default_session.state
    st.active_delivery = ChromecastDelivery("TV")
    st.current_track = TRACKS["1"]
    st.queue = ["1", "2"]
    mix = MixEngine(MixItem("1", 0, payload=TRACKS["1"]), 10.0, AsyncMock(), AsyncMock())
    st.mix = mix
    st.clock.start(0.0)
    st.clock.pause(5.0)
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        assert await resume_after_interruption(default_session)
    play.assert_awaited_once()
    assert mix.stopped
    assert st.mix.start_position == pytest.approx(15.0)
    default_session.stop_mix()


# ── The stream and the clock ───────────────────────────────────────────────


def test_a_device_connecting_is_served_the_mix(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    default_session.state.clock.resume_offset = 3.0

    async def fake_mix_audio(mix, start_time, fmt, curve=None):
        assert start_time == 3.0
        yield b"mixed"

    with (
        patch("routes.stream.stream_tracks") as single_song,
        patch.object(mix_cast, "mix_audio", side_effect=fake_mix_audio),
    ):
        r = client.get(f"/stream/{default_session.session_id}")
    assert r.content == b"mixed"
    single_song.assert_not_called()


def test_a_device_in_the_mix_hears_a_curve_changed_afterwards(client, default_session, media):
    """The equalizer in a mix is live: what the stream is handed answers the
    curve as it stands, not as it stood when the device connected."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    curves = []

    async def fake_mix_audio(mix, start_time, fmt, curve=None):
        curves.append(curve)
        yield b"mixed"

    with patch.object(mix_cast, "mix_audio", side_effect=fake_mix_audio):
        client.get(f"/stream/{default_session.session_id}")
    assert curves[0]() == []
    bass = [{"frequency": 62.0, "gain": 6.0, "q": 1.41}]
    client.post("/equalizers", json={"equalizers": {"chromecast:TV": bass}})
    assert curves[0]() == bass
    default_session.stop_mix()


def test_the_position_is_mapped_through_the_timeline(default_session):
    st = default_session.state
    mix = MixEngine(MixItem("1", 0), 50.0, AsyncMock(), AsyncMock())
    mix.timeline.mark(10 * SR, "2", 1, 0.0, playing=True)
    st.mix, st.is_streaming, st.current_track = mix, True, TRACKS["2"]
    st.clock.start(12.0)
    assert compute_position(default_session) == pytest.approx(2.0, abs=0.2)
    st.clock.start(4.0)
    st.current_track = TRACKS["1"]
    assert compute_position(default_session) == pytest.approx(54.0, abs=0.2)


def test_the_status_says_which_changes_the_listener_has_heard(default_session):
    st = default_session.state
    mix = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    mix._committed.append({"song_id": "1", "at": 10.0})
    st.mix, st.is_streaming, st.current_track = mix, True, TRACKS["1"]
    for elapsed, passed in ((4.0, False), (12.0, True)):
        st.clock.start(elapsed)
        assert build_status_dict(default_session)["transitions"][0]["passed"] is passed


def test_the_status_says_when_the_next_song_is_settled(default_session):
    st = default_session.state
    assert build_status_dict(default_session)["next_locked"] is False
    mix = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    mix.timeline.mark(10 * SR, "2", 1, 0.0, playing=True)
    st.mix, st.is_streaming, st.current_track = mix, True, TRACKS["1"]
    st.clock.start(4.0)
    assert build_status_dict(default_session)["next_locked"] is True
    st.clock.start(12.0)
    assert build_status_dict(default_session)["next_locked"] is False


async def test_a_device_position_past_the_song_is_not_ignored_in_a_mix(default_session):
    """A mix's device position is the whole stream's - long past the song
    it started on."""
    st = default_session.state
    st.is_streaming, st.current_track = True, TRACKS["1"]
    st.mix = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    st.clock.start(0.0)
    st.clock.play_start_time -= 400.0  # 400s into the stream
    device = ChromecastDelivery("TV")
    st.active_delivery = device
    with patch.object(device, "get_position", new=AsyncMock(return_value=405.0)):
        await resync_position_once(default_session, device, st.clock.play_generation)
    assert st.clock.position_offset == pytest.approx(5.0, abs=0.5)


async def test_a_mix_is_never_closed_out_as_an_orphaned_song(default_session):
    st = default_session.state
    st.is_streaming, st.current_track = True, TRACKS["1"]
    st.mix = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    st.clock.start(0.0)
    st.clock.play_start_time -= 1000.0  # far past the first song's 180s
    assert not await finish_orphaned_track(default_session, st.clock.play_generation)
    assert st.is_streaming


# ── Following the mix ──────────────────────────────────────────────────────


async def test_follow_moves_the_session_on_when_the_next_song_is_heard(default_session):
    st = default_session.state
    st.queue, st.queue_index, st.is_streaming = ["1", "2"], 0, True
    st.current_track = TRACKS["1"]
    first, second = MixItem("1", 0, payload=TRACKS["1"]), MixItem("2", 1, 0.6, payload=TRACKS["2"])
    mix = MixEngine(first, 0.0, AsyncMock(), AsyncMock())
    mix.timeline.mark(int(0.1 * SR), "2", 1, 0.0, playing=True, payload=second)
    st.mix = mix
    st.clock.start(0.0)
    events = default_session.event_bus.subscribe()
    task = asyncio.create_task(mix_cast.follow(default_session, mix))
    async with asyncio.timeout(3):
        while st.current_track is not TRACKS["2"]:
            await asyncio.sleep(0.02)
    assert st.queue_index == 1 and st.current_track_gain == 0.6
    assert not events.empty()
    st.mix = None
    task.cancel()


async def test_the_song_change_goes_out_with_the_new_songs_position(default_session):
    """Moments after a position resync the clock is still blending the new
    offset in: the switch was timed on the full offset, the position read
    on the blended one, and the status paired the new song with where the
    old one stood - until the next status, a second or two later."""
    st = default_session.state
    st.queue, st.queue_index, st.is_streaming = ["1", "2"], 0, True
    st.current_track = TRACKS["1"]
    second = MixItem("2", 1, payload=TRACKS["2"])
    mix = MixEngine(MixItem("1", 0, payload=TRACKS["1"]), 100.0, AsyncMock(), AsyncMock())
    mix.timeline.mark(SR, "2", 1, 5.0, playing=True, payload=second)
    st.mix = mix
    st.clock.start(0.0)
    st.clock.calibrate(0.8)  # the device runs 0.8s ahead, blended in over 2s
    events = default_session.event_bus.subscribe()
    task = asyncio.create_task(mix_cast.follow(default_session, mix))
    async with asyncio.timeout(3):
        status = await events.get()
    assert status["current_song_index"] == 1
    # Neither the old song's place nor late: the change goes out on time.
    assert status["elapsed"] == pytest.approx(5.0, abs=0.05)
    st.mix = None
    task.cancel()


async def test_follow_reports_the_end_of_the_mix(default_session):
    st = default_session.state
    st.is_streaming, st.current_track = True, TRACKS["1"]
    mix = MixEngine(MixItem("1", 0, payload=TRACKS["1"]), 0.0, AsyncMock(), AsyncMock())
    mix.timeline.mark_end(int(0.05 * SR))
    st.mix = mix
    st.clock.start(0.0)
    async with asyncio.timeout(3):
        await mix_cast.follow(default_session, mix)
    assert not st.is_streaming and st.track_ended


def _ending_mix(session, queue) -> MixEngine:
    st = session.state
    mix = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    mix.timeline.mark_end(1)
    st.mix, st.is_streaming, st.current_track = mix, True, TRACKS["1"]
    st.queue, st.queue_index = queue, 0
    st.clock.start(1.0)
    return mix


async def test_a_song_queued_after_the_end_was_rendered_still_plays(default_session, media):
    mix = _ending_mix(default_session, ["1", "2"])
    with patch.object(MixEngine, "start"):
        await asyncio.wait_for(mix_cast.follow(default_session, mix), 5)
    st = default_session.state
    assert (st.track_ended, st.is_streaming) == (False, True)
    assert (st.current_track.id, st.queue_index) == ("2", 1)
    assert st.mix is not mix
    st.mix.stop()


async def test_a_mix_that_gave_up_is_not_started_again(default_session, media):
    mix = _ending_mix(default_session, ["1", "2"])
    mix._failed_in_a_row = 3
    await asyncio.wait_for(mix_cast.follow(default_session, mix), 5)
    assert default_session.state.track_ended is True


async def test_follow_applies_a_change_it_slept_past(default_session):
    """A change the clock is already beyond (a stalled loop) is still
    applied, not skipped over for the one after it."""
    st = default_session.state
    st.queue, st.is_streaming = ["1", "2", "3"], True
    second = MixItem("2", 1, payload=TRACKS["2"])
    third = MixItem("3", 2, payload=TRACKS["3"])
    mix = MixEngine(MixItem("1", 0, payload=TRACKS["1"]), 0.0, AsyncMock(), AsyncMock())
    mix.timeline.mark(SR, "2", 1, 0.0, playing=True, payload=second)
    mix.timeline.mark(600 * SR, "3", 2, 0.0, playing=True, payload=third)
    st.mix = mix
    st.clock.start(5.0)
    task = asyncio.create_task(mix_cast.follow(default_session, mix))
    async with asyncio.timeout(3):
        while st.current_track is not TRACKS["2"]:
            await asyncio.sleep(0.02)
    st.mix = None
    task.cancel()


# ── The next song ──────────────────────────────────────────────────────────


async def _next(session, current, **state):
    for key, value in state.items():
        setattr(session.state, key, value)
    with patch.object(session.media, "get_track", side_effect=lambda i: TRACKS[i]):
        return await mix_cast.next_item(session, current)


async def test_the_next_song_follows_the_queue(default_session):
    item = await _next(default_session, MixItem("1", 0), queue=["1", "2"])
    assert (item.song_id, item.queue_index, item.payload) == ("2", 1, TRACKS["2"])


async def test_the_next_song_is_found_after_the_queue_was_rearranged(default_session):
    item = await _next(default_session, MixItem("2", 1), queue=["3", "4", "2", "1"])
    assert (item.song_id, item.queue_index) == ("1", 3)


async def test_a_song_queued_twice_goes_on_from_the_place_it_played_at(default_session):
    queue = ["1", "2", "3", "1", "4"]
    item = await _next(default_session, MixItem("1", 3), queue=queue)
    assert (item.song_id, item.queue_index) == ("4", 4)
    # One song further up was taken out: the nearer of the two is meant.
    item = await _next(default_session, MixItem("1", 4), queue=queue)
    assert (item.song_id, item.queue_index) == ("4", 4)


async def test_repeat_one_plays_the_same_song_again(default_session):
    current = MixItem("1", 0)
    assert await _next(default_session, current, queue=["1", "2"], repeat_mode="one") is current


async def test_repeat_all_starts_the_queue_over(default_session):
    item = await _next(default_session, MixItem("2", 1), queue=["1", "2"], repeat_mode="all")
    assert (item.song_id, item.queue_index) == ("1", 0)


async def test_the_end_of_the_queue_ends_the_mix(default_session):
    item = await _next(
        default_session,
        MixItem("2", 1),
        queue=["1", "2"],
        repeat_mode="off",
        autoplay_enabled=False,
    )
    assert item is None


async def test_the_next_song_carries_its_hint(default_session):
    default_session.state.song_hints = {"2": {"gain": 0.4, "album_id": "al", "track": 2}}
    item = await _next(default_session, MixItem("1", 0), queue=["1", "2"])
    assert (item.gain, item.album_id, item.track) == (0.4, "al", 2)


def test_a_known_gain_is_kept_unless_the_app_sent_one(default_session):
    st = default_session.state
    st.replay_gain_mode = "song"
    song = replace(TRACKS["2"], replay_gain=ReplayGain(track_gain=-6.0))
    assert mix_cast.mix_item(default_session, song, 1, 0.8).gain == 0.8
    st.song_hints = {"2": {"gain": 0.4}}
    assert mix_cast.mix_item(default_session, song, 1, 0.8).gain == 0.4


async def test_a_song_past_the_hints_gets_its_own_replay_gain(default_session):
    """The app only sends hints for the next few songs; a mix that plays on
    past them must not carry the previous song's gain over."""
    st = default_session.state
    st.replay_gain_mode, st.current_track_gain = "song", 2.0
    loud = replace(TRACKS["2"], replay_gain=ReplayGain(track_gain=-6.0))
    with patch.object(default_session.media, "get_track", return_value=loud):
        st.queue = ["1", "2"]
        item = await mix_cast.next_item(default_session, MixItem("1", 0))
    assert item.gain == pytest.approx(0.501, abs=1e-3)


# ── The format ─────────────────────────────────────────────────────────────


@pytest.mark.parametrize(
    ("codecs", "flac_ok", "content_type"),
    [
        (frozenset({"mp3", "aac", "flac"}), False, "audio/aac"),
        (frozenset({"mp3", "flac"}), False, "audio/mpeg"),
        (frozenset({"mp3", "aac", "flac"}), True, "audio/flac"),
        (frozenset({"mp3", "aac"}), True, "audio/aac"),
    ],
)
def test_the_mix_goes_out_in_what_the_device_plays(codecs, flac_ok, content_type):
    fmt = resolve_mix_format(None, codecs, continuous_flac=flac_ok)
    assert fmt.content_type == content_type
    assert fmt.transcode_reason == REASON_TRANSITIONS


def test_the_mix_still_says_why_the_song_would_be_converted_anyway():
    # An MP3 song on a speaker ticked for AAC only: switching transitions
    # off would not stop the conversion, and the panel has to show that.
    song = OutputFormat(transcode_reason="codec_not_castable", other_reasons=("replay_gain",))
    fmt = resolve_mix_format(song, frozenset({"aac"}), continuous_flac=False)
    assert fmt.transcode_reasons == [REASON_TRANSITIONS, "codec_not_castable", "replay_gain"]


def test_a_mix_resolved_from_the_running_mix_names_transitions_once():
    running = resolve_mix_format(
        OutputFormat(transcode_reason="equalizer"), frozenset({"aac"}), continuous_flac=False
    )
    fmt = resolve_mix_format(running, frozenset({"aac"}), continuous_flac=False)
    assert fmt.transcode_reasons == [REASON_TRANSITIONS, "equalizer"]


def test_an_endless_mp3_carries_no_length_header():
    fmt = resolve_mix_format(None, frozenset({"mp3"}), continuous_flac=False)
    assert fmt.ffmpeg_args[fmt.ffmpeg_args.index("-write_xing") + 1] == "0"


def test_the_crossfade_setting_reaches_this_run_and_the_next(client, default_session, media):
    crossfade = {"mode": "crossfade", "crossfade_seconds": 16, "beatmix_bars": 4}
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client, transitions=crossfade)
        assert default_session.state.mix.settings.mode == "crossfade"
        assert default_session.state.mix.settings.crossfade_seconds == 16
        client.post("/seek", json={"position": 10})
    # A seek starts a new run, with the setting the /play brought.
    assert default_session.state.mix.settings.crossfade_seconds == 16
    assert default_session.state.mix.settings.beatmix_bars == 4


def test_gapless_runs_on_the_bit_exact_path(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    assert default_session.state.mix.settings.mode == "gapless"
    assert not default_session.state.mix._dsp


async def test_a_device_joining_a_mix_narrows_the_encode_for_the_whole_set(default_session):
    from delivery import AirPlayDelivery
    from routes.join import _refit_output_format

    st = default_session.state
    st.current_track = TRACKS["1"]
    st.active_delivery = ChromecastDelivery("TV")
    st.mix = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    st.current_output_format = mix_cast.mix_output_format(default_session, st.active_delivery, None)
    assert st.current_output_format.content_type == "audio/aac"

    assert await _refit_output_format(default_session, AirPlayDelivery("Kitchen"))
    assert st.current_output_format.content_type == "audio/mpeg"
    assert st.current_output_format.transcode_reason == REASON_TRANSITIONS


def _renderer_without_adts(self):
    """What DlnaDelivery.prepare() leaves behind for a renderer whose
    GetProtocolInfo lists MP3 but no ADTS (#115)."""
    self.PLAYABLE_CODECS = frozenset({"mp3"})


def test_a_mix_is_encoded_for_what_the_renderer_lists(client, default_session, media):
    with (
        patch.object(DlnaDelivery, "prepare", new=_as_async(_renderer_without_adts)),
        patch.object(DlnaDelivery, "play", new=AsyncMock()) as play,
    ):
        _play(client, target_type="dlna", target_name="Receiver")
    assert play.await_args.args[0].endswith(".mp3")
    assert default_session.state.current_output_format.content_type == "audio/mpeg"


def test_a_renderer_joining_a_mix_is_asked_what_it_plays(client, default_session, media):
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    assert default_session.state.current_output_format.content_type == "audio/aac"
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(DlnaDelivery, "prepare", new=_as_async(_renderer_without_adts)),
        patch.object(DlnaDelivery, "play", new=AsyncMock()),
    ):
        client.post("/join", json={"target_type": "dlna", "target_name": "Receiver"})
    assert default_session.state.current_output_format.content_type == "audio/mpeg"


def _renderer_listing_everything(self):
    """#115's receiver: its GetProtocolInfo names AAC among everything else."""
    self.PLAYABLE_CODECS = DlnaDelivery.PLAYABLE_CODECS


@pytest.mark.parametrize(
    ("ticked", "extension"),
    [(["mp3"], ".mp3"), (["aac", "mp3"], ".aac"), (["flac", "mp3"], ".flac")],
)
def test_a_mix_is_encoded_in_the_best_format_ticked_for_the_device(
    client, default_session, media, ticked, extension
):
    with (
        patch.object(DlnaDelivery, "prepare", new=_as_async(_renderer_listing_everything)),
        patch.object(DlnaDelivery, "play", new=AsyncMock()) as play,
    ):
        _play(
            client,
            target_type="dlna",
            target_name="Receiver",
            device_formats={"dlna:Receiver": ticked},
        )
    assert play.await_args.args[0].endswith(extension)


def test_a_song_the_device_was_not_ticked_for_is_converted_to_the_best_ticked(
    client, default_session, media
):
    """#115's receiver with FLAC and MP3 ticked: an AAC file is not copied as
    ADTS it would play as silence, the conversion target is FLAC."""
    with (
        patch.object(DlnaDelivery, "prepare", new=_as_async(_renderer_listing_everything)),
        patch.object(DlnaDelivery, "play", new=AsyncMock()),
        patch(
            "routes.playback.resolve_output_format", new=AsyncMock(return_value=FALLBACK_FORMAT)
        ) as resolve,
    ):
        _play(
            client,
            target_type="dlna",
            target_name="Receiver",
            transitions=None,
            device_formats={"dlna:Receiver": ["flac", "mp3"]},
        )
    kwargs = resolve.await_args.kwargs
    assert kwargs["device_codecs"] == frozenset({"flac", "mp3"})
    assert kwargs["convert_to"] == ("flac", None)


def test_formats_ticked_while_casting_are_kept_for_what_starts_next(client, default_session):
    r = client.post(
        "/device-formats",
        json={
            "device_formats": {
                "dlna:Receiver": ["flac", "wav"],
                "sonos:Kitchen": [],
                "chromecast:TV": ["nonsense"],
            }
        },
    )
    assert r.status_code == 200
    assert default_session.state.device_formats == {"dlna:Receiver": ["flac", "mp3"]}
    fmt = mix_cast.mix_output_format(default_session, DlnaDelivery("Receiver"), None)
    assert fmt.content_type == "audio/flac"


def _as_async(fn):
    async def method(self):
        fn(self)

    return method


@pytest.mark.parametrize("delivery", ["AirPlayDelivery", "SonosDelivery"])
def test_a_mix_goes_out_lossless_where_endless_flac_was_measured(default_session, delivery):
    """Not the lossy fallback both used to get - see CONTINUOUS_FLAC_OK on
    each class for what it was measured on."""
    import delivery as deliveries

    target = getattr(deliveries, delivery)("Kitchen")
    fmt = mix_cast.mix_output_format(default_session, target, None)
    assert fmt.content_type == "audio/flac"


def test_a_mix_made_lossy_by_the_ticked_formats_says_so(default_session):
    # A Sonos takes the endless FLAC; only AAC and MP3 ticked turn it lossy.
    from delivery import SonosDelivery

    default_session.state.device_formats = {"sonos:Kitchen": ["aac", "mp3"]}
    song = OutputFormat(transcode_reason="equalizer")
    fmt = mix_cast.mix_output_format(default_session, SonosDelivery("Kitchen"), song)
    assert fmt.content_type == "audio/aac"
    assert fmt.transcode_reasons == [REASON_TRANSITIONS, "equalizer", "device_formats"]

    again = mix_cast.mix_output_format(default_session, SonosDelivery("Kitchen"), fmt)
    assert again.transcode_reasons == fmt.transcode_reasons


def test_a_device_that_never_took_flac_is_not_blamed_on_the_ticks(default_session):
    default_session.state.device_formats = {"chromecast:TV": ["aac", "mp3"]}
    fmt = mix_cast.mix_output_format(default_session, ChromecastDelivery("TV"), None)
    assert "device_formats" not in fmt.transcode_reasons


def test_a_station_ends_the_mix(client, default_session, media):
    """Left running, the mix's follow() went on moving current_track through
    its songs while the station played."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
        mix = default_session.state.mix
        client.post(
            "/play-url",
            json={
                "target_name": "TV",
                "target_type": "chromecast",
                "title": "Station",
                "url": "https://example.com/stream.mp3",
            },
        )
    assert mix.stopped and default_session.state.mix is None


# ── Previews ───────────────────────────────────────────────────────────────


@pytest.fixture
def no_waveforms():
    # Without a waveform an excerpt starts at 35 %: 63-83 s of 180.
    with patch("core.waveform.get_waveform", new=AsyncMock(return_value=[])):
        yield


def _preview(client, *ids, index=0):
    songs = [{"id": i, "queue_index": n, "duration": 180} for n, i in enumerate(ids)]
    return client.post("/preview", json={"songs": songs, "index": index})


def _casting_a_queue(client, default_session, **extra):
    """The queue playing "1" at 42 s on the TV, the way it stands before a
    preview."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client, start_position=42, **extra)
    st = default_session.state
    st.clock.start(42.0 if st.mix is None else 0.0)


def test_a_preview_plays_excerpts_over_the_queue(client, default_session, media, no_waveforms):
    _casting_a_queue(client, default_session)
    queue_mix = default_session.state.mix
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r = _preview(client, "3", "4", index=1)
    assert r.json() == {"status": "playing"}
    play.assert_awaited_once()
    st = default_session.state
    assert queue_mix.stopped
    assert st.mix.settings.preview
    assert st.mix.first.song_id == "4"
    assert (st.mix.first.start, st.mix.first.end) == pytest.approx((63.0, 83.0))
    assert st.current_track is TRACKS["4"]
    # The queue is where it was; the status says what plays instead.
    assert st.queue == ["1", "2", "3"] and st.queue_index == 0
    status = build_status_dict(default_session)
    assert status["preview"] == {
        "song_ids": ["3", "4"],
        "index": 1,
        "resume_at": pytest.approx(42.0, abs=0.5),
    }
    assert status["next_locked"] is False
    # Even with the next excerpt settled: the queue's next song is not.
    st.mix.timeline.mark(10 * SR, "3", 0, 63.0, playing=True)
    st.clock.start(0.0)
    assert st.mix.next_locked(0.0)
    assert build_status_dict(default_session)["next_locked"] is False


def test_a_second_preview_still_goes_back_to_the_queue(
    client, default_session, media, no_waveforms
):
    _casting_a_queue(client, default_session)
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(ChromecastDelivery, "pause", new=AsyncMock()),
    ):
        _preview(client, "3")
        _preview(client, "4", "2")
        client.post("/preview/end")
    assert default_session.state.current_track is TRACKS["1"]
    assert compute_position(default_session) == pytest.approx(42.0, abs=0.5)


def test_a_preview_the_speaker_refuses_goes_back_to_the_queue(
    client, default_session, media, no_waveforms
):
    _casting_a_queue(client, default_session)
    with patch.object(ChromecastDelivery, "play", new=AsyncMock(side_effect=OSError("gone"))):
        r = _preview(client, "3")
    assert "error" in r.json()
    st = default_session.state
    assert st.preview is None and st.current_track is TRACKS["1"] and st.clock.is_paused


def test_a_preview_needs_a_speaker(client, default_session, media, no_waveforms):
    assert "error" in _preview(client, "3").json()
    assert default_session.state.preview is None


def test_a_resume_stays_in_the_preview(client, default_session, media, no_waveforms):
    _casting_a_queue(client, default_session)
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(ChromecastDelivery, "pause", new=AsyncMock()),
    ):
        _preview(client, "3", "4")
        client.post("/pause")
        client.post("/resume")
    st = default_session.state
    assert st.preview is not None and st.mix.settings.preview
    assert st.mix.first.song_id == "3"


def test_a_preview_has_nothing_to_seek_and_leaves_queue_edits_for_later(
    client, default_session, media, no_waveforms
):
    _casting_a_queue(client, default_session)
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _preview(client, "3", "4")
        client.post("/seek", json={"position": 10})
    play.assert_awaited_once()
    with patch.object(MixEngine, "queue_changed") as changed:
        client.post("/queue", json={"song_ids": ["1", "4"], "queue_index": 0})
    changed.assert_not_called()
    assert default_session.state.queue == ["1", "4"]


@pytest.mark.parametrize("transitions", [GAPLESS, None])
def test_stopping_a_preview_goes_back_to_the_queue_song_paused(
    client, default_session, media, no_waveforms, transitions
):
    _casting_a_queue(client, default_session, transitions=transitions)
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(ChromecastDelivery, "pause", new=AsyncMock()) as pause,
    ):
        _preview(client, "3", "4")
        client.post("/preview/end")
    pause.assert_awaited_once()
    st = default_session.state
    assert st.preview is None
    assert st.current_track is TRACKS["1"] and st.clock.is_paused
    assert (st.mix is not None) == (transitions is not None)
    assert compute_position(default_session) == pytest.approx(42.0, abs=0.5)
    assert build_status_dict(default_session)["preview"] is None


def test_a_deezer_preview_plays_whole_on_the_speaker_over_the_queue(
    client, default_session, media, no_waveforms
):
    """A track from the playlist builder: its audio and its metadata come
    from Deezer, never the media server, and the end is the queue's song
    paused, the same as any preview."""
    _casting_a_queue(client, default_session)
    song = {
        "id": "deezer:42",
        "queue_index": 0,
        "duration": 30,
        "artist": "Cher",
        "title": "Believe",
    }
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
        patch.object(ChromecastDelivery, "pause", new=AsyncMock()),
        patch("core.deezer.preview_stream_url", AsyncMock(return_value="https://cdn/p.mp3")),
    ):
        r = client.post("/preview", json={"songs": [song], "index": 0})
        st = default_session.state
        first = st.mix.first
        url = asyncio.run(mix_cast._source_url(default_session, first))
        client.post("/preview/end")
    assert r.json() == {"status": "playing"}
    assert (first.start, first.end, first.duration) == (0.0, 30.0, 30.0)
    assert url == "https://cdn/p.mp3"
    title, artist = play.await_args.args[1:3]
    assert (title, artist) == ("Believe", "Cher")
    assert st.current_track is TRACKS["1"] and st.clock.is_paused
    assert compute_position(default_session) == pytest.approx(42.0, abs=0.5)


def test_a_play_ends_the_preview(client, default_session, media, no_waveforms):
    _casting_a_queue(client, default_session)
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _preview(client, "3", "4")
        _play(client, song_ids=["2"])
    assert default_session.state.preview is None
    assert not default_session.state.mix.settings.preview


async def test_follow_moves_the_preview_on_and_ends_it_back_in_the_queue(default_session):
    from core import preview
    from core.local_mixes import SongEntry

    st = default_session.state
    st.queue, st.queue_index, st.is_streaming = ["1", "2"], 1, True
    st.current_track = TRACKS["3"]
    st.active_delivery = ChromecastDelivery("TV")
    st.preview = preview.CastPreview(
        songs=preview.PreviewSongs([SongEntry("3", 0), SongEntry("4", 1)], AsyncMock()),
        index=0,
        resume_track=TRACKS["2"],
        resume_gain=1.0,
        resume_format=FALLBACK_FORMAT,
        resume_position=30.0,
        resume_mixed=False,
        resume_listen=CastListen(announced=True, counted=True),
    )
    second = MixItem("4", 1, payload=TRACKS["4"])
    mix = MixEngine(MixItem("3", 0, payload=TRACKS["3"]), 0.0, AsyncMock(), AsyncMock())
    mix.timeline.mark(int(0.05 * SR), "4", 1, 60.0, playing=True, payload=second, starts=True)
    mix.timeline.mark_end(int(0.15 * SR))
    st.mix = mix
    st.clock.start(0.0)
    task = asyncio.create_task(mix_cast.follow(default_session, mix))
    async with asyncio.timeout(3):
        while st.current_track is not TRACKS["4"]:
            await asyncio.sleep(0.01)
    assert st.preview.index == 1 and st.queue_index == 1
    async with asyncio.timeout(3):
        await task
    assert st.preview is None and st.mix is None
    assert st.current_track is TRACKS["2"] and st.clock.is_paused
    assert st.clock.resume_offset == 30.0
    # Counted before the preview, so not again after it.
    assert st.listen.counted


@pytest.fixture
def no_lookup_retries(monkeypatch):
    monkeypatch.setattr(queue_advance, "_TRACK_LOOKUP_ATTEMPTS", 1)


def test_a_preview_of_a_song_the_server_does_not_have_is_refused(
    client, default_session, media, no_waveforms, no_lookup_retries
):
    _casting_a_queue(client, default_session)
    queue_mix = default_session.state.mix
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r = _preview(client, "404")
    assert "404" in r.json()["error"]
    play.assert_not_awaited()
    st = default_session.state
    assert st.preview is None and st.mix is queue_mix and not queue_mix.stopped


def test_a_preview_from_past_its_list_is_refused(client, default_session, media, no_waveforms):
    _casting_a_queue(client, default_session)
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        r = _preview(client, "3", index=5)
    assert "error" in r.json()
    play.assert_not_awaited()


def test_a_preview_over_a_station_stops_the_station(client, default_session, media, no_waveforms):
    _casting_a_queue(client, default_session)
    st = default_session.state
    st.radio_info = {"name": "Station", "url": "http://station/live"}
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(default_session, "stop_radio_relay", new=AsyncMock()) as stop_relay,
        patch.object(default_session, "stop_radio_metadata_watch") as stop_watch,
    ):
        assert _preview(client, "3").json() == {"status": "playing"}
    stop_relay.assert_awaited_once()
    stop_watch.assert_called_once()
    assert st.radio_info is None


def test_a_preview_ends_back_in_the_queue_even_if_the_speaker_will_not_pause(
    client, default_session, media, no_waveforms
):
    _casting_a_queue(client, default_session)
    with (
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
        patch.object(ChromecastDelivery, "pause", new=AsyncMock(side_effect=OSError("gone"))),
    ):
        _preview(client, "3")
        client.post("/preview/end")
    st = default_session.state
    assert st.preview is None and st.current_track is TRACKS["1"] and st.clock.is_paused


def test_ending_a_preview_when_none_plays_changes_nothing(client, default_session, media):
    _casting_a_queue(client, default_session)
    mix = default_session.state.mix
    with patch.object(ChromecastDelivery, "pause", new=AsyncMock()) as pause:
        client.post("/preview/end")
    pause.assert_not_awaited()
    assert default_session.state.mix is mix and not mix.stopped


async def test_a_party_skip_to_a_song_the_server_lost_does_nothing(
    default_session, no_lookup_retries
):
    st = default_session.state
    st.queue, st.queue_index, st.is_streaming = ["1", "404"], 0, True
    st.active_delivery = ChromecastDelivery("TV")
    st.mix = MixEngine(MixItem("1", 0, payload=TRACKS["1"]), 0.0, AsyncMock(), AsyncMock())
    with (
        patch.object(default_session.media, "get_track", side_effect=lambda i: TRACKS[i]),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play,
    ):
        assert await mix_cast.skip_to(default_session, 1) is False
    play.assert_not_awaited()
    assert st.mix.first.song_id == "1" and st.queue_index == 0
    default_session.stop_mix()


# ── A song picked by hand that fades in ────────────────────────────────────

FADING = {"mode": "crossfade", "crossfade_seconds": 8, "skip_seconds": 4}


def _pick(client, index=2, **extra):
    return _play(client, queue_index=index, transitions=FADING, **extra)


@pytest.fixture
def fading(client, default_session, media):
    """Song 1 playing on the speaker, with picked songs to fade in."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        _play(client, transitions=FADING, start_position=30)
        play.reset_mock()
        yield play


def test_a_picked_song_fades_in_without_a_new_dispatch(client, default_session, fading):
    st = default_session.state
    mix, starts = st.mix, st.song_starts
    assert _pick(client).json()["fading"]
    fading.assert_not_awaited()
    assert st.mix is mix and not mix.stopped and mix.picked.song_id == "3"
    # What is heard stays what is shown; only the queue has moved.
    status = build_status_dict(default_session)
    assert status["current_song"]["id"] == "1" and status["current_song_index"] == 2
    assert status["elapsed"] >= 30 and status["starts_in"] >= 0
    assert not status["next_locked"]
    assert st.song_starts == starts


@pytest.mark.parametrize("beatmix", [True, False])
def test_a_beatmix_is_asked_of_the_run_where_one_is_wanted(
    client, default_session, fading, beatmix
):
    with patch.object(default_session.state.mix, "fade_to", return_value=True) as fade_to:
        _play(client, queue_index=2, transitions={**FADING, "skip_beatmix": beatmix})
    assert fade_to.call_args.args[-1] is beatmix


def test_picking_another_song_meanwhile_cuts_to_it(client, default_session, fading):
    mix = default_session.state.mix
    _pick(client)
    _pick(client, 1)
    fading.assert_awaited_once()
    assert mix.stopped and default_session.state.mix.first.song_id == "2"
    assert build_status_dict(default_session)["starts_in"] is None


def test_the_song_heard_starts_over_at_once(client, default_session, fading):
    mix = default_session.state.mix
    default_session.state.last_dispatch_at -= 5  # no double click
    assert not _pick(client, 0).json()["fading"]
    fading.assert_awaited_once()
    st = default_session.state
    assert mix.stopped and st.mix.first.song_id == "1" and st.mix.start_position == 0


async def test_a_skip_from_inside_connect_to_the_song_heard_starts_it_over(
    client, default_session, fading
):
    assert await mix_cast.skip_to(default_session, 0)
    fading.assert_awaited_once()
    assert default_session.state.mix.picked is None


def test_a_double_click_is_no_wish_to_cut(client, default_session, fading):
    st = default_session.state
    starts = st.song_starts
    _pick(client)
    assert _pick(client).json()["fading"]
    fading.assert_not_awaited()
    assert st.current_track.id == "1" and st.song_starts == starts
    assert st.mix.picked.song_id == "3"
    st.last_dispatch_at -= 5
    _pick(client)
    fading.assert_awaited_once()


@pytest.mark.parametrize(
    "extra",
    [
        {"transitions": {**FADING, "skip_seconds": None}},
        {"transitions": {**FADING, "crossfade_seconds": 5}},
        {"start_position": 30},
        {"target_name": "Kitchen"},
        {"device_formats": {"chromecast:TV": ["mp3"]}},
    ],
)
def test_what_cannot_fade_is_dispatched(client, default_session, fading, extra):
    with patch.object(ChromecastDelivery, "stop", new=AsyncMock()):
        _play(client, **{"queue_index": 2, "transitions": FADING, **extra})
    fading.assert_awaited_once()
    st = default_session.state
    assert st.mix.picked is None and st.mix.first.song_id == "3" and st.queue_index == 2


def test_pause_and_resume_while_waiting_starts_the_picked_song(client, default_session, fading):
    _pick(client)
    with patch.object(ChromecastDelivery, "pause", new=AsyncMock()):
        client.post("/pause")
    client.post("/resume")
    fading.assert_awaited_once()
    mix = default_session.state.mix
    assert mix.first.song_id == "3" and mix.start_position == 0


def test_an_interruption_while_waiting_resumes_at_the_picked_song(client, default_session, fading):
    _pick(client)
    default_session.state.clock.pause(1.0)
    at = mix_cast.resume_item(default_session)
    assert at[0].song_id == "3" and at[1] == 0


def test_a_seek_while_waiting_leaves_the_outgoing_song_alone(client, default_session, fading):
    _pick(client)
    client.post("/seek", json={"position": 90})
    fading.assert_not_awaited()
    assert default_session.state.mix.picked.song_id == "3"


def test_a_picked_song_can_be_started_right_after_the_pick(client, default_session, fading):
    _pick(client)
    answer = _play(client, queue_index=2, transitions={**FADING, "skip_seconds": None})
    assert not answer.json()["fading"]
    fading.assert_awaited_once()
    mix = default_session.state.mix
    assert mix.picked is None and mix.first.song_id == "3"


async def test_a_skip_from_inside_connect_cuts_after_a_song_was_mixed_in(
    client, default_session, fading
):
    """The run still has the settings it was mixed in with."""
    st = default_session.state
    _pick(client, 1)
    st.mix.picked = None  # heard by now
    assert await advance_now(default_session)
    fading.assert_awaited_once()
    assert st.mix.first.song_id == "3" and st.mix.picked is None


async def test_a_skip_while_one_waits_starts_that_one(client, default_session, fading):
    _pick(client, 1)
    # That one, not the one after it.
    assert await advance_now(default_session)
    fading.assert_awaited_once()
    st = default_session.state
    assert st.mix.first.song_id == "2" and st.queue_index == 1


def test_a_preview_while_one_waits_goes_back_to_the_picked_song(client, default_session, fading):
    _pick(client)
    with patch.object(ChromecastDelivery, "pause", new=AsyncMock()):
        client.post("/preview", json={"songs": [{"id": "2", "queue_index": 0}], "index": 0})
        client.post("/preview/end")
    st = default_session.state
    assert st.current_track.id == "3" and st.queue_index == 2
    assert st.mix.first.song_id == "3" and st.mix.start_position == 0


def test_the_place_in_the_queue_told_with_a_song_is_that_songs(client, default_session, fading):
    assert mix_cast.heard_index(default_session) == 0
    _pick(client)
    assert mix_cast.heard_index(default_session) == 0
    default_session.state.queue = ["2", "3"]
    assert mix_cast.heard_index(default_session) is None


async def test_a_pick_made_while_another_change_is_taken_up_stays(default_session):
    st = default_session.state
    items = [MixItem(i, n, payload=TRACKS[i]) for n, i in enumerate(("1", "2", "3"))]
    mix = MixEngine(items[0], 0.0, AsyncMock(), AsyncMock())
    st.queue, st.is_streaming, st.mix = ["1", "2", "3"], True, mix
    st.active_delivery = ChromecastDelivery("TV")
    st.current_track, st.queue_index = TRACKS["1"], 2
    mix.picked, mix._pick_pending = items[2], True
    st.clock.start(0.0)
    mix.timeline.mark(SR // 10, "2", 1, 2.0, playing=True, payload=items[1], starts=True)
    task = asyncio.create_task(mix_cast.follow(default_session, mix))
    for _ in range(300):
        await asyncio.sleep(0.01)
        if st.current_track.id == "2":
            break
    task.cancel()
    assert st.current_track.id == "2"
    assert mix.picked is items[2] and st.queue_index == 2
    default_session.stop_mix()


async def test_the_session_moves_on_when_the_picked_song_is_heard(default_session):
    st = default_session.state
    items = [MixItem(i, n, payload=TRACKS[i]) for n, i in enumerate(("1", "2"))]
    mix = MixEngine(items[0], 0.0, AsyncMock(), AsyncMock())
    st.queue, st.is_streaming, st.mix = ["1", "2"], True, mix
    st.active_delivery = ChromecastDelivery("TV")
    st.current_track, st.queue_index = TRACKS["1"], 1
    mix.picked = items[1]
    st.clock.start(0.0)
    mix.timeline.mark(SR // 10, "2", 1, 2.0, playing=True, payload=items[1], starts=True)
    starts = st.song_starts
    task = asyncio.create_task(mix_cast.follow(default_session, mix))
    for _ in range(300):
        await asyncio.sleep(0.01)
        if mix.picked is None:
            break
    task.cancel()
    assert mix.picked is None and st.song_starts == starts + 1
    assert st.current_track.id == "2" and compute_position(default_session) >= 2.0
    assert build_status_dict(default_session)["starts_in"] is None
    default_session.stop_mix()


# ── A speaker that refuses a new run ───────────────────────────────────────


@pytest.mark.parametrize("ask", ["skip", "seek", "resume"])
def test_a_refused_run_is_left_paused_where_it_would_have_started(
    client, default_session, media, ask
):
    """Not "playing" in silence with nothing to move it on, or to press."""
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()):
        _play(client)
    with (
        patch.object(ChromecastDelivery, "pause", new=AsyncMock()),
        patch.object(ChromecastDelivery, "play", new=AsyncMock(side_effect=OSError("gone"))),
    ):
        if ask == "skip":
            assert not client.portal.call(advance_now, default_session)
        elif ask == "seek":
            assert client.post("/seek", json={"position": 60}).json()["error"]
        else:
            client.post("/seek", json={"position": 60})
            assert client.post("/resume").json()["error"]
    song, position = ("2", 0) if ask == "skip" else ("1", 60)
    status = build_status_dict(default_session)
    assert status["paused"] and status["current_song"]["id"] == song
    assert status["elapsed"] == pytest.approx(position)
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        assert client.post("/resume").json() == {"paused": False}
    play.assert_awaited_once()
    st = default_session.state
    assert (st.mix.first.song_id, st.mix.start_position) == (song, position)


@pytest.mark.parametrize("mode", ["all", "one"])
async def test_repeat_switched_on_after_the_end_was_rendered(default_session, media, mode):
    st = default_session.state
    st.queue, st.queue_index, st.repeat_mode = ["1", "2"], 1, mode
    st.active_delivery, st.current_track = ChromecastDelivery("TV"), TRACKS["2"]
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        ended = MixEngine(MixItem("2", 1), 0.0, AsyncMock(), AsyncMock())
        st.mix = ended
        assert await mix_cast._play_on(default_session, ended)
    play.assert_awaited_once()
    assert st.is_streaming and st.current_track.id == ("1" if mode == "all" else "2")


async def test_a_refused_song_after_the_end_does_not_end_the_queue(default_session, media):
    st = default_session.state
    st.queue, st.queue_index = ["1", "2"], 0
    st.active_delivery, st.current_track = ChromecastDelivery("TV"), TRACKS["1"]
    ended = MixEngine(MixItem("1", 0), 0.0, AsyncMock(), AsyncMock())
    st.mix = ended
    with patch.object(ChromecastDelivery, "play", new=AsyncMock(side_effect=OSError("gone"))):
        assert await mix_cast._play_on(default_session, ended)
    assert st.clock.is_paused and not st.track_ended and st.current_track.id == "2"


async def test_a_skip_leaves_a_preview_alone(default_session, media):
    st = default_session.state
    st.queue, st.current_track, st.is_streaming = ["1", "2"], TRACKS["1"], True
    st.active_delivery, st.preview = ChromecastDelivery("TV"), object()
    with patch.object(ChromecastDelivery, "play", new=AsyncMock()) as play:
        assert not await advance_now(default_session)
        assert not await jump_to(default_session, 1, "App queue jump")
    play.assert_not_awaited()
    st.preview = None
