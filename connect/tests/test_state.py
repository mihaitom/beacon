"""Tests for state helpers: compute_position, resolve_target, find_sonos."""

import asyncio
import time

import pytest

from core.session import SessionState, compute_position
from core.state import (
    EventBus,
    audio_capability_limits,
    find_sonos,
    playable_codecs,
    resolve_target,
)
from media import Track

# ── EventBus ──────────────────────────────────────────────────────────────────


async def test_event_bus_broadcast_delivers_to_every_subscriber():
    bus = EventBus()
    q1, q2 = bus.subscribe(), bus.subscribe()

    await bus.broadcast({"hello": "world"})

    assert q1.get_nowait() == {"hello": "world"}
    assert q2.get_nowait() == {"hello": "world"}


async def test_event_bus_broadcast_is_a_noop_with_no_subscribers():
    bus = EventBus()
    await bus.broadcast({"hello": "world"})  # must not raise


async def test_event_bus_broadcast_drops_updates_for_a_slow_consumer():
    """A subscriber that never drains its queue must not block every other
    (or future) broadcast — a slow/dead consumer just misses updates."""
    bus = EventBus()
    q = bus.subscribe()
    for i in range(q.maxsize + 5):
        await bus.broadcast({"i": i})

    assert q.full()
    assert q.qsize() == q.maxsize  # extra broadcasts past maxsize were dropped


def test_event_bus_unsubscribe_removes_the_queue():
    bus = EventBus()
    q = bus.subscribe()
    bus.unsubscribe(q)
    asyncio.run(bus.broadcast({"hello": "world"}))
    assert q.empty()


def test_event_bus_unsubscribe_unknown_queue_is_a_noop():
    bus = EventBus()
    bus.unsubscribe(asyncio.Queue())  # never subscribed — must not raise


# ── compute_position ──────────────────────────────────────────────────────────


def _session() -> SessionState:
    return SessionState("test")


def test_compute_position_no_track():
    assert compute_position(_session()) == 0.0


def test_compute_position_not_streaming():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 180, "")
    session.state.is_streaming = False
    assert compute_position(session) == 0.0


def test_compute_position_no_start_time():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 180, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = 0.0
    assert compute_position(session) == 0.0


def test_compute_position_paused():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 180, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = time.time() - 9999
    session.state.clock.is_paused = True
    session.state.clock.paused_elapsed = 45.0

    assert abs(compute_position(session) - 45.0) < 0.1


def test_compute_position_playing():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 180, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = time.time() - 30
    session.state.clock.is_paused = False

    assert abs(compute_position(session) - 30.0) < 1.0


def test_compute_position_clamps_to_duration():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 60, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = time.time() - 9999
    session.state.clock.is_paused = False

    assert compute_position(session) == 60.0


def test_compute_position_applies_position_offset():
    """A device lagging behind the wall clock yields a negative offset,
    which compute_position subtracts back out."""
    session = _session()
    session.state.current_track = Track("1", "T", "A", 180, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = time.time() - 30
    session.state.clock.is_paused = False
    session.state.clock.position_offset = -4.0

    assert abs(compute_position(session) - 26.0) < 1.0


def test_compute_position_offset_clamps_to_zero():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 180, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = time.time() - 1
    session.state.clock.is_paused = False
    session.state.clock.position_offset = -10.0

    assert compute_position(session) == 0.0


def test_compute_position_offset_clamps_to_duration():
    session = _session()
    session.state.current_track = Track("1", "T", "A", 30, "")
    session.state.is_streaming = True
    session.state.clock.play_start_time = time.time() - 28
    session.state.clock.is_paused = False
    session.state.clock.position_offset = 4.0

    assert compute_position(session) == 30.0


# ── resolve_target ────────────────────────────────────────────────────────────


def test_resolve_target_from_targets_list():
    from delivery import AirPlayDelivery, DeliveryManager, SonosDelivery

    result = resolve_target(
        targets=[
            {"type": "sonos", "name": "Küche"},
            {"type": "airplay", "name": "HomePod"},
        ]
    )
    assert isinstance(result, DeliveryManager)
    assert len(result.deliveries) == 2
    assert isinstance(result.deliveries[0], SonosDelivery)
    assert isinstance(result.deliveries[1], AirPlayDelivery)


def test_resolve_target_single_sonos():
    from delivery import SonosDelivery

    result = resolve_target(target_type="sonos", target_name="Wohnzimmer")
    assert isinstance(result, SonosDelivery)
    assert result.target == "Wohnzimmer"


def test_resolve_target_single_airplay():
    from delivery import AirPlayDelivery

    result = resolve_target(target_type="airplay", target_name="HomePod")
    assert isinstance(result, AirPlayDelivery)
    assert result.target == "HomePod"


def test_resolve_target_single_chromecast():
    from delivery import ChromecastDelivery

    result = resolve_target(target_type="chromecast", target_name="LivingRoom TV")
    assert isinstance(result, ChromecastDelivery)
    assert result.target == "LivingRoom TV"


def test_resolve_target_single_dlna():
    from delivery import DlnaDelivery

    result = resolve_target(target_type="dlna", target_name="Receiver")
    assert isinstance(result, DlnaDelivery)
    assert result.target == "Receiver"


def test_resolve_target_mixed_targets_list():
    from delivery import (
        AirPlayDelivery,
        ChromecastDelivery,
        DeliveryManager,
        DlnaDelivery,
        SonosDelivery,
    )

    result = resolve_target(
        targets=[
            {"type": "sonos", "name": "Küche"},
            {"type": "airplay", "name": "HomePod"},
            {"type": "chromecast", "name": "LivingRoom TV"},
            {"type": "dlna", "name": "Receiver"},
        ]
    )
    assert isinstance(result, DeliveryManager)
    assert len(result.deliveries) == 4
    assert isinstance(result.deliveries[0], SonosDelivery)
    assert isinstance(result.deliveries[1], AirPlayDelivery)
    assert isinstance(result.deliveries[2], ChromecastDelivery)
    assert isinstance(result.deliveries[3], DlnaDelivery)


def test_resolve_target_returns_none_when_no_config():
    result = resolve_target()
    assert result is None


def test_resolve_target_reuses_matching_previous_instance():
    """Regression test: a fresh instance on every /play left AirPlay's
    previous RAOP stream never explicitly stopped, racing the new connection
    for the device's single audio data port (Connection refused on track
    switch — see CHANGELOG). Switching to the same device must reuse the
    same delivery instance so its own play() can stop itself first."""
    from delivery import AirPlayDelivery

    first = resolve_target(target_type="airplay", target_name="HomePod")
    second = resolve_target(target_type="airplay", target_name="HomePod", previous=first)
    assert second is first
    assert isinstance(second, AirPlayDelivery)


def test_resolve_target_does_not_reuse_different_target():
    first = resolve_target(target_type="airplay", target_name="HomePod")
    second = resolve_target(target_type="airplay", target_name="Apple TV", previous=first)
    assert second is not first
    assert second.target == "Apple TV"


def test_resolve_target_does_not_reuse_different_type():
    from delivery import ChromecastDelivery

    first = resolve_target(target_type="airplay", target_name="Living Room")
    second = resolve_target(target_type="chromecast", target_name="Living Room", previous=first)
    assert second is not first
    assert isinstance(second, ChromecastDelivery)


def test_resolve_target_reuses_matching_member_of_previous_manager():
    from delivery import AirPlayDelivery, DeliveryManager

    first = resolve_target(
        targets=[
            {"type": "sonos", "name": "Küche"},
            {"type": "airplay", "name": "HomePod"},
        ]
    )
    assert isinstance(first, DeliveryManager)
    airplay_member = first.deliveries[1]

    second = resolve_target(target_type="airplay", target_name="HomePod", previous=first)
    assert second is airplay_member
    assert isinstance(second, AirPlayDelivery)


# ── find_sonos ────────────────────────────────────────────────────────────────


def test_find_sonos_from_sonos_delivery():
    from delivery import SonosDelivery

    d = SonosDelivery("Küche")
    result = find_sonos(d)
    assert result == [d]


def test_find_sonos_from_manager():
    from delivery import AirPlayDelivery, DeliveryManager, SonosDelivery

    s = SonosDelivery("Küche")
    a = AirPlayDelivery("HomePod")
    manager = DeliveryManager.from_deliveries([s, a])
    result = find_sonos(manager)
    assert result == [s]


def test_find_sonos_returns_empty_for_airplay_only():
    from delivery import AirPlayDelivery

    result = find_sonos(AirPlayDelivery("HomePod"))
    assert result == []


def test_find_sonos_returns_empty_for_chromecast_only():
    from delivery import ChromecastDelivery

    result = find_sonos(ChromecastDelivery("LivingRoom TV"))
    assert result == []


def test_find_sonos_returns_empty_for_dlna_only():
    from delivery import DlnaDelivery

    result = find_sonos(DlnaDelivery("Receiver"))
    assert result == []


def test_find_sonos_picks_sonos_from_mixed_manager():
    from delivery import (
        AirPlayDelivery,
        ChromecastDelivery,
        DeliveryManager,
        SonosDelivery,
    )

    s = SonosDelivery("Küche")
    manager = DeliveryManager.from_deliveries(
        [AirPlayDelivery("HomePod"), s, ChromecastDelivery("TV")]
    )
    assert find_sonos(manager) == [s]


def test_find_sonos_returns_none_from_empty():
    result = find_sonos(None)
    assert result == []


# ── first_radio_position_delivery ───────────────────────────────────────────
# Chromecast/DLNA/Sonos all report a real, live position for radio (see
# core/radio_position.py's module docstring) — AirPlay does not.


def test_first_radio_position_delivery_picks_chromecast():
    from core.state import first_radio_position_delivery
    from delivery import ChromecastDelivery

    d = ChromecastDelivery("Wohnzimmer")
    assert first_radio_position_delivery(d) is d


def test_first_radio_position_delivery_picks_dlna():
    from core.state import first_radio_position_delivery
    from delivery import DlnaDelivery

    d = DlnaDelivery("TV")
    assert first_radio_position_delivery(d) is d


def test_first_radio_position_delivery_picks_sonos():
    """Confirmed live 2026-09-02: delivery/sonos.py's http:// radio
    dispatch already gives Sonos a real position, no ICY marker injection
    needed — see core/radio_position.py's module docstring."""
    from core.state import first_radio_position_delivery
    from delivery import SonosDelivery

    d = SonosDelivery("Küche")
    assert first_radio_position_delivery(d) is d


def test_first_radio_position_delivery_returns_none_for_airplay_only():
    from core.state import first_radio_position_delivery
    from delivery import AirPlayDelivery

    assert first_radio_position_delivery(AirPlayDelivery("HomePod")) is None


def test_first_radio_position_delivery_returns_none_for_empty():
    from core.state import first_radio_position_delivery

    assert first_radio_position_delivery(None) is None


def test_first_radio_position_delivery_picks_first_capable_from_mixed_manager():
    from core.state import first_radio_position_delivery
    from delivery import AirPlayDelivery, ChromecastDelivery, DeliveryManager, SonosDelivery

    s = SonosDelivery("Küche")
    manager = DeliveryManager.from_deliveries(
        [AirPlayDelivery("HomePod"), s, ChromecastDelivery("TV")]
    )
    assert first_radio_position_delivery(manager) is s


# ── first_radio_position_delivery — Sonos skipped when dispatched over
# x-rincon-mp3radio:// ──────────────────────────────────────────────────────
# delivery/sonos.py's own _dispatch_uri() rewrites Beacon's own re-served
# radio URL onto that scheme (added 2026-09-04, see its own docstring) — a
# Sonos dispatched that way reports position 0.00s for the whole run, so
# polling it would leave radio_buffering stuck True forever instead of
# clearing. Chromecast/DLNA are never rewritten this way and stay included
# regardless.

_BEACON_RADIO_URL = "http://10.0.0.5:9181/stream/radio/abc123"
_STATION_URL = "http://stream.example.com/live.mp3"


def test_first_radio_position_delivery_skips_sonos_when_beacon_hosted():
    from core.state import first_radio_position_delivery
    from delivery import SonosDelivery

    d = SonosDelivery("Küche")
    assert first_radio_position_delivery(d, _BEACON_RADIO_URL) is None


def test_first_radio_position_delivery_still_picks_sonos_for_a_stations_own_url():
    """Direct-cast (PlayUrlRequest.cast_directly) keeps plain http:// and
    real position feedback — only Beacon's own endpoint triggers the
    scheme swap this skip exists for."""
    from core.state import first_radio_position_delivery
    from delivery import SonosDelivery

    d = SonosDelivery("Küche")
    assert first_radio_position_delivery(d, _STATION_URL) is d


def test_first_radio_position_delivery_falls_through_to_chromecast_when_sonos_skipped():
    from core.state import first_radio_position_delivery
    from delivery import ChromecastDelivery, DeliveryManager, SonosDelivery

    s = SonosDelivery("Küche")
    c = ChromecastDelivery("TV")
    manager = DeliveryManager.from_deliveries([s, c])
    assert first_radio_position_delivery(manager, _BEACON_RADIO_URL) is c


def test_first_radio_position_delivery_returns_none_for_sonos_only_when_beacon_hosted():
    from core.state import first_radio_position_delivery
    from delivery import DeliveryManager, SonosDelivery

    manager = DeliveryManager.from_deliveries([SonosDelivery("Küche"), SonosDelivery("Bad")])
    assert first_radio_position_delivery(manager, _BEACON_RADIO_URL) is None


# ── supports_radio_position — the same rule, asked by target type ───────────
# What the status reports per target so the frontend can read the answer
# instead of keeping its own copy of the list (stores/connect.ts used to,
# hand-synced, with nothing to catch the two drifting apart).


@pytest.mark.parametrize(
    "target_type,expected",
    [("chromecast", True), ("dlna", True), ("sonos", True), ("airplay", False)],
)
def test_supports_radio_position_matches_the_delivery_it_names(target_type, expected):
    from core.state import supports_radio_position

    assert supports_radio_position(target_type) is expected


def test_supports_radio_position_says_no_to_a_type_that_does_not_exist():
    """A target type from a newer backend, or a typo — anything this cannot
    identify is not something whose position can be watched."""
    from core.state import supports_radio_position

    assert supports_radio_position("bluetooth") is False


def test_supports_radio_position_applies_the_sonos_exception_too():
    """The half the frontend's own copy of this list could never have
    known: it depends on the URL being dispatched, not on the device."""
    from core.state import supports_radio_position

    assert supports_radio_position("sonos", _BEACON_RADIO_URL) is False
    assert supports_radio_position("sonos", _STATION_URL) is True
    # Never rewritten, so never affected by the URL.
    assert supports_radio_position("chromecast", _BEACON_RADIO_URL) is True


@pytest.mark.parametrize("dispatch_url", ["", _BEACON_RADIO_URL, _STATION_URL])
def test_supports_radio_position_agrees_with_first_radio_position_delivery(dispatch_url):
    """The point of the whole exercise: one rule, two ways of asking it.
    This is what would have caught the two lists drifting apart, back when
    the second one lived in the frontend where no test could see it."""
    from core.state import _DELIVERY_TYPES, first_radio_position_delivery, supports_radio_position

    for target_type, cls in _DELIVERY_TYPES.items():
        picked = first_radio_position_delivery(cls("Ein Gerät"), dispatch_url) is not None
        assert supports_radio_position(target_type, dispatch_url) is picked, target_type


# ── audio_capability_limits ─────────────────────────────────────────────────


def test_audio_capability_limits_from_none():
    assert audio_capability_limits(None) == (None, None, None)


def test_audio_capability_limits_single_delivery():
    from delivery import SonosDelivery

    result = audio_capability_limits(SonosDelivery("Küche"))
    assert result == (48000, 24, 2)


def test_audio_capability_limits_delivery_with_no_declared_limit():
    from delivery import AirPlayDelivery

    d = AirPlayDelivery("HomePod")
    d.MAX_SAMPLE_RATE_HZ = None
    d.MAX_BIT_DEPTH = None
    d.MAX_CHANNELS = None
    assert audio_capability_limits(d) == (None, None, None)


def test_audio_capability_limits_manager_picks_the_most_restrictive():
    from delivery import ChromecastDelivery, DeliveryManager, SonosDelivery

    s = SonosDelivery("Küche")  # 48000 Hz / 24 bit
    c = ChromecastDelivery("TV")  # 96000 Hz / 24 bit
    manager = DeliveryManager.from_deliveries([s, c])
    assert audio_capability_limits(manager) == (48000, 24, 2)


def test_audio_capability_limits_manager_ignores_members_with_no_limit():
    from delivery import AirPlayDelivery, ChromecastDelivery, DeliveryManager

    a = AirPlayDelivery("HomePod")
    a.MAX_SAMPLE_RATE_HZ = None
    a.MAX_BIT_DEPTH = None
    a.MAX_CHANNELS = None
    c = ChromecastDelivery("TV")  # 96000 Hz / 24 bit / 2 ch
    manager = DeliveryManager.from_deliveries([a, c])
    assert audio_capability_limits(manager) == (96000, 24, 2)


def test_audio_capability_limits_manager_all_members_without_a_limit():
    from delivery import AirPlayDelivery, DeliveryManager

    a = AirPlayDelivery("HomePod")
    a.MAX_SAMPLE_RATE_HZ = None
    a.MAX_BIT_DEPTH = None
    a.MAX_CHANNELS = None
    manager = DeliveryManager.from_deliveries([a])
    assert audio_capability_limits(manager) == (None, None, None)


# ── playable_codecs ──────────────────────────────────────────────────────────


def test_playable_codecs_from_none():
    """No delivery active means nothing to judge against — the streamer
    then behaves exactly as it did before device codecs existed."""
    assert playable_codecs(None) is None


def test_playable_codecs_single_delivery():
    from delivery import ChromecastDelivery

    assert "opus" in playable_codecs(ChromecastDelivery("TV"))


def test_playable_codecs_manager_takes_the_intersection():
    """One ffmpeg feeds every active target at once, so what one of them
    cannot decode is off the table for all of them."""
    from delivery import ChromecastDelivery, DeliveryManager, SonosDelivery

    manager = DeliveryManager.from_deliveries([SonosDelivery("Küche"), ChromecastDelivery("TV")])
    codecs = playable_codecs(manager)
    assert "aac" in codecs  # both play it
    assert "opus" not in codecs  # only the Chromecast does


def test_playable_codecs_airplay_plays_neither_aac_nor_opus():
    """pyatv decodes with miniaudio, whose repertoire is WAV/FLAC/MP3/
    Vorbis — an AAC stream never played on this target."""
    from delivery import AirPlayDelivery

    codecs = playable_codecs(AirPlayDelivery("HomePod"))
    assert "mp3" in codecs
    assert "aac" not in codecs
    assert "opus" not in codecs


def test_playable_codecs_empty_manager_is_the_same_as_no_delivery():
    from delivery import DeliveryManager

    assert playable_codecs(DeliveryManager.from_deliveries([])) is None


# ── Formats ticked per device ─────────────────────────────────────────────────


def test_ticked_formats_replace_what_the_device_says_it_plays():
    """#115: a DLNA receiver that lists AAC and plays it as silence. What the
    listener ticked wins over the renderer's own list, and MP3 is always in."""
    from delivery import DlnaDelivery

    receiver = DlnaDelivery("Receiver")
    assert "aac" in playable_codecs(receiver)
    ticked = {"dlna:Receiver": ["flac"]}
    assert playable_codecs(receiver, ticked) == frozenset({"flac", "mp3"})


def test_flac_ticked_brings_back_what_the_device_narrowed_itself_to():
    from delivery import DlnaDelivery

    receiver = DlnaDelivery("Receiver")
    receiver.PLAYABLE_CODECS = frozenset({"mp3"})  # what its list said
    assert "flac" in playable_codecs(receiver, {"dlna:Receiver": ["flac", "mp3"]})


def test_a_format_the_device_class_cannot_play_is_not_ticked_in():
    from delivery import AirPlayDelivery

    homepod = AirPlayDelivery("HomePod")
    assert playable_codecs(homepod, {"airplay:HomePod": ["aac", "mp3"]}) == frozenset({"mp3"})


def test_ticked_formats_concern_only_their_own_device():
    from delivery import DlnaDelivery

    assert "aac" in playable_codecs(DlnaDelivery("Other"), {"dlna:Receiver": ["mp3"]})


def test_flac_ticked_vouches_for_the_endless_flac_of_a_mix():
    from core.state import plays_continuous_flac
    from delivery import DlnaDelivery, SonosDelivery

    assert not plays_continuous_flac(DlnaDelivery("Receiver"))
    assert plays_continuous_flac(DlnaDelivery("Receiver"), {"dlna:Receiver": ["flac", "mp3"]})
    # And a list without it takes it away from a class that has it.
    assert not plays_continuous_flac(SonosDelivery("Kitchen"), {"sonos:Kitchen": ["aac", "mp3"]})


def test_the_rest_is_converted_to_the_best_ticked_format():
    from core.state import conversion_target
    from delivery import DeliveryManager, DlnaDelivery

    receiver = DlnaDelivery("Receiver")
    assert conversion_target(receiver, {}) is None
    assert conversion_target(receiver, {"dlna:Receiver": ["flac", "mp3"]}) == ("flac", None)
    assert conversion_target(receiver, {"dlna:Receiver": ["flac", "aac", "mp3"]}) == (
        "flac",
        None,
    )
    assert conversion_target(receiver, {"dlna:Receiver": ["aac", "mp3"]}) == ("aac", 256)
    assert conversion_target(receiver, {"dlna:Receiver": ["vorbis", "mp3"]}) == ("mp3", 320)
    # Two devices sharing one stream: the best both have.
    both = DeliveryManager.from_deliveries([DlnaDelivery("A"), DlnaDelivery("B")])
    assert conversion_target(both, {"dlna:A": ["flac", "mp3"], "dlna:B": ["aac", "mp3"]}) == (
        "mp3",
        320,
    )


def test_a_quality_limit_decides_the_size_of_a_conversion():
    from core.state import conversion_target
    from delivery import DlnaDelivery

    ticked = {"dlna:Receiver": ["flac", "mp3"]}
    assert conversion_target(DlnaDelivery("Receiver"), ticked, "aac", 192) == ("mp3", 192)
