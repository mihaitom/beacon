"""SessionState.start_radio_relay() while another start or stop is under way.

Connecting to a station takes up to ten seconds, and a listener clicking
through stations does not wait for it."""

import asyncio
from unittest.mock import patch

import pytest

import core.radio_relay as relay_mod
import core.session as session_mod
from core.session import RadioStartSupersededError


class SlowRelay:
    """Connects when the test says so."""

    made: list["SlowRelay"]

    def __init__(self, url, content_type, on_title, on_stream_info, on_orphaned, **_):
        self.url = url
        self.on_title = on_title
        self.on_stream_info = on_stream_info
        self.on_orphaned = on_orphaned
        self.refused_status = None
        self.answer = asyncio.Event()
        self.stopped = False
        SlowRelay.made.append(self)

    async def start(self):
        await self.answer.wait()

    async def stop(self):
        self.stopped = True
        self.answer.set()


@pytest.fixture(autouse=True)
def _slow_relays(monkeypatch):
    SlowRelay.made = []
    monkeypatch.setattr(session_mod, "RadioRelay", SlowRelay)


async def _until(condition):
    async with asyncio.timeout(2):
        while not condition():
            await asyncio.sleep(0)


async def _starting(session, url):
    """A start that is waiting for its station."""
    count = len(SlowRelay.made)
    task = asyncio.create_task(session.start_radio_relay(url, "audio/mpeg"))
    await _until(lambda: len(SlowRelay.made) > count)
    return task, SlowRelay.made[-1]


async def test_the_newer_station_wins_and_the_older_relay_is_stopped(default_session):
    first, old = await _starting(default_session, "http://a")
    second, new = await _starting(default_session, "http://b")
    new.answer.set()
    assert await second is new
    with pytest.raises(RadioStartSupersededError):
        await first
    assert old.stopped and not new.stopped
    assert default_session.radio_relay is new


async def test_a_stop_while_connecting_leaves_no_relay(default_session):
    first, relay = await _starting(default_session, "http://a")
    await default_session.stop_radio_relay()
    with pytest.raises(RadioStartSupersededError):
        await first
    assert relay.stopped
    assert default_session.radio_relay is None


async def test_two_starts_for_one_station_share_a_relay(default_session):
    first, relay = await _starting(default_session, "http://a")
    second = asyncio.create_task(default_session.start_radio_relay("http://a", "audio/mpeg"))
    await _until(lambda: default_session._radio_relay_start.waiters == 2)
    relay.answer.set()
    assert await first is relay
    assert await second is relay
    assert SlowRelay.made == [relay]
    assert not relay.stopped


async def test_a_cancelled_request_stops_its_relay_unless_another_waits_for_it(default_session):
    first, relay = await _starting(default_session, "http://a")
    second = asyncio.create_task(default_session.start_radio_relay("http://a", "audio/mpeg"))
    await _until(lambda: default_session._radio_relay_start.waiters == 2)

    first.cancel()
    await asyncio.wait([first])
    assert not relay.stopped

    second.cancel()
    await asyncio.wait([second])
    assert relay.stopped
    assert default_session.radio_relay is None
    assert default_session._radio_relay_start is None


async def test_a_replaced_relay_no_longer_reports_or_ends_anything(default_session):
    first, old = await _starting(default_session, "http://a")
    old.answer.set()
    await first
    second, new = await _starting(default_session, "http://b")
    new.answer.set()
    await second
    new.on_title("Artist - Current")
    new.on_stream_info(128, "MP3")

    old.on_title("Artist - Previous")
    old.on_stream_info(64, "AAC")
    assert await old.on_orphaned() is True

    assert default_session.radio_title == "Artist - Current"
    assert (default_session.radio_bitrate, default_session.radio_codec) == (128, "MP3")
    assert default_session.radio_relay is new
    assert not new.stopped
    assert await new.on_orphaned() is True
    assert default_session.radio_relay is None


async def test_stopping_the_local_station_spares_one_connecting_for_a_speaker(default_session):
    """/play-url holds play_lock and has not set radio_info yet."""
    from routes.radio import stop_radio_metadata

    async with default_session.play_lock:
        cast, relay = await _starting(default_session, "http://a")
        await stop_radio_metadata(default_session)
        relay.answer.set()
        assert await cast is relay
    assert not relay.stopped


async def test_stopping_a_real_relay_ends_the_wait_for_its_station():
    """Not after _START_TIMEOUT_SECONDS: /play-url waits holding play_lock."""
    relay = relay_mod.RadioRelay("http://a", "audio/mpeg", lambda title: None)
    with patch.object(relay, "_run", lambda: asyncio.Event().wait()):
        start = asyncio.create_task(relay.start())
        await _until(lambda: relay._fetch_task is not None)
        await relay.stop()
        await asyncio.wait_for(start, 1)


async def test_a_relay_stopped_before_it_began_never_fetches():
    relay = relay_mod.RadioRelay("http://a", "audio/mpeg", lambda title: None)
    await relay.stop()
    await relay.start()
    assert relay._fetch_task is None


class _RefusedRelay(SlowRelay):
    expired = False

    def refusal_has_expired(self):
        return self.expired


async def test_a_refused_station_is_asked_again_but_not_at_once(default_session):
    refused = _RefusedRelay("http://a", "", None, None, None)
    refused.refused_status = 403
    default_session.radio_relay = refused
    assert await default_session.start_radio_relay("http://a", "audio/mpeg") is refused

    refused.expired = True
    assert default_session.reusable_radio_relay("http://a") is None
    again, fresh = await _starting(default_session, "http://a")
    fresh.answer.set()
    assert await again is fresh
    assert refused.stopped
