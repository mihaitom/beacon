"""core/song_ahead.py: the next song of a cast, here before it is needed."""

import asyncio
import gc
import os
from unittest.mock import AsyncMock, MagicMock

import pytest

from core import queue_advance, song_ahead
from core.session import SessionState
from media.base import Track
from routes import waveform as waveform_route

AUDIO = b"fLaC" + bytes(200_000)


@pytest.fixture
async def server():
    """A media server that answers every request with `answer`."""
    state = MagicMock(answer=(200, "audio/flac", AUDIO), requests=0, announced=True)

    async def handle(reader, writer):
        await reader.readuntil(b"\r\n\r\n")
        state.requests += 1
        status, kind, body = state.answer
        size = len(AUDIO) if kind == "audio/flac" else len(body)
        length = f"Content-Length: {size}\r\n" if state.announced else ""
        head = f"HTTP/1.1 {status} X\r\nContent-Type: {kind}\r\n{length}Connection: close\r\n\r\n"
        writer.write(head.encode() + body)
        await writer.drain()
        writer.close()

    listening = await asyncio.start_server(handle, "127.0.0.1", 0)
    state.url = f"http://127.0.0.1:{listening.sockets[0].getsockname()[1]}"
    yield state
    listening.close()


def track(song_id):
    return Track(id=song_id, title=song_id, artist="A", duration=100)


@pytest.fixture
def session(server):
    session = SessionState("ahead-session")
    session.media = MagicMock()
    session.media.get_track.side_effect = track
    session.media.get_stream_url.side_effect = lambda song_id: f"{server.url}/{song_id}"
    st = session.state
    st.queue = ["1", "2", "3"]
    st.current_track = track("1")
    st.active_delivery = MagicMock(play=AsyncMock(), target="Room A")
    st.is_streaming = True
    st.clock.start(0.0)
    return session


async def look(session):
    queue_advance.keep_next_song_ahead(session)
    if session.songs_ahead.task:
        await session.songs_ahead.task


async def test_the_next_song_plays_with_the_server_gone(session, monkeypatch):
    resolve = AsyncMock(return_value=MagicMock())
    monkeypatch.setattr(queue_advance, "resolve_output_format", resolve)
    monkeypatch.setattr(queue_advance, "start_position_sync", lambda *args: None)
    await look(session)
    session.media.get_track.side_effect = OSError
    session.media.get_stream_url.side_effect = OSError

    await queue_advance.advance_or_end(session, session.state.clock.play_generation)

    assert session.state.current_track.id == "2"
    assert session.state.is_streaming
    path = await song_ahead.source_url(session, "2")
    assert resolve.await_args.args[0] == path
    with open(path, "rb") as f:
        assert f.read() == AUDIO


async def test_the_waveform_is_there_with_the_server_gone(session, monkeypatch):
    await look(session)
    peaks = AsyncMock(return_value=[0.5])
    monkeypatch.setattr(waveform_route.waveform, "get_waveform", peaks)
    await waveform_route.get_waveform("2", session)
    peaks.assert_awaited_once_with("2", session.songs_ahead.held["2"].file.name)


async def test_a_song_not_held_is_read_from_the_server(session, server):
    assert await song_ahead.source_url(session, "3") == f"{server.url}/3"


async def test_a_changed_queue_changes_what_is_held(session):
    await look(session)
    path = await song_ahead.source_url(session, "2")
    session.state.queue = ["1", "3"]
    await look(session)
    gc.collect()

    assert list(session.songs_ahead.held) == ["3"]
    assert not os.path.exists(path)


async def test_the_playing_song_stays_and_everything_goes_when_the_cast_ends(session):
    await look(session)
    session.state.queue_index = 1
    session.state.current_track = track("2")
    await look(session)
    assert set(session.songs_ahead.held) == {"2", "3"}

    session.state.is_streaming = False
    await look(session)
    assert not session.songs_ahead.held


@pytest.mark.parametrize(
    "answer",
    [
        (502, "text/plain", b"Bad Gateway"),
        (200, "application/json", b'{"subsonic-response": {"status": "failed"}}'),
        # The server goes away in the middle of the file.
        (200, "audio/flac", AUDIO[:1000]),
    ],
)
async def test_what_is_not_the_whole_song_is_not_held(session, server, answer, monkeypatch):
    server.answer = answer
    await look(session)
    assert not session.songs_ahead.held

    server.answer = (200, "audio/flac", AUDIO)
    await look(session)
    assert server.requests == 1, "asked again without a pause"
    monkeypatch.setattr(song_ahead, "_RETRY_SECONDS", 0)
    await look(session)
    assert "2" in session.songs_ahead.held


async def test_beacons_own_library_is_not_copied(session, server, monkeypatch):
    monkeypatch.setattr(song_ahead.media_login, "is_own_library_url", lambda url: True)
    await look(session)
    assert server.requests == 0


@pytest.mark.parametrize("announced", [True, False])
async def test_a_song_too_large_is_tried_only_once(session, server, announced, monkeypatch):
    monkeypatch.setattr(song_ahead, "_MAX_BYTES", 1000)
    monkeypatch.setattr(song_ahead, "_RETRY_SECONDS", 0)
    server.announced = announced
    await look(session)
    await look(session)
    assert not session.songs_ahead.held
    assert server.requests == 1
