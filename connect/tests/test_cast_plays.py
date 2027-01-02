"""Tests for core/cast_plays.py: connect counts what a cast plays, with or
without a window around."""

import time
from unittest.mock import AsyncMock, patch

import pytest

from core import cast_plays, mix_cast, play_history
from core.play_history import Account
from core.queue_advance import advance_or_end
from core.session import build_status_dict
from core.streamer import FALLBACK_FORMAT
from delivery import ChromecastDelivery
from media import SubsonicClient, Track

ALICE = Account("subsonic", "https://music.example", "alice")


@pytest.fixture
def server(default_session, monkeypatch, tmp_path):
    """Alice casting from a server that notes what it is told."""
    play_history._last_recorded.clear()
    monkeypatch.setattr(play_history, "_DIR", str(tmp_path))
    default_session.account_server_type = ALICE.server_type
    default_session.account_server_url = ALICE.server_url
    default_session.account_username = ALICE.username
    calls: list[tuple[str, str]] = []

    async def call(_media, endpoint, **params):
        if endpoint == "getSong.view":
            return {"song": {"artistId": "ar1", "albumId": "al1", "genres": [{"name": "Rock"}]}}
        calls.append((params["id"], params["submission"]))
        return {}

    monkeypatch.setattr(cast_plays, "subsonic_call", call)
    return calls


def _song(song_id="1", duration=200) -> Track:
    return Track(id=song_id, title=f"Song {song_id}", artist="Artist", duration=duration)


def _cast(session, song=None, position=0.0, queue=("1", "2")):
    st = session.state
    st.current_track = song or _song()
    st.is_streaming = True
    st.active_delivery = ChromecastDelivery("TV")
    st.queue, st.queue_index = list(queue), 0
    st.clock.start(position)
    return st


async def _look(session) -> None:
    task = cast_plays.look_at(session)
    if task is not None:
        await task


def _plays() -> list[str]:
    now = int(time.time())
    return [p["song_id"] for p in play_history.plays_between(ALICE, now - 60, now + 60)["items"]]


@pytest.mark.parametrize(
    ("duration", "position", "counts"),
    [(200, 98, False), (200, 101, True), (1800, 238, False), (1800, 241, True), (0, 500, False)],
)
async def test_a_song_counts_at_half_or_four_minutes(
    default_session, server, duration, position, counts
):
    _cast(default_session, _song(duration=duration), position)
    await _look(default_session)
    assert _plays() == (["1"] if counts else [])
    assert (("1", "true") in server) is counts
    assert build_status_dict(default_session)["play_counted"] is counts


async def test_each_report_goes_out_once(default_session, server):
    st = _cast(default_session)
    await _look(default_session)
    await _look(default_session)
    assert server == [("1", "false")]
    st.clock.seek_to(150)
    await _look(default_session)
    st.clock.seek_to(10)
    await _look(default_session)
    st.clock.seek_to(150)
    await _look(default_session)
    assert server == [("1", "false"), ("1", "true")]
    assert _plays() == ["1"]


async def test_the_play_names_artist_album_and_genre(default_session, server):
    _cast(default_session, position=150)
    await _look(default_session)
    now = int(time.time())
    play = play_history.plays_between(ALICE, now - 60, now + 60)["items"][0]
    assert (play["artist_id"], play["album_id"], play["genre"]) == ("ar1", "al1", "Rock")


async def test_a_queue_played_with_no_window_counts_every_song(default_session, server):
    """The phone that started it is locked."""
    st = _cast(default_session, position=150)
    await _look(default_session)
    with (
        patch.object(default_session.media, "get_track", return_value=_song("2")),
        patch("core.queue_advance.resolve_output_format", AsyncMock(return_value=FALLBACK_FORMAT)),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
    ):
        await advance_or_end(default_session, st.clock.play_generation)
    await _look(default_session)
    assert not build_status_dict(default_session)["play_counted"]
    st.clock.seek_to(150)
    await _look(default_session)
    assert _plays() == ["1", "2"]
    assert server == [("1", "false"), ("1", "true"), ("2", "false"), ("2", "true")]


async def test_the_play_stays_when_the_media_server_is_away(default_session, server, monkeypatch):
    monkeypatch.setattr(cast_plays, "subsonic_call", AsyncMock(side_effect=OSError("away")))
    _cast(default_session, position=150)
    await _look(default_session)
    assert _plays() == ["1"]


@pytest.mark.parametrize("what", ["paused", "station", "preview", "stopped", "no speaker"])
async def test_what_is_no_play_is_not_reported(default_session, server, what):
    st = _cast(default_session, position=150)
    if what == "paused":
        st.clock.pause(150)
    elif what == "station":
        st.radio_info = {"title": "FM", "url": "http://fm.example"}
    elif what == "preview":
        st.preview = object()
    elif what == "stopped":
        st.is_streaming = False
    else:
        st.active_delivery = None
    assert cast_plays.look_at(default_session) is None


# ── starts ───────────────────────────────────────────────────────────────


def _play(client, **extra):
    body = {"song_ids": ["1"], "targets": [{"type": "chromecast", "name": "TV"}], **extra}
    with (
        patch("routes.playback.resolve_target", return_value=ChromecastDelivery("TV")),
        patch.object(ChromecastDelivery, "play", new=AsyncMock()),
    ):
        return client.post("/play", json=body)


@pytest.mark.parametrize(
    ("heard", "announced", "counted"),
    [("new", False, False), ("started", True, False), ("counted", True, True)],
)
def test_a_song_moved_to_a_speaker_keeps_what_was_reported(
    client, default_session, server, heard, announced, counted
):
    default_session.media = SubsonicClient("http://music.example")
    with patch.object(default_session.media, "get_track", return_value=_song()):
        r = _play(client, heard=heard, paused=True, start_position=120)
    assert "error" not in r.json()
    listen = default_session.state.listen
    assert (listen.announced, listen.counted) == (announced, counted)


def test_a_start_the_speaker_refuses_leaves_the_song_before_as_reported(
    client, default_session, server
):
    st = _cast(default_session)
    st.listen.counted = True
    default_session.media = SubsonicClient("http://music.example")
    with (
        patch.object(default_session.media, "get_track", return_value=_song("2")),
        patch.object(ChromecastDelivery, "play", new=AsyncMock(side_effect=OSError("gone"))),
    ):
        body = {"song_ids": ["2"], "target_name": "TV", "target_type": "chromecast"}
        assert "error" in client.post("/play", json=body).json()
    assert st.current_track.id == "1" and st.listen.counted


def test_a_double_click_is_one_listen(client, default_session, server):
    default_session.media = SubsonicClient("http://music.example")
    with patch.object(default_session.media, "get_track", return_value=_song()):
        _play(client)
        default_session.state.listen.announced = True
        _play(client)
    assert default_session.state.listen.announced


async def test_a_mix_starting_another_song_is_another_listen(default_session, monkeypatch):
    st = _cast(default_session)
    st.active_delivery = None
    st.listen.counted = True
    monkeypatch.setattr(mix_cast, "new_mix", lambda *_: FakeMix())
    monkeypatch.setattr(mix_cast, "mix_output_format", lambda *_: FALLBACK_FORMAT)
    same = mix_cast.mix_item(default_session, _song(), 0)
    await mix_cast.restart(default_session, same, 30)
    assert st.listen.counted  # a seek
    await mix_cast.restart(default_session, same, 0, begins=True)
    assert not st.listen.counted
    st.listen.counted = True
    other = mix_cast.mix_item(default_session, _song("2"), 1)
    await mix_cast.restart(default_session, other, 0)
    assert not st.listen.counted


class FakeMix:
    """A run that has nothing to follow."""

    stopped = True
    picked = None

    class timeline:
        @staticmethod
        def at_time(_at):
            return None

    def start(self):
        pass

    def stop(self):
        pass

    def next_locked(self, _at):
        return False

    def settled(self, _at):
        return []

    def transitions(self, _at):
        return []

    def pick_starts_in(self, _at):
        return None


# ── windows from before connect counted ──────────────────────────────────


@pytest.mark.parametrize(
    ("song_id", "here", "kept"), [("1", False, False), ("1", True, True), ("2", False, True)]
)
def test_an_old_window_does_not_count_the_cast_again(
    client, default_session, server, song_id, here, kept
):
    _cast(default_session)
    default_session.media.internal_url = "http://music.example"
    body = {"song_id": song_id, "title": "T", "here": here}
    assert client.post("/play-history", json=body).json() == {"recorded": kept}

    params = {"id": song_id, "submission": "true", **({"here": "true"} if here else {})}
    with patch("routes.proxy._proxy", AsyncMock(return_value={"passed": True})) as passed:
        client.get("/rest/scrobble.view", params=params)
    assert passed.await_count == kept
