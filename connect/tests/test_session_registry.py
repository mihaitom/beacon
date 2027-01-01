"""Tests for core/session.py — SessionRegistry, get_session, reap_stale_sessions."""

import asyncio
import time

from delivery import ChromecastDelivery
from media import Track


def test_get_or_create_returns_same_instance_for_same_id():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    a = asyncio.run(registry.get_or_create("session-a"))
    b = asyncio.run(registry.get_or_create("session-a"))
    assert a is b


def test_get_or_create_isolates_different_ids():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    a = asyncio.run(registry.get_or_create("session-a"))
    b = asyncio.run(registry.get_or_create("session-b"))
    assert a is not b

    a.state.current_track = Track("1", "Song A", "Artist", 100, "")
    assert b.state.current_track is None


def test_get_returns_none_for_unknown_session_without_creating():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    assert registry.get("nope") is None
    assert registry.all() == []


def test_get_does_not_touch_last_seen():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    session = asyncio.run(registry.get_or_create("session-a"))
    session.last_seen = 0.0

    registry.get("session-a")

    assert session.last_seen == 0.0


def test_require_authenticated_session_does_not_create_a_session(client):
    """An unauthenticated caller (anyone with just CONNECT_TOKEN) hitting a
    require_authenticated_session-gated route with an arbitrary, never-seen
    X-Connect-Session must not be able to grow the registry — see
    core/session.py's require_authenticated_session docstring."""
    from core.session import registry

    r = client.get("/discover", headers={"X-Connect-Session": "never-seen-before"})

    assert r.status_code == 401
    assert registry.get("never-seen-before") is None


def test_a_session_opens_with_its_key_and_not_with_its_name(client):
    from core.session import SessionState, registry

    session = SessionState("s-alice")
    session.authenticated = True
    registry._sessions["s-alice"] = session
    registry.let_in("the-key", session)

    assert client.get("/status", headers={"X-Connect-Session": "the-key"}).status_code == 200
    assert client.get("/status?session=the-key").status_code == 200
    for name in ("s-alice", "default", session.stream_key):
        assert client.get("/status", headers={"X-Connect-Session": name}).status_code == 401


def test_a_session_that_is_gone_takes_its_keys_with_it():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    session = asyncio.run(registry.get_or_create("s-alice"))
    other = asyncio.run(registry.get_or_create("s-bob"))
    registry.let_in("a", session)
    registry.let_in("b", other)
    asyncio.run(registry.remove("s-alice"))
    asyncio.run(registry.get_or_create("s-alice"))
    assert registry.by_key("a") is None
    assert registry.by_key("b") is other


def test_get_session_keeps_no_session_for_somebody_not_signed_in():
    from core.session import get_session, registry

    session = asyncio.run(get_session(x_connect_session="from-header", session="from-query"))
    assert not session.authenticated
    assert registry.all() == []


def test_get_session_prefers_header_over_query():
    from core.session import SessionState, get_session, registry

    for name in ("header", "query"):
        registry._sessions[name] = SessionState(name)
        registry.let_in(f"from-{name}", registry._sessions[name])

    def named(header, query):
        return asyncio.run(get_session(x_connect_session=header, session=query)).session_id

    assert named("from-header", "from-query") == "header"
    assert named(None, "from-query") == "query"


def test_remove_pops_session():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    asyncio.run(registry.get_or_create("session-a"))
    removed = asyncio.run(registry.remove("session-a"))
    assert removed is not None
    assert removed.session_id == "session-a"
    assert registry.get("session-a") is None


def test_remove_missing_session_returns_none():
    from core.session import SessionRegistry

    registry = SessionRegistry()
    assert asyncio.run(registry.remove("nope")) is None


# ── reap_once ─────────────────────────────────────────────────────────────────


def test_reap_once_removes_idle_session_past_timeout():
    from core.session import SESSION_IDLE_TIMEOUT, reap_once, registry

    session = asyncio.run(registry.get_or_create("stale-session"))
    session.last_seen = time.time() - SESSION_IDLE_TIMEOUT - 1

    reaped = asyncio.run(reap_once())

    assert reaped == ["stale-session"]
    assert registry.get("stale-session") is None


def test_reap_once_leaves_recently_touched_session_alone():
    from core.session import reap_once, registry

    asyncio.run(registry.get_or_create("fresh-session"))

    reaped = asyncio.run(reap_once())

    assert reaped == []
    assert registry.get("fresh-session") is not None


def _stale_session(session_id: str, uri: str | None, streaming: bool = False):
    """A session whose last_seen is past the timeout, holding a delivery
    whose device reports `uri` as what it is currently playing (None = can't
    say). `streaming` is what the session itself believes about its own
    playback."""
    from unittest.mock import AsyncMock

    from core.session import SESSION_IDLE_TIMEOUT, registry

    session = asyncio.run(registry.get_or_create(session_id))
    session.stream_key = session_id
    delivery = ChromecastDelivery("TV")
    delivery.stop = AsyncMock()
    delivery.current_uri = AsyncMock(return_value=uri)
    session.state.active_delivery = delivery
    session.state.is_streaming = streaming
    session.last_seen = time.time() - SESSION_IDLE_TIMEOUT - 1
    return session, delivery


# ── what "idle" must not mean ────────────────────────────────────────────────


def test_reap_once_never_reaps_a_session_that_is_still_streaming():
    """The 2026-08-23 incident (see
    docs/investigations/casting/cast-stops-after-30-minutes.md). Nothing about
    casting touches last_seen once a track is under way — the /events
    heartbeat needs an open app window, and a GET /stream connection touches
    the session once, when the device opens it. So an 80-minute mix played
    with every tab closed ages its own session past the timeout while it is
    audibly playing, and the reap stopped the speaker 31 minutes in."""
    from core.session import reap_once, registry

    session, delivery = _stale_session("long-track", uri=None, streaming=True)

    reaped = asyncio.run(reap_once())

    assert reaped == []
    assert registry.get("long-track") is session
    delivery.stop.assert_not_awaited()
    # Not even asked: what it plays is irrelevant while we know we're casting.
    delivery.current_uri.assert_not_awaited()


def test_reap_once_leaves_a_paused_cast_alone():
    """Same reasoning one step later: somebody may well come back to it, and
    stopping the device under them is the same rudeness. Unlike a session
    that is actually streaming, though, this one is on a clock — see the
    test below."""
    from core.session import reap_once, registry

    session, delivery = _stale_session("paused-cast", uri=None, streaming=True)
    session.state.clock.is_paused = True

    assert asyncio.run(reap_once()) == []
    assert registry.get("paused-cast") is not None
    delivery.stop.assert_not_awaited()


def test_reap_once_reaps_a_cast_paused_past_the_pause_grace():
    """The other half of the rule above, and the reason it has a bound at
    all: is_streaming stays True across a pause, so exempting it outright
    meant a paused session was never reaped, however long ago anyone last
    touched it. Observed live 2026-09-11 — paused at 17:01, the Sonos still
    claimed at 22:17."""
    from core.session import PAUSED_IDLE_TIMEOUT, reap_once, registry

    session, delivery = _stale_session("long-paused-cast", uri=None, streaming=True)
    session.state.clock.is_paused = True
    session.last_seen = time.time() - PAUSED_IDLE_TIMEOUT - 1

    assert asyncio.run(reap_once()) == ["long-paused-cast"]
    assert registry.get("long-paused-cast") is None
    delivery.stop.assert_awaited()


# ── what a reap does to the device it finds ──────────────────────────────────


def test_reap_once_stops_delivery_and_releases_claims():
    from core.claims import claims
    from core.session import reap_once, registry
    from core.state import stream_url

    _, delivery = _stale_session("stale-with-delivery", stream_url("stale-with-delivery"))
    asyncio.run(claims.claim("chromecast", "TV", "stale-with-delivery"))

    asyncio.run(reap_once())

    delivery.stop.assert_awaited_once()
    assert claims.owner_of("chromecast", "TV") is None
    assert registry.get("stale-with-delivery") is None


def test_reap_once_leaves_a_device_playing_someone_elses_stream_alone():
    """Same speaker, different owner: the device answers with a URL that
    isn't this session's stream (another instance's port, or another
    session's id), so stopping it would cut off playback nobody asked to
    end — the 2026-08-22 incident, where a second Beacon instance on the
    same host lost its cast to exactly this."""
    from core.session import reap_once, registry

    _, delivery = _stale_session("stale-taken-over", "http://10.0.0.5:9071/stream/other")

    reaped = asyncio.run(reap_once())

    delivery.stop.assert_not_awaited()
    assert reaped == ["stale-taken-over"]  # the session still goes away
    assert registry.get("stale-taken-over") is None


def test_reap_once_still_stops_a_device_that_cannot_report_its_uri():
    """AirPlay and anything else without a transport to query — unchanged
    behaviour, and the safer default for a session that has already stopped
    streaming: a speaker left playing forever is worse than a stop that was
    already justified while the session lived."""
    from core.session import reap_once

    _, delivery = _stale_session("stale-silent-device", None)

    asyncio.run(reap_once())

    delivery.stop.assert_awaited_once()


def test_reap_once_survives_a_device_that_errors_on_the_uri_lookup():
    from unittest.mock import AsyncMock

    from core.session import reap_once

    _, delivery = _stale_session("stale-uri-error", None)
    delivery.current_uri = AsyncMock(side_effect=RuntimeError("device unreachable"))

    asyncio.run(reap_once())  # must not raise

    delivery.stop.assert_awaited_once()  # unknown counts as ours


def test_reap_once_still_reaps_a_session_whose_delivery_wont_stop():
    from unittest.mock import AsyncMock

    from core.session import reap_once, registry

    _, delivery = _stale_session("stale-unresponsive", None)
    delivery.stop = AsyncMock(side_effect=RuntimeError("device unreachable"))

    reaped = asyncio.run(reap_once())  # must not raise

    assert reaped == ["stale-unresponsive"]
    assert registry.get("stale-unresponsive") is None


def test_device_is_still_ours_matches_the_url_extension_the_device_was_given():
    """Every dispatch builds its URL with a format extension (stream_url()'s
    `content_type`) and the device reports that back verbatim, so comparing
    against the bare URL never matched for a cast device at all. Observed
    live 2026-09-14: a Sonos playing '.../stream/<id>.flac' was logged as
    playing "not this session's stream" and left alone — the one check that
    is supposed to decide whether a reap may stop a speaker always said no."""
    from core.session import _device_is_still_ours
    from core.state import stream_url

    session, _ = _stale_session("flac-cast", f"{stream_url('flac-cast')}.flac")

    assert asyncio.run(_device_is_still_ours(session)) is True


def test_device_is_still_ours_is_not_fooled_by_another_session_with_an_extension():
    """The extension is all that gets ignored — the session id in the URL
    still has to be ours, or the 2026-08-22 incident is back."""
    from core.session import _device_is_still_ours
    from core.state import stream_url

    session, _ = _stale_session("mine", f"{stream_url('someone-else')}.flac")

    assert asyncio.run(_device_is_still_ours(session)) is False


def test_device_is_still_ours_compares_against_the_station_url_for_radio():
    """Cast directly, the station URL is what was handed to the device, so
    that's what its answer has to match, whole. A station URL ending in a
    format extension of its own is not ours to trim off the way a /stream
    URL's is."""
    from core.session import _device_is_still_ours

    session, _ = _stale_session("radio-session", "http://radio/stream.mp3")
    session.state.radio_info = {"title": "FIP", "url": "http://radio/stream.mp3"}

    assert asyncio.run(_device_is_still_ours(session)) is True


def test_device_is_still_ours_compares_against_the_relay_for_a_relayed_station():
    """Relayed, the default, the device plays Beacon's own relay rather than
    the station. Compared against the station URL, a reap never stopped a
    speaker playing a relayed station."""
    from core.session import _device_is_still_ours
    from core.state import radio_stream_url

    session, _ = _stale_session("relayed-radio", radio_stream_url("relayed-radio"))
    session.state.radio_info = {"title": "FIP", "url": "http://radio/stream.mp3", "relayed": True}

    assert asyncio.run(_device_is_still_ours(session)) is True


def test_device_is_still_ours_is_not_fooled_by_another_sessions_relay():
    from core.session import _device_is_still_ours
    from core.state import radio_stream_url

    session, _ = _stale_session("my-radio", radio_stream_url("someone-else"))
    session.state.radio_info = {"title": "FIP", "url": "http://radio/stream.mp3", "relayed": True}

    assert asyncio.run(_device_is_still_ours(session)) is False


async def test_reap_stale_sessions_calls_reap_once_after_the_interval():
    from unittest.mock import AsyncMock, patch

    from core.session import reap_stale_sessions

    with (
        patch("core.session.asyncio.sleep", side_effect=[None, asyncio.CancelledError()]),
        patch("core.session.reap_once", new=AsyncMock()) as reap_once_mock,
    ):
        task = asyncio.create_task(reap_stale_sessions())
        try:
            await task
        except asyncio.CancelledError:
            pass

    reap_once_mock.assert_awaited_once()


# ── radio metadata watch lifecycle ──────────────────────────────────────────


async def _hang_forever(url, on_title_change, on_stream_info=None):
    """Stands in for core.icy_metadata.watch() — a real one only ever
    returns when cancelled or when the station has nothing more to say
    (see that module's own tests), neither of which these lifecycle tests
    care about; they only care whether SessionState starts/cancels the
    right task. `on_stream_info` is accepted and ignored for the same reason:
    what the station reports is core/icy_metadata.py's business, not this
    file's."""
    await asyncio.sleep(3600)


def test_start_radio_metadata_watch_starts_a_cancellable_background_task():
    from unittest.mock import patch

    from core.session import SessionState

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            assert session._radio_metadata_task is not None
            assert not session._radio_metadata_task.done()

    asyncio.run(run())


def test_stop_radio_metadata_watch_keeps_the_stream_info_a_relay_is_feeding():
    """routes/playback.py's /play-url starts the relay and *then* stops the
    independent watch, because the relay reports the same titles. A station
    states its bitrate exactly once per connection, in the response
    headers, so clearing it here unconditionally would wipe exactly what
    the relay had just reported, with nothing to bring it back until the
    next reconnect."""
    from core.session import SessionState

    session = SessionState("s")
    session.radio_relay = object()  # only its presence is read
    session._set_radio_stream_info(320, "MP3")

    session.stop_radio_metadata_watch()

    assert session.radio_bitrate == 320
    assert session.radio_codec == "MP3"


async def _noop_stop() -> None:
    """A stand-in relay's own stop() - stop_radio_relay() awaits it."""


def test_stop_radio_metadata_watch_keeps_the_title_a_relay_is_feeding():
    """Same reasoning as the bitrate above, and the same call site: a
    relayed /play-url stops this watch on every dispatch, its retries and
    re-dispatches included. A station sends only *changed* titles, so a
    title cleared here does not come back until the next track - which is
    how the now-playing line went blank in the player bar while the
    station's log kept filling."""
    from types import SimpleNamespace

    from core.session import SessionState

    session = SessionState("s")
    # Its presence is what the guard reads; the url is what the title gets
    # logged against, same as a real relay's.
    session.radio_relay = SimpleNamespace(url="http://station/a")
    session._set_radio_title("Fun. - We Are Young")

    session.stop_radio_metadata_watch()

    assert session.radio_title == "Fun. - We Are Young"


def test_stop_radio_relay_clears_the_title_it_was_feeding():
    """The other half: with the watch's own clear now guarded, stopping the
    relay has to drop the title, or the last thing a stopped station played
    would sit in the player bar indefinitely. Both teardown paths call the
    two in this order, with the relay still in place for the first of them
    - which is exactly the case the guard above skips."""
    import asyncio
    from types import SimpleNamespace

    from core.session import SessionState

    async def run():
        session = SessionState("s")
        session.radio_relay = SimpleNamespace(url="http://station/a", stop=_noop_stop)
        session._set_radio_title("Fun. - We Are Young")

        session.stop_radio_metadata_watch()
        assert session.radio_title == "Fun. - We Are Young"  # guarded, still relaying
        await session.stop_radio_relay()

        assert session.radio_title is None

    asyncio.run(run())


def test_stop_radio_metadata_watch_clears_the_stream_info_with_no_relay():
    """The local/direct case, where this watch *is* the only reader."""
    from core.session import SessionState

    session = SessionState("s")
    session._set_radio_stream_info(320, "MP3")

    session.stop_radio_metadata_watch()

    assert session.radio_bitrate is None
    assert session.radio_codec is None


def test_start_radio_metadata_watch_is_a_no_op_for_the_same_url():
    """See its own docstring - a casting client's periodic /play-url
    retries must not restart (and so briefly drop) the watch every time."""
    from unittest.mock import patch

    from core.session import SessionState

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            first_task = session._radio_metadata_task
            session.start_radio_metadata_watch("http://station/a")
            assert session._radio_metadata_task is first_task

    asyncio.run(run())


def test_start_radio_metadata_watch_retries_a_task_that_already_finished():
    """A station with no ICY support returns for good on its own (see
    icy_metadata.watch()'s own docstring) - correctly never restarted for
    that same, still-uninteresting URL. A task that instead died from an
    unexpected exception looks identical from here (also done()), and must
    not be mistaken for "still running" and left dead forever."""
    from unittest.mock import patch

    from core.session import SessionState

    async def already_done(url, on_title_change, on_stream_info=None):
        return

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=already_done):
            session.start_radio_metadata_watch("http://station/a")
            await asyncio.sleep(0)  # let the task actually finish
            first_task = session._radio_metadata_task
            assert first_task.done()

            session.start_radio_metadata_watch("http://station/a")

            assert session._radio_metadata_task is not first_task

    asyncio.run(run())


def test_start_radio_metadata_watch_restarts_for_a_different_url():
    from unittest.mock import patch

    from core.session import SessionState

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            first_task = session._radio_metadata_task
            session.start_radio_metadata_watch("http://station/b")
            assert session._radio_metadata_task is not first_task
            assert first_task.cancelled() or first_task.cancelling()

    asyncio.run(run())


def test_stop_radio_metadata_watch_cancels_the_task_and_clears_the_title():
    from unittest.mock import patch

    from core.session import SessionState

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            session._set_radio_title("Artist - Track")
            task = session._radio_metadata_task

            session.stop_radio_metadata_watch()

            assert session.radio_title is None
            assert session._radio_metadata_task is None
            assert task.cancelled() or task.cancelling()

    asyncio.run(run())


def test_stop_radio_metadata_watch_is_a_harmless_no_op_when_nothing_is_running():
    from core.session import SessionState

    session = SessionState("s")
    session.stop_radio_metadata_watch()  # must not raise
    assert session.radio_title is None


def test_reap_once_cancels_a_running_radio_metadata_watch():
    from unittest.mock import patch

    from core.session import reap_once, registry

    session, _ = _stale_session("stale-radio", None)

    async def run():
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            task = session._radio_metadata_task

            await reap_once()

            assert registry.get("stale-radio") is None
            assert task.cancelled() or task.cancelling()

    asyncio.run(run())


# ── track_label ────────────────────────────────────────────────────────────────


def test_track_label_formats_artist_and_title(default_session):
    from core.session import track_label

    default_session.state.current_track = Track("1", "Song Title", "Artist Name", 200, "")

    assert track_label(default_session) == "Artist Name - Song Title"


def test_track_label_omits_dash_when_no_artist(default_session):
    from core.session import track_label

    default_session.state.current_track = Track("1", "Song Title", "", 200, "")

    assert track_label(default_session) == "Song Title"


def test_track_label_uses_radio_title_when_no_track(default_session):
    from core.session import track_label

    default_session.state.radio_info = {"title": "Radio FM", "url": "http://stream"}

    assert track_label(default_session) == "Radio FM"


def test_track_label_none_when_nothing_playing(default_session):
    from core.session import track_label

    assert track_label(default_session) is None


# ── A relay nothing is listening to any more ──────────────────────────────
# See SessionState._radio_relay_orphaned() and core/radio_relay.py's
# _watch_for_orphan(): radio stopped at the speaker itself reaches this
# backend only as the device closing its connection, and nothing used to
# draw a conclusion from that — the station went on being fetched for as
# long as the backend ran.


def _session_with_a_relay(radio_info=None):
    from types import SimpleNamespace

    from core.session import SessionState

    session = SessionState("s")
    session.radio_relay = SimpleNamespace(url="http://station/a", stop=_noop_stop)
    session.state.radio_info = radio_info
    return session


async def test_an_orphaned_cast_relay_ends_the_station_for_the_session():
    session = _session_with_a_relay({"url": "http://station/a", "relayed": True})
    st = session.state
    st.is_streaming = True
    st.active_delivery = object()
    broadcasts = []

    async def record(status):
        broadcasts.append(status)

    session.event_bus.broadcast = record

    assert await session._radio_relay_orphaned() is True

    assert session.radio_relay is None
    assert st.radio_info is None
    assert st.is_streaming is False
    assert st.active_delivery is None
    # Every client watching has to be told, or the app keeps showing a
    # station that stopped playing minutes ago.
    assert len(broadcasts) == 1
    # Flagged, because to a client this otherwise looks exactly like the
    # cast being ended from the app — which hands the station back to that
    # machine's own speakers. Reported live 2026-09-12: a station stopped
    # at the speaker started playing on the phone 90s later.
    assert broadcasts[0]["orphaned"] is True


async def test_an_orphaned_local_relay_is_torn_down_without_touching_the_session():
    """Local playback's relay is started lazily by /stream/radio-local and
    would have been stopped by /radio-metadata/stop — an app that was
    closed or killed never gets that call out. There is nothing else of
    this session's to end: it was never casting."""
    session = _session_with_a_relay(None)
    st = session.state
    st.is_streaming = False
    broadcasts = []

    async def record(status):
        broadcasts.append(status)

    session.event_bus.broadcast = record

    assert await session._radio_relay_orphaned() is True

    assert session.radio_relay is None
    assert broadcasts == []


async def test_a_paused_cast_keeps_its_relay():
    """A cast device with no native pause stops its transport, which closes
    its connection here exactly like leaving would — and it is expected
    back on /resume. Same question core/stream_disconnect.py's
    mark_disconnected_if_not_reconnected() asks before concluding a
    track's device is gone."""
    session = _session_with_a_relay({"url": "http://station/a", "relayed": True})
    st = session.state
    st.is_streaming = True
    st.clock.pause(0.0)

    assert await session._radio_relay_orphaned() is False

    assert session.radio_relay is not None
    assert st.radio_info is not None
    assert st.is_streaming is True


def test_current_stream_dispatch_names_a_track_s_url_after_its_resolved_format():
    """The URL's extension and the announced type come from the same
    resolved format, so a device never fetches a .mp3 announced as FLAC."""
    from core.session import SessionState, current_stream_dispatch
    from core.streamer import OutputFormat

    session = SessionState("s")
    session.stream_key = "s"
    session.state.current_output_format = OutputFormat(content_type="audio/flac")

    url, content_type = current_stream_dispatch(session)

    assert content_type == "audio/flac"
    assert url.endswith("/stream/s.flac")


def test_status_names_the_current_song_with_its_cover():
    from unittest.mock import MagicMock

    from core.session import SessionState, build_status_dict

    session = SessionState("s")
    session.media = MagicMock()
    session.media.get_cover_art_url = lambda cover_id: f"http://covers/{cover_id}"
    session.state.current_track = Track(
        id="1", title="Song", artist="Artist", duration=180, cover_art_id="c1"
    )

    song = build_status_dict(session)["current_song"]

    assert song["id"] == "1"
    assert song["title"] == "Song"
    assert song["cover_art_url"] == "http://covers/c1"


def test_status_reports_a_speaker_s_own_repeat_setting():
    """The app tells the listener about a speaker repeating by itself from
    this (stores/connect.ts's noticeDeviceRepeat())."""
    from core.session import SessionState, build_status_dict
    from delivery import SonosDelivery

    session = SessionState("s")
    session.state.active_delivery = SonosDelivery("Küche")
    session.state.device_repeat["sonos:Küche"] = True

    (target,) = build_status_dict(session)["targets"]

    assert target["device_repeat"] is True


def test_status_carries_the_event_loop_s_recent_stall():
    from unittest.mock import patch

    from core.session import SessionState, build_status_dict

    with patch("core.session.peak_lag", return_value=1.5):
        info = build_status_dict(SessionState("s"))["stream_info"]

    assert info["loop_lag"] == 1.5


def test_starting_a_relay_stops_a_running_metadata_watch():
    """Switching "play straight from the station" off mid-station left the
    title-only watch connected next to the relay, which reads the same
    titles - and the watch reconnects on its own, forever. The relay's first
    title has to survive the hand-over."""
    from unittest.mock import patch

    from core.session import SessionState

    class TitledRelay:
        def __init__(self, url, _content_type, on_title_change, *_args, **_kwargs):
            self.url = url
            self._on_title_change = on_title_change

        async def start(self):
            self._on_title_change("New Artist - New Track")

        async def stop(self):
            pass

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            task = session._radio_metadata_task
            with patch("core.session.RadioRelay", TitledRelay):
                await session.start_radio_relay("http://station/a", "audio/mpeg")

            assert session._radio_metadata_task is None
            assert task.cancelled() or task.cancelling()
            assert session.radio_title == "New Artist - New Track"

    asyncio.run(run())


def test_reusing_a_running_relay_stops_a_metadata_watch_too():
    from unittest.mock import patch

    from core.session import SessionState

    class RunningRelay:
        url = "http://station/a"
        refused_status = None

    async def run():
        session = SessionState("s")
        with patch("core.session.icy_metadata.watch", new=_hang_forever):
            session.start_radio_metadata_watch("http://station/a")
            session.radio_relay = RunningRelay()
            await session.start_radio_relay("http://station/a", "audio/mpeg")

            assert session._radio_metadata_task is None

    asyncio.run(run())
