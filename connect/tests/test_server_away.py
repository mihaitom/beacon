"""core/server_away.py and the places that go past a server that is off."""

import asyncio
from unittest.mock import AsyncMock, MagicMock, patch

import pytest
from fastapi import HTTPException

from core import local_mixes, queue_advance, server_away
from core.local_mixes import SongEntry
from core.session import SessionState
from core.streamer import SourceUnavailableError
from media import linked_bridge
from media.base import Track
from media.login_errors import REASON_REJECTED, REASON_UNREACHABLE, LoginFailed
from media.subsonic import SubsonicClient
from routes import mix_cast, playback, stream
from routes.local_mix import MixSong, _first_there

OFF = "srv:aaaa:"
ON = "srv:bbbb:"


class Library:
    """Songs of the main server and of two linked ones, of which `away` do
    not answer."""

    def __init__(self):
        self.away = {"aaaa"}
        self.missing = set()
        self.asked = []
        self.checked = []
        self.base_url = "http://main"
        self.linked = {key: self._client(key) for key in ("aaaa", "bbbb")}

    def _client(self, key):
        def ping():
            self.checked.append(key)
            if key in self.away:
                raise LoginFailed(REASON_UNREACHABLE, "off")

        return MagicMock(ping=ping, link=MagicMock(state="ok"))

    def get_track(self, song_id):
        self.asked.append(song_id)
        if song_id in self.missing or any(song_id.startswith(f"srv:{k}:") for k in self.away):
            raise LookupError(song_id)
        return Track(id=song_id, title=song_id, artist="A", duration=100, cover_art_id="", album="")

    def get_stream_url(self, song_id):
        return f"http://x/{song_id}"

    def get_cover_art_url(self, *args, **kwargs):
        return None


@pytest.fixture
def session(monkeypatch):
    state = SessionState("away-session")
    state.media = Library()
    monkeypatch.setattr(queue_advance, "_TRACK_LOOKUP_RETRY_SECONDS", 0)
    monkeypatch.setattr(queue_advance, "start_position_sync", lambda *args: None)
    monkeypatch.setattr(queue_advance, "resolve_output_format", AsyncMock(return_value=MagicMock()))
    return state


def casting(session, queue, index=0):
    st = session.state
    st.queue = queue
    st.queue_index = index
    st.current_track = Track(
        id=queue[index], title="t", artist="A", duration=100, cover_art_id="", album=""
    )
    st.active_delivery = MagicMock(play=AsyncMock(), target="Room A")
    st.is_streaming = True
    st.clock.start(0.0)
    return st


def skipped(events):
    found = []
    while not events.empty():
        found.append(events.get_nowait().get("skipped_server"))
    return [entry for entry in found if entry]


async def test_the_queue_goes_past_a_server_that_is_off_and_says_so(session):
    st = casting(session, ["1", f"{OFF}1", f"{OFF}2", f"{OFF}3", f"{OFF}4", f"{ON}1"])
    events = session.event_bus.subscribe()
    await queue_advance.advance_or_end(session, st.clock.play_generation)
    assert (st.queue_index, st.current_track.id) == (5, f"{ON}1")
    assert st.is_streaming
    assert skipped(events) == [{"key": "aaaa", "state": "unreachable"}]
    # One question for the whole server, not one per song.
    assert session.media.checked == ["aaaa"]
    assert session.media.asked == [f"{OFF}1", f"{ON}1"]


async def test_playback_ends_when_nothing_that_plays_is_left(session):
    st = casting(session, ["1", f"{OFF}1", f"{OFF}2"])
    await queue_advance.advance_or_end(session, st.clock.play_generation)
    assert st.track_ended and not st.is_streaming


async def test_repeat_all_looks_at_the_start_of_the_queue_too(session):
    st = casting(session, ["1", "2", f"{OFF}1"], index=1)
    st.repeat_mode = "all"
    await queue_advance.advance_or_end(session, st.clock.play_generation)
    assert st.queue_index == 0 and st.is_streaming


async def test_a_song_missing_from_a_server_that_answers_is_not_an_outage(session):
    session.media.missing = {f"{ON}1"}
    st = casting(session, ["1", f"{ON}1", "2"])
    events = session.event_bus.subscribe()
    await queue_advance.advance_or_end(session, st.clock.play_generation)
    assert st.track_ended
    assert skipped(events) == []


async def settle():
    while stream._skips:
        await asyncio.gather(*stream._skips)


@pytest.mark.parametrize("repeat_mode", ["off", "one"])
async def test_a_song_the_speaker_gets_nothing_of_is_skipped(session, repeat_mode):
    st = casting(session, [f"{OFF}1", f"{OFF}2", "1"])
    st.repeat_mode = repeat_mode
    generation = st.clock.play_generation
    for _ in range(2):  # the device asks again
        await stream._on_source_unavailable(session, generation, SourceUnavailableError("gone"))
    await settle()
    assert (st.queue_index, st.current_track.id, st.is_streaming) == (2, "1", True)
    st.active_delivery.play.assert_awaited_once()


@pytest.mark.parametrize("queue", [[f"{OFF}1", f"{OFF}2"], [f"{ON}1", "1"]])
async def test_otherwise_the_failure_is_reported(session, queue):
    """Nothing left to play, or a server that is there and one bad file."""
    st = casting(session, queue)
    with patch.object(stream, "mark_delivery_failed", new=AsyncMock()) as failed:
        await stream._on_source_unavailable(
            session, st.clock.play_generation, SourceUnavailableError("gone")
        )
        await settle()
    failed.assert_awaited_once()
    st.active_delivery.play.assert_not_awaited()


async def test_a_cast_mix_goes_past_it(session):
    st = casting(session, ["1", f"{OFF}1", f"{OFF}2", "2"])
    item = await mix_cast.next_item(session, mix_cast.mix_item(session, st.current_track, 0))
    assert (item.song_id, item.queue_index) == ("2", 3)


async def test_play_starts_with_the_first_song_that_is_there(session, monkeypatch):
    monkeypatch.setattr(playback, "resolve_output_format", AsyncMock(return_value=MagicMock()))
    request = playback.PlayRequest(
        song_ids=["1", f"{OFF}1", f"{OFF}2", "2"],
        queue_index=1,
        start_position=50,
        gain=0.5,
        song_hints={"2": {"gain": 0.8}},
    )
    answer = await playback.play_tracks(request, session)
    st = session.state
    assert answer["status"] == "playing"
    assert (st.queue_index, st.current_track.id, st.current_track_gain) == (3, "2", 0.8)
    assert st.clock.elapsed() < 5

    request = playback.PlayRequest(song_ids=["1", f"{OFF}1"], queue_index=1)
    assert "error" in await playback.play_tracks(request, session)


def entries(*ids):
    return [SongEntry(id=song_id, queue_index=i) for i, song_id in enumerate(ids)]


@pytest.mark.parametrize(
    ("ids", "expected"),
    [
        (["1", f"{OFF}1", f"{OFF}2", f"{OFF}3", f"{ON}1"], f"{ON}1"),
        (["1", f"{OFF}1", f"{OFF}2"], None),
        (["1", "2"], "2"),
    ],
)
async def test_this_devices_mix_goes_past_it(session, monkeypatch, ids, expected):
    made = {}

    def engine(first, position, url_fn, next_fn, **kwargs):
        made.update(first=first, next_fn=next_fn)
        return MagicMock()

    monkeypatch.setattr(local_mixes, "MixEngine", engine)
    monkeypatch.setattr(local_mixes, "_ensure_reaper", lambda: None)

    async def away(song_id):
        return await server_away.is_away(session, song_id)

    local_mixes.start("s", "p", entries(*ids), 0, 0.0, "off", AsyncMock(), 1.0, away_fn=away)
    item = await made["next_fn"](made["first"])
    local_mixes.stop("s", "p")
    assert (item and item.song_id) == expected


async def test_this_devices_mix_never_starts_without_a_song(session):
    songs = [MixSong(id=f"{OFF}{n}", queue_index=n) for n in range(3)]
    with pytest.raises(HTTPException) as refused:
        await _first_there(session, songs)
    assert refused.value.status_code == 409
    assert await _first_there(session, [*songs, MixSong(id="1", queue_index=3)]) == 3


@pytest.mark.parametrize(
    ("ping", "state"),
    [
        (MagicMock(return_value=True), "ok"),
        (MagicMock(side_effect=LoginFailed(REASON_REJECTED, "x")), "sign_in"),
        (MagicMock(side_effect=LoginFailed(REASON_UNREACHABLE, "x")), "unreachable"),
    ],
)
async def test_a_check_is_what_settings_then_shows(ping, state):
    media = SubsonicClient("http://main")
    client = MagicMock(ping=ping, link=MagicMock(state="?"))
    media.linked = {"aaaa": client}
    assert await linked_bridge.check(media, "aaaa") == client.link.state == state
    assert await linked_bridge.check(media, "gone") == "unknown"
