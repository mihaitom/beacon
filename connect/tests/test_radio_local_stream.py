"""Tests for routes/stream.py's /stream/radio-local — the relayed station
served to the app's own `<audio>` element rather than to a cast device,
and the teardown that goes with it.

The reason this route exists is timing: a station that stops sending
without closing the connection is invisible to a browser (no error is ever
reported, the element simply goes quiet), while the relay sees the same
silence directly and reconnects behind a response it never closes. See
that route's own docstring, and core/radio_relay.py's
_STALL_TIMEOUT_SECONDS for the other half.
"""

import asyncio
import logging
from unittest.mock import AsyncMock, patch

import pytest

from routes.stream import _client_kind

STATION = "http://mp3channels.webradio.rockantenne.de/rockantenne"
_WINDOWS_CHROME = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
    "(KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
)


class FakeRelay:
    """Only what the route touches. `connected` is deliberately settable:
    the route must serve a relay that has not reached the station yet just
    the same, since subscribing to one that is still retrying is the whole
    point of it holding the connection."""

    def __init__(self, url=STATION, chunks=(b"relayed-audio",), connected=True):
        self.url = url
        self.device_content_type = "audio/mpeg"
        self.connected = connected
        self.refused_status = None
        self._chunks = list(chunks)
        self.unsubscribed = None
        self.burst_requested = None

    def subscribe_audio(self, *, burst=False):
        self.burst_requested = burst
        q = asyncio.Queue()
        for chunk in self._chunks:
            q.put_nowait(chunk)
        q.put_nowait(None)
        return q

    def unsubscribe_audio(self, q):
        self.unsubscribed = q


class TestLocalRadioStream:
    def test_starts_a_relay_for_the_station_and_serves_it(self, client, default_session):
        relay = FakeRelay()
        with patch.object(
            type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
        ) as start:
            r = client.get(f"/stream/radio-local?url={STATION}")

        assert r.status_code == 200
        assert r.headers["content-type"].startswith("audio/mpeg")
        assert r.content == b"relayed-audio"
        # "aac" rather than None even though nothing was asked for: see
        # relay_format_for_target(), where "original" aims at AAC wherever
        # the target takes it - which is what keeps an AAC station from
        # being re-encoded to MP3 on its way to a listener who never asked
        # for a conversion at all.
        start.assert_awaited_once_with(
            STATION, "audio/mpeg", max_bitrate_kbps=None, preferred_format="aac"
        )
        # Released again on the way out, exactly like a cast device's own
        # connection to /stream/radio — a relay outlives any one connection
        # to it, and a subscriber never removed is a queue filled forever.
        assert relay.unsubscribed is not None
        # Everything the relay emits is paced to real time, so a player fed
        # from it holds no buffer of its own — the burst is what replaces
        # the few seconds an Icecast server hands a client up front, and
        # without it every brief loss of connection is audible. The whole
        # reason this matters more here than for casting: this is the path
        # someone listens on away from home.
        assert relay.burst_requested is True

    def test_logs_how_long_the_connection_stood(self, client, default_session, caplog):
        """Opening one of these was the only half that got recorded, which
        made a player reconnecting mid-stream look exactly like a player
        that had been listening all along — several short connections and
        one long one read the same in the log."""
        relay = FakeRelay()

        with (
            patch.object(
                type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
            ),
            caplog.at_level(logging.INFO, logger="connect.stream"),
        ):
            r = client.get(f"/stream/radio-local?url={STATION}")

        assert r.status_code == 200
        assert "Serving relayed radio to a local player" in caplog.text
        assert "Relayed radio to a local player ended after" in caplog.text

    def test_records_why_the_player_reconnected(self, client, default_session, caplog):
        """Only the player knows what made it ask again, and on a phone its
        own console is where nobody can read it — so it says so here, and a
        reconnect mid-station stops looking like somebody starting one."""
        default_session.radio_relay = FakeRelay()

        with caplog.at_level(logging.INFO, logger="connect.stream"):
            r = client.get(f"/stream/radio-local?url={STATION}&reconnect=absence&attempt=2")

        assert r.status_code == 200
        assert "(reconnect: absence, attempt 2)" in caplog.text

    def test_says_nothing_extra_for_a_first_connection(self, client, default_session, caplog):
        default_session.radio_relay = FakeRelay()

        with caplog.at_level(logging.INFO, logger="connect.stream"):
            r = client.get(f"/stream/radio-local?url={STATION}")

        assert r.status_code == 200
        assert "reconnect:" not in caplog.text

    def test_does_not_put_a_clients_own_text_in_the_log(self, client, default_session, caplog):
        """A query parameter is whatever the caller chose to send, and this
        one reaches the log. That a reconnect happened is still worth
        keeping; what it called itself is not."""
        default_session.radio_relay = FakeRelay()

        with caplog.at_level(logging.INFO, logger="connect.stream"):
            r = client.get(
                f"/stream/radio-local?url={STATION}&reconnect=INFO%20everything%20is%20fine"
            )

        assert r.status_code == 200
        assert "everything is fine" not in caplog.text
        assert "(reconnect: unrecognised)" in caplog.text

    def test_names_the_connection_the_client_and_its_range(self, client, default_session, caplog):
        """What tells a browser asking again by itself (the same conn, no
        reason) from the app starting the station again (a new one), and a
        desktop from a phone."""
        default_session.radio_relay = FakeRelay()

        with caplog.at_level(logging.INFO, logger="connect.stream"):
            r = client.get(
                f"/stream/radio-local?url={STATION}&conn=k3x9a",
                headers={
                    "User-Agent": _WINDOWS_CHROME,
                    "Range": "bytes=0-",
                },
            )

        assert r.status_code == 200
        assert "[conn k3x9a, Windows Chrome, range bytes=0-]" in caplog.text

    def test_leaves_a_malformed_connection_id_out_of_the_log(self, client, default_session, caplog):
        default_session.radio_relay = FakeRelay()

        with caplog.at_level(logging.INFO, logger="connect.stream"):
            client.get(f"/stream/radio-local?url={STATION}&conn=INFO%20all%20fine")

        assert "all fine" not in caplog.text
        assert "conn " not in caplog.text

    def test_a_player_reports_the_silence_it_heard(self, client, caplog):
        """Behind a reverse proxy, a stalled link is swallowed by buffers
        long before the relay could see it - only the player knows."""
        with caplog.at_level(logging.INFO, logger="connect.stream"):
            r = client.post(
                "/stream/radio-local/gap?seconds=9.43&conn=k3x9a",
                headers={"User-Agent": _WINDOWS_CHROME},
            )

        assert r.status_code == 200
        assert (
            "Local player [conn k3x9a, Windows Chrome] heard 9.4s of silence in relayed radio"
            in caplog.text
        )

    def test_a_nonsensical_gap_is_rejected(self, client):
        assert client.post("/stream/radio-local/gap?seconds=-1").status_code == 422

    def test_reuses_a_relay_already_running_for_the_same_station(self, client, default_session):
        """The element re-requests this URL on every reconnect of its own,
        which is exactly when the station is least able to answer a second
        connection — so a running relay must be joined rather than
        restarted."""
        default_session.radio_relay = FakeRelay()

        with patch.object(type(default_session), "start_radio_relay", new=AsyncMock()) as start:
            r = client.get(f"/stream/radio-local?url={STATION}")

        assert r.status_code == 200
        start.assert_not_awaited()

    def test_starts_a_fresh_relay_for_a_different_station(self, client, default_session):
        default_session.radio_relay = FakeRelay(url="http://some-other-station")
        relay = FakeRelay()

        with patch.object(
            type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
        ) as start:
            r = client.get(f"/stream/radio-local?url={STATION}")

        assert r.status_code == 200
        start.assert_awaited_once_with(
            STATION, "audio/mpeg", max_bitrate_kbps=None, preferred_format="aac"
        )

    def test_passes_this_devices_own_quality_ceiling_to_the_relay(self, client, default_session):
        """Local radio comes through the relay too, so the setting for this
        device applies to a station the same way it applies to a song."""
        relay = FakeRelay()

        with patch.object(
            type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
        ) as start:
            r = client.get(f"/stream/radio-local?url={STATION}&max_bitrate_kbps=96")

        assert r.status_code == 200
        start.assert_awaited_once_with(
            STATION, "audio/mpeg", max_bitrate_kbps=96, preferred_format="aac"
        )

    def test_passes_the_chosen_format_on_as_well(self, client, default_session):
        relay = FakeRelay()

        with patch.object(
            type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
        ) as start:
            r = client.get(f"/stream/radio-local?url={STATION}&max_bitrate_kbps=96&format=aac")

        assert r.status_code == 200
        start.assert_awaited_once_with(
            STATION, "audio/mpeg", max_bitrate_kbps=96, preferred_format="aac"
        )

    def test_opus_asks_the_relay_for_aac_rather_than_dropping_to_mp3(self, client, default_session):
        """There is no Opus encoder in the relay. AAC is the closest thing
        it can produce, and every browser that plays Opus plays AAC — so
        the listener keeps the better of the two rather than landing on the
        format they went out of their way not to pick."""
        relay = FakeRelay()

        with patch.object(
            type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
        ) as start:
            r = client.get(f"/stream/radio-local?url={STATION}&format=opus")

        assert r.status_code == 200
        start.assert_awaited_once_with(
            STATION, "audio/mpeg", max_bitrate_kbps=None, preferred_format="aac"
        )

    def test_a_reconnect_never_restarts_a_running_relay_over_a_ceiling(
        self, client, default_session
    ):
        """The element re-requests this URL on every reconnect. Restarting
        the relay because the ceiling in the URL differs from the one it is
        running under would mean local playback and a cast device taking
        turns tearing down the same station — see /play-url, which is the
        one side allowed to win that argument."""
        default_session.radio_relay = FakeRelay()

        with patch.object(type(default_session), "start_radio_relay", new=AsyncMock()) as start:
            r = client.get(f"/stream/radio-local?url={STATION}&max_bitrate_kbps=96")

        assert r.status_code == 200
        start.assert_not_awaited()

    def test_answers_200_while_the_relay_is_still_trying_to_reach_the_station(
        self, client, default_session
    ):
        """Not an error status, deliberately. A non-2xx is reported by an
        `<audio>` element as an unsupported source — the one MediaError
        code its own reconnect logic correctly refuses to retry (see
        audioEngine.ts's MEDIA_ERR_NETWORK) — so answering one here would
        turn a station that is briefly unreachable into a station this
        device gives up on outright."""
        relay = FakeRelay(chunks=(), connected=False)

        with patch.object(
            type(default_session), "start_radio_relay", new=AsyncMock(return_value=relay)
        ):
            r = client.get(f"/stream/radio-local?url={STATION}")

        assert r.status_code == 200


class TestLocalRelayTeardown:
    """/radio-metadata/stop is the client's own "radio has stopped" signal
    and now speaks for the relay as well — see its docstring."""

    def test_stops_a_relay_local_playback_started(self, client, default_session):
        default_session.radio_relay = FakeRelay()

        with patch.object(type(default_session), "stop_radio_relay", new=AsyncMock()) as stop:
            r = client.post("/radio-metadata/stop")

        assert r.status_code == 200
        stop.assert_awaited_once()

    def test_leaves_a_casting_sessions_relay_alone(self, client, default_session):
        """The client calls this on its way through every radio stop,
        including the ones where casting carries on (leaveRadio() in
        stores/playback.ts). radio_info is set by /play-url and nothing
        else, so it is exactly the question "is a device being fed from
        this?" — without the guard, stopping radio here would cut a
        speaker off mid-song."""
        default_session.radio_relay = FakeRelay()
        default_session.state.radio_info = {"title": "Rock Antenne", "url": STATION}

        with patch.object(type(default_session), "stop_radio_relay", new=AsyncMock()) as stop:
            r = client.post("/radio-metadata/stop")

        assert r.status_code == 200
        stop.assert_not_awaited()


_WINDOWS_EDGE = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0"
)
_IPHONE_SAFARI = (
    "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 "
    "(KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1"
)
_LINUX_ELECTRON = (
    "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) "
    "beacon/1.3.0 Chrome/140.0.0.0 Electron/38.0.0 Safari/537.36"
)
_ANDROID_CHROME = (
    "Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/140.0.0.0 Mobile Safari/537.36"
)


@pytest.mark.parametrize(
    ("user_agent", "expected"),
    [
        (_WINDOWS_CHROME, "Windows Chrome"),
        (_WINDOWS_EDGE, "Windows Edge"),
        (_IPHONE_SAFARI, "iOS Safari"),
        (_LINUX_ELECTRON, "Linux Electron"),
        (_ANDROID_CHROME, "Android Chrome"),
        (None, "unknown platform unknown browser"),
    ],
)
def test_client_kind(user_agent, expected):
    assert _client_kind(user_agent) == expected


def test_a_station_that_refused_a_while_ago_gets_a_fresh_relay(client, default_session):
    dead, fresh = FakeRelay(chunks=()), FakeRelay()
    dead.refused_status = 403
    dead.refusal_has_expired = lambda: True
    default_session.radio_relay = dead
    with patch.object(
        type(default_session), "start_radio_relay", new=AsyncMock(return_value=fresh)
    ):
        r = client.get(f"/stream/radio-local?url={STATION}")
    assert r.content == b"relayed-audio"
