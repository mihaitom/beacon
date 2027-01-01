"""Tests for routes/devices.py — /device-stop."""

import logging
from unittest.mock import AsyncMock, MagicMock, patch

from delivery import (
    AirPlayDelivery,
    ChromecastDelivery,
    DeliveryManager,
    DlnaDelivery,
    SonosDelivery,
)


def test_device_stop_chromecast_resets_state_when_last(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock()) as stop:
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert r.status_code == 200
    assert r.json()["status"] == "stopped"
    stop.assert_awaited_once()
    assert default_session.state.is_streaming is False
    assert default_session.state.active_delivery is None


def test_device_stop_chromecast_keeps_remaining_deliveries(client, default_session):
    remaining_sonos = SonosDelivery("Küche")
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [ChromecastDelivery("TV"), remaining_sonos]
    )

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock()):
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert r.json()["status"] == "stopped"
    assert default_session.state.is_streaming is True
    assert default_session.state.active_delivery is remaining_sonos


def test_device_stop_airplay_branch(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.active_delivery = AirPlayDelivery("HomePod")

    with patch.object(AirPlayDelivery, "stop", new=AsyncMock()) as stop:
        r = client.post("/device-stop?device_type=airplay&name=HomePod")

    assert r.json()["status"] == "stopped"
    stop.assert_awaited_once()
    assert default_session.state.active_delivery is None


def test_device_stop_airplay_stops_the_real_instance(client, default_session):
    """Regression test: /device-stop used to construct a fresh
    AirPlayDelivery(name) and call stop() on THAT instead of the real,
    currently-streaming instance held in session.state.active_delivery — a
    no-op, since AirPlay's stream task/connection live on the instance
    itself (see delivery/airplay.py), leaving the RAOP stream running
    forever after deselecting the device in the frontend. Patching the
    class (as the other AirPlay test above does) wouldn't catch this — it
    intercepts stop() on ANY instance — so this asserts object identity."""
    real = AirPlayDelivery("HomePod")
    real.stop = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = real

    r = client.post("/device-stop?device_type=airplay&name=HomePod")

    assert r.json()["status"] == "stopped"
    real.stop.assert_awaited_once()


def test_device_stop_returns_error_on_exception(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock(side_effect=RuntimeError("boom"))):
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert "error" in r.json()


def test_device_stop_dlna_branch(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DlnaDelivery("Receiver")

    with patch.object(DlnaDelivery, "stop", new=AsyncMock()) as stop:
        r = client.post("/device-stop?device_type=dlna&name=Receiver")

    assert r.json()["status"] == "stopped"
    stop.assert_awaited_once()
    assert default_session.state.active_delivery is None


# ── Sonos branch — coordinator/follower ungrouping, restart on the rest ─────


def _fake_soco_device(
    name: str, is_coordinator: bool = True, coordinator: MagicMock | None = None
) -> MagicMock:
    """A stand-in SoCo device. `coordinator` is the device this one follows;
    left out, it coordinates its own group of one, which is what a standalone
    Sonos actually reports — and what /device-stop now uses to tell a real
    follower (silenced when its coordinator stops, so it needs re-dispatching)
    apart from an unrelated speaker playing its own stream."""
    device = MagicMock()
    device.player_name = name
    device.uid = f"uid:{name}"
    device.is_coordinator = is_coordinator
    device.group.coordinator = coordinator if coordinator is not None else device
    return device


def test_device_stop_sonos_device_not_found_on_network(client, default_session, caplog):
    """The delivery instance itself is still matched/removed by type+name
    (independent of the live network lookup below) — only the raw-device
    stop() call is skipped when soco can no longer find it out there."""
    default_session.state.is_streaming = True
    default_session.state.active_delivery = SonosDelivery("Küche")

    with (
        patch("delivery.sonos_discovery.discover_zones", return_value=[]),
        caplog.at_level(logging.WARNING, logger="connect.devices"),
    ):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    assert "not found on network" in caplog.text
    assert default_session.state.active_delivery is None


def test_device_stop_sonos_standalone_coordinator_just_stops(client, default_session):
    raw = _fake_soco_device("Küche", is_coordinator=True)
    default_session.state.is_streaming = True
    default_session.state.active_delivery = SonosDelivery("Küche")

    with patch("delivery.sonos_discovery.discover_zones", return_value=[raw]):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    raw.stop.assert_called_once()
    raw.unjoin.assert_not_called()  # no followers to ungroup, wasn't itself one


def test_device_stop_sonos_follower_unjoins_itself_before_stopping(client, default_session):
    """Not the coordinator — must leave its group first so stopping it
    doesn't also kill playback for the rest of the group."""
    raw = _fake_soco_device("Wohnzimmer", is_coordinator=False)
    default_session.state.is_streaming = True
    default_session.state.active_delivery = SonosDelivery("Wohnzimmer")

    with patch("delivery.sonos_discovery.discover_zones", return_value=[raw]):
        r = client.post("/device-stop?device_type=sonos&name=Wohnzimmer")

    assert r.json()["status"] == "stopped"
    raw.unjoin.assert_called_once()
    raw.stop.assert_called_once()


def test_device_stop_sonos_coordinator_ungroups_followers_and_restarts_the_stream(
    client, default_session
):
    """Stopping the coordinator of a still-active group must not silence the
    remaining followers — they get ungrouped (each becomes its own
    coordinator) and the stream restarts on them, instead of the whole
    group falling silent along with the one device the user deselected."""
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    coordinator_delivery = SonosDelivery("Küche")
    follower_delivery = SonosDelivery("Wohnzimmer")
    follower_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
    ):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    raw_follower.unjoin.assert_called_once()
    raw_coordinator.stop.assert_called_once()
    assert default_session.state.active_delivery is follower_delivery
    follower_delivery.play.assert_awaited_once()
    assert default_session.state.is_streaming is True


def test_device_stop_sonos_coordinator_that_refuses_to_stop_still_restarts_its_followers(
    client, default_session
):
    """By the time the coordinator's own stop fails, its followers are
    already split off and silent - they need their stream back all the
    same, and the failure is still reported."""
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_coordinator.stop.side_effect = RuntimeError("UPnP error 501")
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    follower_delivery = SonosDelivery("Wohnzimmer")
    follower_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [SonosDelivery("Küche"), follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
    ):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert "UPnP error 501" in r.json()["error"]
    raw_follower.unjoin.assert_called_once()
    follower_delivery.play.assert_awaited_once()
    assert default_session.state.active_delivery is follower_delivery


def test_device_stop_restarts_nothing_for_a_sonos_that_is_not_on_the_network(
    client, default_session
):
    """Nothing was ungrouped, so the device still playing keeps its stream
    rather than hearing it restart."""
    other = SonosDelivery("Wohnzimmer")
    other.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [SonosDelivery("Küche"), other]
    )

    with patch("delivery.sonos_discovery.discover_zones", return_value=[]):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    other.play.assert_not_awaited()
    assert default_session.state.active_delivery is other


def test_device_stop_tells_the_session_s_clients_about_it(client, default_session):
    """Every other window and phone on the session learns the device is
    gone, not only the one that asked."""
    broadcast = AsyncMock()
    default_session.event_bus.broadcast = broadcast
    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock()):
        client.post("/device-stop?device_type=chromecast&name=TV")

    broadcast.assert_awaited_once()
    assert broadcast.await_args.args[0]["targets"] == []


def test_device_stop_leaves_an_unrelated_standalone_sonos_alone(client, default_session):
    """The device-switching regression: a Sonos playing its own stream is
    its own coordinator, so `is_coordinator and remaining` was true for it
    too — every other active Sonos got unjoined and re-dispatched whenever
    one was stopped, an audible restart on a speaker the user never
    touched. Only speakers actually grouped behind the stopped coordinator
    lose their audio with it, and only those may be restarted."""
    raw_stopped = _fake_soco_device("Küche", is_coordinator=True)
    raw_other = _fake_soco_device("Wohnzimmer", is_coordinator=True)  # own group of one
    stopped_delivery = SonosDelivery("Küche")
    other_delivery = SonosDelivery("Wohnzimmer")
    other_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [stopped_delivery, other_delivery]
    )

    with (
        patch("delivery.sonos_discovery.discover_zones", return_value=[raw_stopped, raw_other]),
        patch("asyncio.sleep", new=AsyncMock()),
    ):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    raw_stopped.stop.assert_called_once()
    raw_other.unjoin.assert_not_called()
    other_delivery.play.assert_not_awaited()
    assert default_session.state.active_delivery is other_delivery


def test_device_stop_resolves_sonos_through_the_delivery_cache(client, default_session):
    """A fresh discovery here is a network-wide SSDP sweep that blocks
    a worker thread for the whole discovery timeout while this handler holds
    play_lock — every /play, /pause and /seek on the session waits it out,
    right in the middle of a device switch. delivery/sonos.py's own cache
    answers the same question with one unicast request."""
    from delivery import sonos as sonos_module

    cached = _fake_soco_device("Küche", is_coordinator=True)
    cached.get_speaker_info.return_value = {"zone_name": "Küche"}
    sonos_module._device_cache["küche"] = cached

    default_session.state.is_streaming = True
    default_session.state.active_delivery = SonosDelivery("Küche")

    with patch("delivery.sonos_discovery.discover_zones") as discover:
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    discover.assert_not_called()
    cached.stop.assert_called_once()


def test_device_stop_drops_the_device_even_when_stopping_it_failed(client, default_session):
    """The claim is released either way (see the handler), so leaving the
    device in active_delivery makes /status report a target this session no
    longer owns — the picker re-ticks its checkbox from that and the two
    disagree about who has the speaker."""
    from core.claims import claims

    remaining_sonos = SonosDelivery("Küche")
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [ChromecastDelivery("TV"), remaining_sonos]
    )

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock(side_effect=RuntimeError("boom"))):
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert r.json()["error"] == "boom"
    assert claims.owner_of("chromecast", "TV") is None
    assert default_session.state.active_delivery is remaining_sonos
    assert default_session.state.is_streaming is True


def test_device_stop_clears_state_when_the_last_device_failed_to_stop(client, default_session):
    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock(side_effect=RuntimeError("boom"))):
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert r.json()["error"] == "boom"
    assert default_session.state.active_delivery is None
    assert default_session.state.is_streaming is False


def test_device_stop_hands_position_resync_over_to_the_remaining_device(client, default_session):
    """The other half of the prod 2026-08-29 13:09 bug: the running resync
    task polls whichever position-capable device came first, and retires
    itself once that one is stopped (see _still_targeted()). Without a
    replacement started here, the device still playing would go without
    position resync for the rest of the track."""
    raw_coordinator = _fake_soco_device("Arbeitszimmer", is_coordinator=True)
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    coordinator_delivery = SonosDelivery("Arbeitszimmer")
    follower_delivery = SonosDelivery("Wohnzimmer")
    follower_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
        patch("routes.devices.resync_position_periodically") as resync,
    ):
        client.post("/device-stop?device_type=sonos&name=Arbeitszimmer")

    resync.assert_called_once()
    assert resync.call_args.args[1] is follower_delivery


def test_device_stop_does_not_start_a_second_resync_for_an_untouched_device(
    client, default_session
):
    """Mirror of the test above — stopping a device the resync task was
    *not* polling leaves that task alive and still valid, so starting
    another one here would only double the device round trips."""
    raw_coordinator = _fake_soco_device("Arbeitszimmer", is_coordinator=True)
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    coordinator_delivery = SonosDelivery("Arbeitszimmer")
    follower_delivery = SonosDelivery("Wohnzimmer")
    coordinator_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
        patch("routes.devices.resync_position_periodically") as resync,
    ):
        client.post("/device-stop?device_type=sonos&name=Wohnzimmer")

    resync.assert_not_called()


def test_device_stop_sonos_survives_a_follower_that_wont_ungroup(client, default_session, caplog):
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    raw_follower.unjoin.side_effect = RuntimeError("network hiccup")
    coordinator_delivery = SonosDelivery("Küche")
    follower_delivery = SonosDelivery("Wohnzimmer")
    follower_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
        caplog.at_level(logging.WARNING, logger="connect.devices"),
    ):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.json()["status"] == "stopped"
    assert "unjoin Wohnzimmer" in caplog.text
    # Still restarts the stream despite the failed ungroup — one follower
    # not leaving cleanly shouldn't abandon the rest of the group.
    follower_delivery.play.assert_awaited_once()


def test_device_stop_sonos_restart_uses_the_radio_url_when_a_radio_station_is_active(
    client, default_session
):
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    coordinator_delivery = SonosDelivery("Küche")
    follower_delivery = SonosDelivery("Wohnzimmer")
    follower_delivery.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.radio_info = {
        "url": "https://radio.example/stream",
        "title": "Jazz FM",
    }
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
    ):
        client.post("/device-stop?device_type=sonos&name=Küche")

    # Told the station's own type (falling back to the extension guess when
    # none was recorded) rather than play()'s audio/mpeg default — see
    # core/stream_format.py's radio_content_type().
    follower_delivery.play.assert_awaited_once_with(
        "https://radio.example/stream", "Jazz FM", "", None, None, "", "audio/mpeg"
    )


def test_device_stop_sonos_restart_failure_is_logged_not_raised(client, default_session, caplog):
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_follower = _fake_soco_device(
        "Wohnzimmer", is_coordinator=False, coordinator=raw_coordinator
    )
    coordinator_delivery = SonosDelivery("Küche")
    follower_delivery = SonosDelivery("Wohnzimmer")
    follower_delivery.play = AsyncMock(side_effect=RuntimeError("device busy"))
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, follower_delivery]
    )

    with (
        patch(
            "delivery.sonos_discovery.discover_zones", return_value=[raw_coordinator, raw_follower]
        ),
        patch("asyncio.sleep", new=AsyncMock()),
        caplog.at_level(logging.ERROR, logger="connect.devices"),
    ):
        r = client.post("/device-stop?device_type=sonos&name=Küche")

    assert r.status_code == 200  # the /device-stop request itself still succeeds
    assert "Restart error" in caplog.text


def test_device_stop_releases_the_claim(client, default_session):
    from core.claims import claims

    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    import asyncio

    asyncio.run(claims.claim("chromecast", "TV", default_session.session_id))
    assert claims.owner_of("chromecast", "TV") == default_session.session_id

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock()):
        client.post("/device-stop?device_type=chromecast&name=TV")

    assert claims.owner_of("chromecast", "TV") is None


def test_device_stop_releases_the_claim_even_when_the_stop_call_fails(client, default_session):
    """Regression test: the device's own stop() call failing (offline,
    network timeout) must not leave it locked to this session forever —
    /discover would otherwise keep reporting device_in_use for a device
    nothing is confirmed to still be playing on."""
    from core.claims import claims

    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")

    import asyncio

    asyncio.run(claims.claim("chromecast", "TV", default_session.session_id))

    with patch.object(ChromecastDelivery, "stop", new=AsyncMock(side_effect=RuntimeError("boom"))):
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert "error" in r.json()
    assert claims.owner_of("chromecast", "TV") is None


class _FakeRelay:
    def __init__(self):
        self.url = "http://example.com/stream.mp3"
        self.stopped = False

    async def stop(self):
        self.stopped = True


def test_device_stop_tears_down_a_radio_relay_when_it_was_the_last_device(client, default_session):
    """A queued track needs no equivalent — its ffmpeg lives inside the
    device's own GET /stream connection and dies with it — but a relay
    outlives every connection to it, so without this it keeps fetching the
    station and holding its ffmpeg open until the session is reaped. That
    is exactly the per-station cost the relay exists to pay only once."""
    relay = _FakeRelay()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = ChromecastDelivery("TV")
    default_session.state.radio_info = {
        "title": "Test",
        "url": relay.url,
        "content_type": "audio/mpeg",
        "relayed": True,
    }
    default_session.radio_relay = relay

    with (
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()),
        patch.object(default_session, "stop_radio_metadata_watch") as watch,
    ):
        r = client.post("/device-stop?device_type=chromecast&name=TV")

    assert r.json()["status"] == "stopped"
    assert relay.stopped is True
    assert default_session.radio_relay is None
    watch.assert_called_once()
    # Cleared rather than left as "relayed" with no relay behind it —
    # nothing can reach it again anyway, since /join refuses a session that
    # is not streaming.
    assert default_session.state.radio_info is None


def test_device_stop_keeps_the_relay_while_another_device_is_still_casting(client, default_session):
    relay = _FakeRelay()
    remaining_sonos = SonosDelivery("Küche")
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [ChromecastDelivery("TV"), remaining_sonos]
    )
    default_session.state.radio_info = {
        "title": "Test",
        "url": relay.url,
        "content_type": "audio/mpeg",
        "relayed": True,
    }
    default_session.radio_relay = relay

    with (
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()),
        patch.object(SonosDelivery, "play", new=AsyncMock()),
    ):
        client.post("/device-stop?device_type=chromecast&name=TV")

    assert relay.stopped is False
    assert default_session.radio_relay is relay


def _radio_on(default_session, deliveries):
    from core.radio_position import RadioPositionTracker

    st = default_session.state
    st.is_streaming = True
    st.radio_info = {"url": "https://radio.example/stream", "title": "Jazz FM"}
    st.active_delivery = DeliveryManager.from_deliveries(deliveries)
    tracker = RadioPositionTracker(
        default_session, deliveries[0], st.clock.play_generation, started_at=123.0
    )
    default_session.radio_position_tracker = tracker
    return tracker


def test_device_stop_hands_radio_tracking_to_a_device_playing_all_along(client, default_session):
    """The remaining device was dispatched with the stopped one, not now:
    its tracker keeps the original dispatch time, or the buffer lag reads
    negative and the visualizer loses its lag correction."""
    tv, bedroom = ChromecastDelivery("TV"), DlnaDelivery("Bedroom")
    _radio_on(default_session, [tv, bedroom])
    with (
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()),
        patch("core.radio_position.RadioPositionTracker.start") as start,
        patch("routes.devices.resync_position_periodically", new=MagicMock()),
    ):
        client.post("/device-stop?device_type=chromecast&name=TV")

    tracker = default_session.radio_position_tracker
    assert tracker.delivery is bedroom
    assert tracker.started_at == 123.0
    start.assert_called_once()


def test_device_stop_drops_radio_tracking_when_no_trackable_device_is_left(client, default_session):
    tv, airplay = ChromecastDelivery("TV"), AirPlayDelivery("Kitchen")
    _radio_on(default_session, [tv, airplay])
    with (
        patch.object(ChromecastDelivery, "stop", new=AsyncMock()),
        patch("routes.devices.resync_position_periodically", new=MagicMock()),
    ):
        client.post("/device-stop?device_type=chromecast&name=TV")

    assert default_session.state.active_delivery is airplay
    assert default_session.radio_position_tracker is None


def test_device_stop_leaves_radio_tracking_alone_for_an_untracked_device(client, default_session):
    tv, bedroom = ChromecastDelivery("TV"), DlnaDelivery("Bedroom")
    tracker = _radio_on(default_session, [tv, bedroom])
    with patch.object(DlnaDelivery, "stop", new=AsyncMock()):
        client.post("/device-stop?device_type=dlna&name=Bedroom")

    assert default_session.radio_position_tracker is tracker


def _stop_coordinator_of(client, default_session, others, zones):
    coordinator_delivery = SonosDelivery("Küche")
    for other in others:
        other.play = AsyncMock()
    default_session.state.is_streaming = True
    default_session.state.active_delivery = DeliveryManager.from_deliveries(
        [coordinator_delivery, *others]
    )
    with (
        patch("delivery.sonos_discovery.discover_zones", return_value=zones),
        patch("asyncio.sleep", new=AsyncMock()),
    ):
        return client.post("/device-stop?device_type=sonos&name=Küche")


def test_device_stop_restarts_a_sonos_whose_group_cannot_be_read(client, default_session):
    """A redundant restart is a stutter; a missed one is a speaker that
    stays quiet - so an unreadable group counts as following."""
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_unclear = _fake_soco_device("Wohnzimmer", is_coordinator=False)
    type(raw_unclear).group = property(lambda self: (_ for _ in ()).throw(OSError("timeout")))
    unclear = SonosDelivery("Wohnzimmer")
    _stop_coordinator_of(client, default_session, [unclear], [raw_coordinator, raw_unclear])
    raw_unclear.unjoin.assert_called_once()
    unclear.play.assert_awaited_once()


def test_device_stop_leaves_a_sonos_without_a_group_alone(client, default_session):
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    raw_alone = _fake_soco_device("Wohnzimmer")
    raw_alone.group = None
    alone = SonosDelivery("Wohnzimmer")
    _stop_coordinator_of(client, default_session, [alone], [raw_coordinator, raw_alone])
    raw_alone.unjoin.assert_not_called()
    alone.play.assert_not_awaited()


def test_device_stop_skips_a_sonos_that_is_gone_and_devices_of_other_kinds(client, default_session):
    raw_coordinator = _fake_soco_device("Küche", is_coordinator=True)
    gone, tv = SonosDelivery("Bad"), ChromecastDelivery("TV")
    r = _stop_coordinator_of(client, default_session, [gone, tv], [raw_coordinator])
    assert r.json()["status"] == "stopped"
    raw_coordinator.stop.assert_called_once()
    gone.play.assert_not_awaited()
    tv.play.assert_not_awaited()


def test_device_stop_keeps_a_paused_group_silent(client, default_session):
    raw_coordinator = _fake_soco_device("Küche")
    raw_follower = _fake_soco_device("Bad", is_coordinator=False, coordinator=raw_coordinator)
    follower = SonosDelivery("Bad")
    default_session.state.clock.pause(30.0)
    # While paused the resync only sleeps, and with sleep patched out it would
    # spin without ever giving the loop back.
    with patch("routes.devices.resync_position_periodically", new=AsyncMock()):
        _stop_coordinator_of(client, default_session, [follower], [raw_coordinator, raw_follower])
    raw_follower.unjoin.assert_called_once()
    follower.play.assert_not_awaited()
    assert default_session.state.active_delivery is follower


def test_device_stop_restarts_the_rest_with_the_songs_details(client, default_session):
    from media import SubsonicClient
    from media.base import Track

    default_session.media = SubsonicClient("http://nav")
    default_session.state.current_track = Track("1", "Song", "Artist", 200, "")
    raw_coordinator = _fake_soco_device("Küche")
    raw_follower = _fake_soco_device("Bad", is_coordinator=False, coordinator=raw_coordinator)
    follower = SonosDelivery("Bad")
    _stop_coordinator_of(client, default_session, [follower], [raw_coordinator, raw_follower])
    _, title, artist, _, duration, *_ = follower.play.await_args.args
    assert (title, artist, duration) == ("Song", "Artist", 200)
