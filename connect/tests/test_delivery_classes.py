"""Tests for SonosDelivery, AirPlayDelivery, ChromecastDelivery and DlnaDelivery."""

import asyncio
import contextlib
import io
import logging
import shutil
import subprocess
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest.mock import ANY, AsyncMock, MagicMock, call, patch

import httpx
import numpy as np
import pytest
from async_upnp_client import exceptions as upnp_exceptions
from pyatv import exceptions as pyatv_exceptions
from pyatv.const import Protocol
from pyatv.protocols.raop.audio_source import open_source
from pychromecast.error import RequestTimeout
from soco.exceptions import SoCoUPnPException

import delivery.chromecast as _chromecast_mod
import delivery.dlna as _dlna_mod
import delivery.sonos as _sonos_mod
from core import media_gate
from core.local_address import get_local_ip
from core.mix_output import encoder_cmd
from core.state import ctx
from core.streamer import resolve_mix_format
from delivery import (
    AirPlayDelivery,
    BaseDelivery,
    ChromecastDelivery,
    DlnaDelivery,
    SonosDelivery,
)
from delivery.airplay import (
    _MAX_ARTWORK_BYTES,
    _RAOP_LATENCY_SECONDS,
    _fetch_artwork,
    _ResponseReader,
)
from delivery.base import PlaybackFailure
from delivery.errors import DeviceNotFoundError, MediaRejectedError

# ── BaseDelivery defaults (pause/resume are no-ops, position/volume unknown) ──


class _MinimalDelivery(BaseDelivery):
    """The smallest possible concrete subclass — just enough to instantiate
    BaseDelivery (an ABC) and exercise its own default implementations,
    which every real delivery below overrides."""

    async def play(self, *args, **kwargs) -> None:
        pass

    async def stop(self) -> None:
        pass


async def test_base_delivery_get_position_defaults_to_none():
    assert await _MinimalDelivery("x").get_position() is None


async def test_base_delivery_get_volume_defaults_to_none():
    assert await _MinimalDelivery("x").get_volume() is None


async def test_base_delivery_current_uri_defaults_to_none():
    """ "Can't say" is the honest default — a protocol with no transport to
    query (AirPlay) must not be mistaken for one reporting "nothing playing".
    See core/session.py's reap_once(), the only caller."""
    assert await _MinimalDelivery("x").current_uri() is None


async def test_base_delivery_pause_and_resume_default_to_noops():
    d = _MinimalDelivery("x")
    await d.pause()  # must not raise
    await d.resume()


# ── SonosDelivery ─────────────────────────────────────────────────────────────


def _mock_sonos_device(is_coordinator=True, transport_state="STOPPED"):
    dev = MagicMock()
    dev.is_coordinator = is_coordinator
    dev.get_current_transport_info.return_value = {"current_transport_state": transport_state}
    return dev


def test_sonos_play_skips_unjoin_when_coordinator():
    dev = _mock_sonos_device(is_coordinator=True)
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream", "Title"))
    dev.unjoin.assert_not_called()
    dev.avTransport.SetAVTransportURI.assert_called_once()
    dev.avTransport.Play.assert_called_once()


def test_sonos_play_unjoins_when_follower():
    dev = _mock_sonos_device(is_coordinator=False)
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream"))
    dev.unjoin.assert_called_once()


def test_sonos_play_stops_active_transport_before_setting_uri():
    dev = _mock_sonos_device(transport_state="PLAYING")
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream"))
    dev.stop.assert_called_once()


def _upnp_error(code: str) -> SoCoUPnPException:
    return SoCoUPnPException(
        message=f"UPnP Error {code} received:  from 10.0.0.1", error_code=code, error_xml="<xml/>"
    )


def test_sonos_play_dispatches_over_a_tv_input_that_refuses_stop():
    """A soundbar on its TV input reports PLAYING but answers Stop with 701
    (measured on a Beam). That aborted every cast while the TV was on."""
    dev = _mock_sonos_device(transport_state="PLAYING")
    dev.stop.side_effect = _upnp_error("701")
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream"))
    dev.avTransport.SetAVTransportURI.assert_called_once()
    dev.avTransport.Play.assert_called_once()


def test_sonos_play_still_fails_on_any_other_stop_error():
    dev = _mock_sonos_device(transport_state="PLAYING")
    dev.stop.side_effect = _upnp_error("501")
    d = SonosDelivery("Küche")
    with (
        patch.object(SonosDelivery, "_get_device", return_value=dev),
        pytest.raises(SoCoUPnPException),
    ):
        asyncio.run(d.play("http://stream"))
    dev.avTransport.SetAVTransportURI.assert_not_called()


def test_sonos_stop_and_pause_on_a_tv_input_are_not_errors():
    dev = MagicMock()
    dev.stop.side_effect = _upnp_error("701")
    dev.pause.side_effect = _upnp_error("701")
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.stop())
        asyncio.run(d.pause())


def test_sonos_play_includes_album_in_metadata():
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream", "Title", "Artist", None, None, "The Album"))
    call_kwargs = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])
    assert "<upnp:album>The Album</upnp:album>" in call_kwargs["CurrentURIMetaData"]


def test_sonos_play_omits_album_when_not_given():
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream", "Title"))
    call_kwargs = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])
    assert "<upnp:album>" not in call_kwargs["CurrentURIMetaData"]


def test_sonos_play_defaults_protocol_info_to_audio_mpeg():
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream", "Title"))
    xml = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])["CurrentURIMetaData"]
    assert 'protocolInfo="http-get:*:audio/mpeg:*"' in xml


def test_sonos_play_uses_passed_content_type_in_protocol_info():
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play("http://stream", "Title", "", None, None, "", "audio/flac"))
    xml = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])["CurrentURIMetaData"]
    assert 'protocolInfo="http-get:*:audio/flac:*"' in xml


# ── What a Sonos is told about a stream (#56) ───────────────────────────────


def test_a_track_goes_out_as_a_broadcast_without_a_duration():
    """A Sonos gets nothing it could seek in or fetch again in parts, and
    announced as a musicTrack it treats the stream as a file."""
    dev = _mock_sonos_device()
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(SonosDelivery("Küche").play("http://stream", "Title", "", None, 464.4))
    xml = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])["CurrentURIMetaData"]

    assert "object.item.audioItem.audioBroadcast" in xml
    assert "duration=" not in xml


@pytest.mark.parametrize(
    ("user_agent", "model"),
    [
        ("Linux UPnP/1.0 Sonos/86.10-81100 (ZPS3)", "S3"),
        ("Linux UPnP/1.0 Sonos/97.2-81220 (ZPS57)", "S57"),
        ("Mozilla/5.0 (CrKey armv7l 1.56.500000)", None),
        (None, None),
    ],
)
def test_a_sonos_names_its_model_in_its_user_agent(user_agent, model):
    assert _sonos_mod.model_in_user_agent(user_agent) == model


# ── SonosDelivery._dispatch_uri() — the x-rincon-mp3radio:// scheme swap ────
# Reported live 2026-09-04: Sonos radio still dropping out only when relayed
# through Beacon, buffer measured at ~1s, even after IcyMuxer (see
# core/icy_metadata.py) added ICY signalling to the audio itself. This is
# the second attempt — telling Sonos via the URI scheme it dispatches
# rather than only via what's interleaved into the stream.


class TestSonosDispatchUri:
    def test_recognizes_beacons_own_radio_endpoint(self):
        assert _sonos_mod.is_beacon_hosted_radio_uri("http://10.0.0.5:9181/stream/radio/abc")

    def test_does_not_recognize_a_stations_own_url(self):
        assert not _sonos_mod.is_beacon_hosted_radio_uri("http://stream.example.com/live.mp3")

    def test_does_not_recognize_a_track_stream_url(self):
        """/stream/<session> (a queued track) is not /stream/radio/<session>
        — the two must not be conflated, or a track cast to Sonos would get
        rewritten onto a scheme meant for a never-ending live source."""
        assert not _sonos_mod.is_beacon_hosted_radio_uri("http://10.0.0.5:9181/stream/abc")

    def test_swaps_scheme_for_beacons_own_endpoint(self):
        assert (
            _sonos_mod._dispatch_uri("http://10.0.0.5:9181/stream/radio/abc")
            == "x-rincon-mp3radio://10.0.0.5:9181/stream/radio/abc"
        )

    def test_leaves_a_stations_own_url_untouched(self):
        url = "http://wdr-1live-live.icecast.wdr.de/wdr/1live/live/mp3/128/stream.mp3"
        assert _sonos_mod._dispatch_uri(url) == url

    def test_leaves_a_track_url_untouched(self):
        url = "http://10.0.0.5:9181/stream/abc"
        assert _sonos_mod._dispatch_uri(url) == url


def test_sonos_play_rewrites_beacons_own_radio_url_to_x_rincon_scheme():
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    beacon_url = "http://10.0.0.5:9181/stream/radio/abc123"
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play(beacon_url, "Title"))
    call_kwargs = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])
    rewritten = "x-rincon-mp3radio://10.0.0.5:9181/stream/radio/abc123"
    assert call_kwargs["CurrentURI"] == rewritten
    assert rewritten in call_kwargs["CurrentURIMetaData"]
    # protocolInfo is unaffected — a Sonos dispatched this way still
    # fetches over plain HTTP under the hood, see _dispatch_uri()'s own
    # docstring for why this is only ever a buffering hint, not a real
    # transport change.
    assert 'protocolInfo="http-get:*:audio/mpeg:*"' in call_kwargs["CurrentURIMetaData"]


def test_sonos_play_leaves_a_stations_own_radio_url_as_plain_http():
    """Direct-cast (PlayUrlRequest.cast_directly) already gets Sonos's
    native radio buffer with no help — confirmed live by the listener's own
    A/B test — so this must not touch a URL that isn't Beacon's own."""
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    station_url = "http://wdr-1live-live.icecast.wdr.de/wdr/1live/live/mp3/128/stream.mp3"
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play(station_url, "Title"))
    call_kwargs = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])
    assert call_kwargs["CurrentURI"] == station_url


def test_sonos_play_leaves_a_queued_tracks_url_as_plain_http():
    dev = _mock_sonos_device()
    d = SonosDelivery("Küche")
    track_url = "http://10.0.0.5:9181/stream/abc123"
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.play(track_url, "Title"))
    call_kwargs = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])
    assert call_kwargs["CurrentURI"] == track_url


def test_sonos_pause_resume_stop_delegate_to_device():
    dev = MagicMock()
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.pause())
        asyncio.run(d.resume())
        asyncio.run(d.stop())
    dev.pause.assert_called_once()
    dev.play.assert_called_once()
    dev.stop.assert_called_once()


def test_sonos_play_logs_unjoin_failure_and_still_proceeds(caplog):
    dev = _mock_sonos_device(is_coordinator=False)
    dev.unjoin.side_effect = RuntimeError("network hiccup")
    d = SonosDelivery("Küche")
    with (
        patch.object(SonosDelivery, "_get_device", return_value=dev),
        caplog.at_level(logging.WARNING, logger="delivery"),
    ):
        asyncio.run(d.play("http://stream"))
    assert "unjoin" in caplog.text
    # A device that couldn't leave its old group is still worth dispatching
    # to — same resilience as DeliveryManager._play_grouped_sonos().
    dev.avTransport.SetAVTransportURI.assert_called_once()


# ── SonosDelivery._get_device ─────────────────────────────────────────────────


def test_sonos_get_device_raises_when_none_found_at_all():
    d = SonosDelivery("Küche")
    with (
        patch("delivery.sonos_discovery.discover_zones", return_value=[]),
        pytest.raises(DeviceNotFoundError, match="No Sonos devices found"),
    ):
        d._get_device()


class _BrokenSonosDevice:
    """A device whose player_name access itself raises — a real device on
    the network mid-error, not just one with an unexpected name."""

    @property
    def player_name(self):
        raise RuntimeError("SOAP fault")


def test_sonos_get_device_skips_a_device_that_errors_reading_its_name():
    good = MagicMock()
    good.player_name = "Küche"
    d = SonosDelivery("Küche")
    with patch(
        "delivery.sonos_discovery.discover_zones", return_value=[_BrokenSonosDevice(), good]
    ):
        assert d._get_device() is good


def test_sonos_get_device_raises_with_available_names_when_target_missing():
    other = MagicMock()
    other.player_name = "Wohnzimmer"
    d = SonosDelivery("Küche")
    with (
        patch("delivery.sonos_discovery.discover_zones", return_value=[other]),
        pytest.raises(DeviceNotFoundError, match="Wohnzimmer"),
    ):
        d._get_device()


# ── SonosDelivery._get_device — der Geraete-Cache ────────────────────────────
# Regression tests: every device interaction used to run a full network-wide
# SSDP search, and the position-resync loop does one every few seconds for as
# long as a cast runs — measured at ~25 multicast searches per minute during
# ordinary playback, over 180/min with a device picker open (beacon-dev
# 2026-08-23). See _get_device()'s docstring.


def _fake_sonos(name: str):
    device = MagicMock()
    device.player_name = name
    device.get_speaker_info.return_value = {"zone_name": name}
    return device


def test_get_device_discovers_only_once_for_repeated_calls():
    kitchen = _fake_sonos("Küche")
    d = SonosDelivery("Küche")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[kitchen]) as discover:
        assert d._get_device() is kitchen
        assert d._get_device() is kitchen
        assert d._get_device() is kitchen

    discover.assert_called_once()
    # The repeat calls confirmed the cached speaker against the speaker
    # itself instead — one unicast request, not a network-wide search.
    assert kitchen.get_speaker_info.call_count == 2


def test_get_device_is_shared_between_delivery_instances():
    """A delivery object is built per dispatch, so a per-instance cache would
    almost never hit."""
    kitchen = _fake_sonos("Küche")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[kitchen]) as discover:
        SonosDelivery("Küche")._get_device()
        SonosDelivery("Küche")._get_device()

    discover.assert_called_once()


def test_get_device_rediscovers_when_the_cached_speaker_stops_answering():
    """It moved, was unplugged, or the address was handed to something else -
    the cache must not outlive the speaker it names."""
    gone = _fake_sonos("Küche")
    fresh = _fake_sonos("Küche")
    d = SonosDelivery("Küche")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[gone]):
        assert d._get_device() is gone

    gone.get_speaker_info.side_effect = OSError("no route to host")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[fresh]) as discover:
        assert d._get_device() is fresh

    discover.assert_called_once()


def test_get_device_rediscovers_when_the_cached_speaker_was_renamed():
    kitchen = _fake_sonos("Küche")
    d = SonosDelivery("Küche")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[kitchen]):
        assert d._get_device() is kitchen

    kitchen.get_speaker_info.return_value = {"zone_name": "Wohnzimmer"}
    replacement = _fake_sonos("Küche")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[replacement]) as discover:
        assert d._get_device() is replacement

    discover.assert_called_once()


def test_get_device_still_raises_when_the_target_is_nowhere():
    with patch("delivery.sonos_discovery.discover_zones", return_value=[_fake_sonos("Bad")]):
        with pytest.raises(DeviceNotFoundError, match="not found"):
            SonosDelivery("Küche")._get_device()


# ── SonosDelivery.get_position / get_volume / set_volume ────────────────────


def test_sonos_get_position_parses_hms():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {"position": "0:02:15"}
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.get_position()) == 135


def test_sonos_get_position_defaults_to_zero_when_key_missing():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {}
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.get_position()) == 0


def test_sonos_get_position_returns_none_on_an_unparseable_value():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {"position": "NOT_IMPLEMENTED"}
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.get_position()) is None


def test_sonos_describe_transport_names_what_could_restart_a_track():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {
        "position": "0:00:03",
        "duration": "0:00:50",
        "uri": "http://10.0.0.1:7071/stream/abc.mp3",
    }
    dev.get_current_transport_info.return_value = {
        "current_transport_state": "PLAYING",
        "current_transport_status": "OK",
    }
    dev.play_mode = "REPEAT_ONE"
    dev.cross_fade = False
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        description = asyncio.run(SonosDelivery("Küche").describe_transport())
    assert "duration=0:00:50" in description
    assert "play_mode=REPEAT_ONE" in description
    assert "state=PLAYING" in description


def test_sonos_current_uri_reads_the_devices_own_track_uri():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {"uri": "http://host:8071/stream/abc"}
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.current_uri()) == "http://host:8071/stream/abc"


@pytest.mark.parametrize(
    ("state", "stopped"),
    [("STOPPED", True), ("PLAYING", False), ("PAUSED_PLAYBACK", False), ("TRANSITIONING", False)],
)
def test_sonos_says_whether_it_has_stopped(state, stopped):
    dev = _mock_sonos_device(transport_state=state)
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(SonosDelivery("Küche").has_stopped()) is stopped


@pytest.mark.parametrize(("state", "stopped"), [("STOPPED", True), ("PLAYING", False)])
async def test_dlna_says_whether_it_has_stopped(state, stopped):
    device = MagicMock(async_update=AsyncMock(), transport_state=state)
    delivery = DlnaDelivery("TV")
    with patch.object(delivery, "_get_device_or_evict", new=AsyncMock(return_value=device)):
        assert await delivery.has_stopped() is stopped


def test_sonos_current_uri_reports_beacons_own_station_as_it_was_dispatched():
    """A relayed station goes out over the speaker's radio scheme
    (_dispatch_uri()) and has to compare with the URL Beacon sent."""
    dev = MagicMock()
    dev.get_current_track_info.return_value = {
        "uri": "x-rincon-mp3radio://10.0.0.5:9181/stream/radio/abc"
    }
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.current_uri()) == "http://10.0.0.5:9181/stream/radio/abc"


def test_sonos_current_uri_leaves_beacons_own_station_alone_when_sent_over_http():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {"uri": "http://10.0.0.5:9181/stream/radio/abc"}
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.current_uri()) == "http://10.0.0.5:9181/stream/radio/abc"


def test_sonos_current_uri_leaves_a_station_from_the_sonos_app_alone():
    dev = MagicMock()
    dev.get_current_track_info.return_value = {
        "uri": "x-rincon-mp3radio://stream.example.com/live.mp3"
    }
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.current_uri()) == "x-rincon-mp3radio://stream.example.com/live.mp3"


def test_sonos_current_uri_is_none_when_the_device_reports_nothing():
    """An empty string is what a stopped Sonos returns — that's "nothing
    playing", not a URI, and must not be compared against ours as one."""
    dev = MagicMock()
    dev.get_current_track_info.return_value = {"uri": ""}
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.current_uri()) is None


def test_sonos_get_volume_reads_device_volume():
    dev = MagicMock()
    dev.volume = 42
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        assert asyncio.run(d.get_volume()) == 42


def test_sonos_set_volume_writes_device_volume_as_int():
    dev = MagicMock()
    d = SonosDelivery("Küche")
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(d.set_volume(37.9))
    assert dev.volume == 37


# ── AirPlayDelivery ───────────────────────────────────────────────────────────


@pytest.mark.skipif(shutil.which("ffmpeg") is None, reason="needs a real ffmpeg")
async def test_airplay_decodes_an_endless_flac_mix():
    """What CONTINUOUS_FLAC_OK stands on for AirPlay: a mix's FLAC, written
    to a pipe and so without a length, through pyatv's URL path - the one a
    mix is dispatched on (duration=None) - comes out as the audio that went in."""
    args = resolve_mix_format(None, AirPlayDelivery.PLAYABLE_CODECS, True).ffmpeg_args
    tone = (0.2 * 32767 * np.sin(2 * np.pi * 440 * np.arange(44100) / 44100)).astype(np.int16)
    pcm = np.repeat(tone, 2).tobytes()  # one second, stereo
    # Ends the stream at the end of the test, which is what lets pyatv's
    # decoder thread finish - left on a stream it cannot parse, it would keep
    # pytest from exiting.
    done = threading.Event()

    class _Endless(BaseHTTPRequestHandler):
        def do_GET(self):
            self.send_response(200)
            self.end_headers()
            enc = subprocess.Popen(encoder_cmd(args), stdin=subprocess.PIPE, stdout=subprocess.PIPE)

            def feed():
                # Closed by the one thread writing it. Left to the garbage
                # collector, the audio still buffered was flushed into the
                # pipe of an encoder already killed, and pytest reported
                # that BrokenPipeError as a warning in about half the runs.
                with contextlib.suppress(OSError):
                    try:
                        while True:
                            enc.stdin.write(pcm)
                    finally:
                        enc.stdin.close()

            threading.Thread(target=feed, daemon=True).start()
            try:
                while not done.is_set() and (chunk := enc.stdout.read(4096)):
                    self.wfile.write(chunk)
            except OSError:
                pass
            finally:
                enc.kill()
                enc.wait()

        def log_message(self, *_):
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), _Endless)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        # A stream miniaudio cannot make sense of hangs rather than failing.
        async with asyncio.timeout(15):
            source = await open_source(f"http://127.0.0.1:{server.server_port}/", 44100, 2, 2)
            decoded = bytearray()
            while len(decoded) < 5 * len(pcm):
                frames = await source.readframes(4096)
                assert frames, "the stream ended"
                decoded += frames
            await source.close()
    finally:
        done.set()
        server.shutdown()
    # Big-endian: pyatv hands out what RAOP sends.
    samples = np.frombuffer(bytes(decoded), dtype=">i2").astype(np.float64)
    assert np.sqrt(np.mean(samples**2)) == pytest.approx(0.2 * 32767 / np.sqrt(2), rel=0.05)


def test_airplay_init_state():
    d = AirPlayDelivery("HomePod")
    assert d.target == "HomePod"
    assert d._stream_task is None
    assert d._atv is None


def test_airplay_stop_is_safe_without_active_stream():
    d = AirPlayDelivery("HomePod")
    asyncio.run(d.stop())
    assert d._atv is None


def test_airplay_stop_closes_atv_when_no_task():
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.close.return_value = []
    d._atv = atv

    asyncio.run(d.stop())

    atv.close.assert_called_once()
    assert d._atv is None


def test_airplay_pause_stops_the_stream():
    """Regression test: BaseDelivery.pause() defaults to a no-op, and
    AirPlayDelivery didn't override it — so /pause (and therefore the
    player bar's Pause and Stop buttons, which route through it — see
    use-connect-controls.ts) had zero effect on an active AirPlay cast,
    the RAOP push just kept playing. RAOP has no native pause primitive
    (pyatv only exposes stop()), so pausing must stop the stream; /resume
    already reconnects via play() with the seek offset applied."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.close.return_value = []
    d._atv = atv

    asyncio.run(d.pause())

    atv.close.assert_called_once()
    assert d._atv is None


def test_airplay_reports_a_position_instead_of_a_fixed_estimate():
    """AirPlay used to declare FIXED_OFFSET = 2.0 and no position at all.
    Both halves matter: a leftover FIXED_OFFSET would short-circuit
    core/cast_position.py's calibration before it ever polls the position this
    class now derives (see
    test_apply_position_offset_measures_airplay_instead_of_estimating)."""
    assert AirPlayDelivery.SUPPORTS_POSITION is True
    assert AirPlayDelivery.FIXED_OFFSET == 0.0


def _atv_with_sent_position(position: float) -> MagicMock:
    """A connected atv whose RAOP stream has sent `position` seconds."""
    atv = MagicMock()
    atv.stream.get.return_value.playback_manager.context.position = position
    return atv


async def test_airplay_position_subtracts_the_protocol_latency():
    """What pyatv counts is what has been *sent*; RAOP plays each packet a
    fixed latency later, so the audible position is that much behind. Getting
    this backwards (or skipping it) is the whole failure mode this exists to
    prevent — lyrics would run _RAOP_LATENCY_SECONDS ahead of the music."""
    d = AirPlayDelivery("HomePod")
    d._atv = _atv_with_sent_position(10.0)

    assert await d.get_position() == pytest.approx(10.0 - _RAOP_LATENCY_SECONDS)


async def test_airplay_position_is_none_before_anything_is_audible():
    """The first _RAOP_LATENCY_SECONDS of a stream have been sent but not
    yet played. None ("no reading yet") rather than 0.0 or a negative: the
    caller keeps polling for a usable reading, where a 0 would read as a
    device sitting at the very start of the track and get calibrated as if
    it were real."""
    d = AirPlayDelivery("HomePod")
    d._atv = _atv_with_sent_position(0.4)

    assert await d.get_position() is None


async def test_airplay_position_is_none_without_a_connection():
    assert await AirPlayDelivery("HomePod").get_position() is None


async def test_airplay_position_falls_back_to_metadata_when_pyatv_internals_move():
    """The float comes from pyatv's RAOP implementation classes rather than
    its documented interface, so a rename there must degrade to the public
    `metadata.playing()` instead of losing the position entirely. That one
    truncates to whole seconds, hence the half second added back — the true
    value is uniformly somewhere in the second that was cut off."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    # No playback_manager any more, exactly as a renamed attribute would look.
    atv.stream.get.return_value = MagicMock(spec=[])
    atv.metadata.playing = AsyncMock(return_value=MagicMock(position=10))
    d._atv = atv

    assert await d.get_position() == pytest.approx(10.5 - _RAOP_LATENCY_SECONDS)


async def test_airplay_position_is_none_when_nothing_is_playing():
    """An idle RAOP session answers with position=None — must stay None
    rather than become a bare 0.5 from the truncation correction."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.get.return_value = MagicMock(spec=[])
    atv.metadata.playing = AsyncMock(return_value=MagicMock(position=None))
    d._atv = atv

    assert await d.get_position() is None


async def test_airplay_position_survives_the_connection_being_torn_down():
    """Every accessor on a closed atv raises, and get_position() is polled
    from a background task that can easily land mid-teardown. Must answer
    "can't say" rather than take that task down with it."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.get.side_effect = RuntimeError("connection closed")
    d._atv = atv

    assert await d.get_position() is None


def test_airplay_play_streams_radio_url_directly():
    """Regression test for the 344a2540 session-management refactor, which
    removed Context.state/Context.media but left airplay.py reading them —
    every AirPlay play() raised AttributeError before ever reaching pyatv
    (see CHANGELOG). Radio (no duration) must hand stream_url straight to
    pyatv.stream.stream_file() — it's already producing bytes live."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
        ):
            await d.play("http://host/radio.mp3", "Title", "Artist")
            await d._stream_task

    asyncio.run(run())
    args, kwargs = atv.stream.stream_file.call_args
    assert args[0] == "http://host/radio.mp3"
    # Metadata travels even for radio, where there is no file to read tags
    # from at all — the station name is all the device would otherwise get.
    assert kwargs["metadata"].title == "Title"
    assert kwargs["metadata"].artist == "Artist"


def test_airplay_names_itself_on_its_own_stream_even_where_pyatv_fetches_it():
    """A speaker joining a cast already playing is handed /stream with no
    duration, which pyatv then fetches itself, sending nothing of ours.
    Named on the URL, so the stream diagnostics still put that connection
    under this speaker instead of under connect's own address."""
    d = AirPlayDelivery("Living Room")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    own = f"http://{get_local_ip()}:9181/stream/session123.mp3"

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
        ):
            await d.play(own, "Connect")
            await d._stream_task

    asyncio.run(run())
    handed_over = atv.stream.stream_file.call_args[0][0]
    assert handed_over == f"{own}?sender=Living+Room"


class _FakeStreamResponse:
    """An open httpx response yielding `chunks`."""

    def __init__(self, chunks: list[bytes]):
        self._chunks = list(chunks)
        self.closed = False

    async def aiter_bytes(self):
        for chunk in self._chunks:
            yield chunk

    def raise_for_status(self):
        return None

    async def aclose(self):
        self.closed = True


def _fake_stream_client(response):
    """An httpx.AsyncClient stand-in whose send() returns `response`."""
    client = MagicMock()
    client.build_request = MagicMock(return_value=MagicMock())
    client.send = AsyncMock(return_value=response)
    client.aclose = AsyncMock()
    return client


def _run_airplay_track(response, atv, on_playback_error=None):
    """play() a queued track through a faked device and response, and wait
    for the background stream task to finish."""
    d = AirPlayDelivery("HomePod")
    d.on_playback_error = on_playback_error
    client = _fake_stream_client(response)

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            patch("delivery.airplay.httpx.AsyncClient", return_value=client),
        ):
            await d.play("http://host/stream/session123", "Title", "Artist", None, 200.0)
            await d._stream_task

    asyncio.run(run())
    return d, client


def test_airplay_streams_a_track_instead_of_buffering_it():
    """A queued track must reach pyatv as something it reads incrementally,
    not as a fully-downloaded buffer. The download used to be deliberate —
    pyatv's URL path times out after 10s waiting for our freshly-spawned
    ffmpeg — but it cost over 100MB of RAM per target on a long mix. See
    _ResponseReader: the reader path pyatv uses for a non-file source has
    no timeout at all, so the buffer bought nothing."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    response = _FakeStreamResponse([b"fake-mp3-bytes"])

    _, client = _run_airplay_track(response, atv)

    # stream=True, i.e. the body is not read up front.
    _, kwargs = client.send.call_args
    assert kwargs["stream"] is True
    handed_over = atv.stream.stream_file.call_args[0][0]
    assert isinstance(handed_over, _ResponseReader)
    assert not isinstance(handed_over, io.BytesIO)


def test_airplay_closes_the_stream_it_opened():
    """The response holds an open connection to our own /stream; leaving it
    dangling keeps ffmpeg producing for a target that stopped listening."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    response = _FakeStreamResponse([b"bytes"])

    _, client = _run_airplay_track(response, atv)

    assert response.closed is True
    client.aclose.assert_awaited()


# ── _ResponseReader ──────────────────────────────────────────────────────────
# What pyatv actually calls (see StreamReaderWrapper in pyatv's
# protocols/raop/audio_source.py). Chunk boundaries from httpx carry no
# meaning, so the reader has to hand out exactly what was asked for.


def _read(reader, *sizes):
    async def run():
        return [await reader.read(n) for n in sizes]

    return asyncio.run(run())


def test_response_reader_reassembles_across_chunk_boundaries():
    reader = _ResponseReader(_FakeStreamResponse([b"abc", b"def", b"ghi"]))

    assert _read(reader, 4, 4) == [b"abcd", b"efgh"]


def test_response_reader_splits_a_chunk_larger_than_asked_for():
    reader = _ResponseReader(_FakeStreamResponse([b"abcdefgh"]))

    assert _read(reader, 3, 3) == [b"abc", b"def"]


def test_response_reader_returns_the_remainder_then_nothing():
    """Empty is how a caller learns the stream ended — it must not appear
    before then, and must appear after."""
    reader = _ResponseReader(_FakeStreamResponse([b"abcde"]))

    assert _read(reader, 10, 10) == [b"abcde", b""]


def test_response_reader_answers_an_unbounded_read_with_a_bounded_chunk():
    """pyatv asks for "everything" in one branch. Answering literally would
    buffer the rest of the track, which is what this class exists to
    avoid — but the answer must still not be empty."""
    reader = _ResponseReader(_FakeStreamResponse([b"x" * 200_000]))

    chunk = _read(reader, -1)[0]

    assert 0 < len(chunk) <= _ResponseReader._UNBOUNDED_READ_SIZE


def test_response_reader_reads_zero_bytes_without_touching_the_stream():
    reader = _ResponseReader(_FakeStreamResponse([b"abc"]))

    assert _read(reader, 0) == [b""]


def test_airplay_a_stream_that_fails_to_close_does_not_mask_the_real_error():
    """The close runs in a finally that may already be unwinding a real
    failure — and on the cancellation path the connection is usually
    half-torn-down, which is exactly when aclose() has something to
    complain about. It must not become the failure."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    response = _FakeStreamResponse([b"bytes"])
    response.aclose = AsyncMock(side_effect=httpx.ReadError("connection already gone"))

    d, client = _run_airplay_track(response, atv)

    # Got past the close and finished the teardown it guards.
    client.aclose.assert_awaited()
    assert d._atv is None


# ── AirPlayDelivery metadata ─────────────────────────────────────────────────
# Told to the device rather than left to be read out of the stream. Two
# things make the stream unable to carry it: ffmpeg's -vn strips the cover
# before anything downstream sees it, and the surviving tags are only
# readable from a fully seekable source, which a live stream isn't.


def _metadata_of(atv):
    return atv.stream.stream_file.call_args[1]["metadata"]


def test_airplay_tells_the_device_what_is_playing():
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    d = AirPlayDelivery("HomePod")
    client = _fake_stream_client(_FakeStreamResponse([b"bytes"]))

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            patch("delivery.airplay.httpx.AsyncClient", return_value=client),
            patch("delivery.airplay._fetch_artwork", new=AsyncMock(return_value=b"jpeg")),
        ):
            await d.play(
                "http://host/stream/s1",
                "Song Title",
                "Some Artist",
                "http://host/cover.jpg",
                200.0,
                "An Album",
            )
            await d._stream_task

    asyncio.run(run())

    md = _metadata_of(atv)
    assert md.title == "Song Title"
    assert md.artist == "Some Artist"
    assert md.album == "An Album"
    assert md.duration == 200.0
    assert md.artwork == b"jpeg"


def test_airplay_sends_no_empty_strings_as_metadata():
    """pyatv passes these straight into the DAAP fields. An empty string is
    a value the device will happily display as blank; None means "not
    known" and leaves the field out."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    d = AirPlayDelivery("HomePod")
    client = _fake_stream_client(_FakeStreamResponse([b"bytes"]))

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            patch("delivery.airplay.httpx.AsyncClient", return_value=client),
            patch("delivery.airplay._fetch_artwork", new=AsyncMock(return_value=None)),
        ):
            await d.play("http://host/stream/s1", "Song Title", "", None, 200.0, "")
            await d._stream_task

    asyncio.run(run())

    md = _metadata_of(atv)
    assert md.artist is None
    assert md.album is None
    assert md.artwork is None


def test_airplay_sets_the_volume_on_the_running_stream():
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.audio.set_volume = AsyncMock()
    d._atv = atv

    asyncio.run(d.set_volume(40))

    atv.audio.set_volume.assert_awaited_once_with(40)


def test_airplay_next_track_starts_at_the_volume_set_before():
    """Every track opens a fresh RAOP connection, which on its own would
    start at whatever pyatv picks - so a level set during one track has to
    reach the next one's connection before its first note."""
    calls = []
    atv = MagicMock()
    atv.audio.set_volume = AsyncMock(side_effect=lambda v: calls.append(("volume", v)))
    atv.stream.stream_file = AsyncMock(side_effect=lambda *a, **k: calls.append(("stream",)))
    atv.close.return_value = []
    d = AirPlayDelivery("HomePod")
    asyncio.run(d.set_volume(25))
    client = _fake_stream_client(_FakeStreamResponse([b"bytes"]))

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            patch("delivery.airplay.httpx.AsyncClient", return_value=client),
        ):
            await d.play("http://host/stream/s1", "Title", "Artist", None, 200.0)
            await d._stream_task

    asyncio.run(run())

    assert calls == [("volume", 25), ("stream",)]


def test_airplay_plays_on_when_the_volume_cannot_be_restored():
    atv = MagicMock()
    atv.audio.set_volume = AsyncMock(side_effect=pyatv_exceptions.ProtocolError("refused"))
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []
    d = AirPlayDelivery("HomePod")
    d._volume = 25.0

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
        ):
            await d.play("http://host/radio.mp3", "Title")
            await d._stream_task

    asyncio.run(run())

    atv.stream.stream_file.assert_awaited_once()


def test_airplay_volume_reads_the_connection_or_what_was_set():
    d = AirPlayDelivery("HomePod")
    assert asyncio.run(d.get_volume()) is None

    asyncio.run(d.set_volume(30))
    assert asyncio.run(d.get_volume()) == 30

    atv = MagicMock()
    atv.audio.volume = 61.7
    d._atv = atv
    assert asyncio.run(d.get_volume()) == 62


# ── _fetch_artwork ───────────────────────────────────────────────────────────


def _artwork(url, response=None, error=None):
    http = MagicMock()
    http.get = AsyncMock(return_value=response) if error is None else AsyncMock(side_effect=error)
    http.__aenter__ = AsyncMock(return_value=http)
    http.__aexit__ = AsyncMock(return_value=False)
    with patch("delivery.airplay.httpx.AsyncClient", return_value=http):
        return asyncio.run(_fetch_artwork(url))


def _jpeg_response(payload: bytes):
    resp = MagicMock()
    resp.content = payload
    resp.raise_for_status = MagicMock()
    return resp


def test_fetch_artwork_returns_the_bytes():
    assert _artwork("http://host/cover.jpg", _jpeg_response(b"jpeg-bytes")) == b"jpeg-bytes"


def test_fetch_artwork_without_a_url_is_not_an_error():
    """A track with no cover art at all is ordinary, not a failure."""
    assert asyncio.run(_fetch_artwork(None)) is None


def test_fetch_artwork_refuses_an_oversized_image():
    """It rides on the same connection as the audio — a mis-sized image
    must not get the chance to crowd out the stream."""
    oversized = b"x" * (_MAX_ARTWORK_BYTES + 1)

    assert _artwork("http://host/huge.jpg", _jpeg_response(oversized)) is None


def test_fetch_artwork_never_stops_the_music():
    """Artwork is decoration. A media server having a bad moment must cost
    the cover, not the track."""
    assert _artwork("http://host/cover.jpg", error=httpx.ConnectError("refused")) is None


def test_fetch_artwork_survives_a_malformed_url():
    """httpx.InvalidURL is not an httpx.HTTPError, so a broken cover URL
    slipped past the catch and took the whole track down with it."""
    assert _artwork("http://host/cover.jpg", error=httpx.InvalidURL("bad url")) is None


# ── AirPlayDelivery failure reporting ────────────────────────────────────────


def _failure_recorder():
    """An on_playback_error callback, and the list it records into."""
    reported: list[PlaybackFailure] = []

    async def on_error(failure: PlaybackFailure) -> None:
        reported.append(failure)

    return on_error, reported


def _fails_after_audio_went_out(error: BaseException):
    """A stream_file() that gets audio out for a moment before failing - long
    enough for the first-frame watch to notice, with its poll set to zero."""

    async def stream_file(*args, **kwargs):
        await asyncio.sleep(0.1)
        raise error

    return stream_file


def test_airplay_reports_a_device_that_died_mid_track():
    """The gap this closes: every other target pulls GET /stream for the
    whole track, so a device going away closes that connection and
    routes/stream.py notices. AirPlay is pushed to — a failed push was the
    only trace, and it went into a log line and nowhere else. See
    docs/investigations/casting/airplay-dies-silently.md."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(
        side_effect=_fails_after_audio_went_out(RuntimeError("not connected to remote"))
    )
    atv.close.return_value = []
    on_error, reported = _failure_recorder()

    with patch("delivery.airplay._FIRST_FRAME_POLL_SECONDS", 0):
        _run_airplay_track(_FakeStreamResponse([b"bytes"]), atv, on_playback_error=on_error)

    assert len(reported) == 1
    assert reported[0].interrupted is True
    assert reported[0].delivery.target == "HomePod"


def test_airplay_reports_a_stream_refused_before_it_started_as_a_failed_start():
    """play() returns once the connection is up, and the device can still
    refuse the stream after that - wanting to be paired, say. That went into
    the log and nowhere else, with the app showing "playing" over silence."""
    atv = MagicMock()
    refusal = pyatv_exceptions.AuthenticationError("not authenticated")
    atv.stream.stream_file = AsyncMock(side_effect=refusal)
    atv.close.return_value = []
    on_error, reported = _failure_recorder()

    _run_airplay_track(_FakeStreamResponse([b"bytes"]), atv, on_playback_error=on_error)

    assert len(reported) == 1
    assert reported[0].interrupted is False
    assert reported[0].error is refusal


def test_airplay_reports_nothing_when_we_stopped_it_ourselves():
    """/pause and /stop cancel the stream task. Reporting that as a failure
    would raise an interruption toast for something the user just did."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(side_effect=asyncio.CancelledError)
    atv.close.return_value = []
    on_error, reported = _failure_recorder()

    _run_airplay_track(_FakeStreamResponse([b"bytes"]), atv, on_playback_error=on_error)

    assert reported == []


def test_airplay_reports_an_unexpected_error_without_offering_to_resume():
    """A bug in this code is not an interruption to offer a Resume button
    for, even mid-track - but it must not leave the app showing "playing"
    over silence either."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(
        side_effect=_fails_after_audio_went_out(ValueError("something else"))
    )
    atv.close.return_value = []
    on_error, reported = _failure_recorder()

    with patch("delivery.airplay._FIRST_FRAME_POLL_SECONDS", 0):
        _run_airplay_track(_FakeStreamResponse([b"bytes"]), atv, on_playback_error=on_error)

    assert len(reported) == 1
    assert reported[0].interrupted is False


def test_airplay_survives_having_no_one_to_report_to():
    """routes/devices.py builds a throwaway instance just to stop a device;
    it has no session behind it. The teardown in _stream()'s finally must
    still run."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(side_effect=RuntimeError("not connected to remote"))
    atv.close.return_value = []
    response = _FakeStreamResponse([b"bytes"])

    _run_airplay_track(response, atv, on_playback_error=None)

    assert response.closed is True


def test_airplay_a_failing_reporter_does_not_break_the_teardown():
    """The callback reaches into session state and broadcasts over SSE —
    both of which can fail. The connection still has to be closed."""
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(side_effect=RuntimeError("not connected to remote"))
    atv.close.return_value = []
    response = _FakeStreamResponse([b"bytes"])

    async def on_error(failure: PlaybackFailure) -> None:
        raise RuntimeError("broadcast failed")

    _run_airplay_track(response, atv, on_playback_error=on_error)

    assert response.closed is True


# ── AirPlayDelivery._find_device ─────────────────────────────────────────────


def _fake_pyatv_device(name: str, address: str = "10.0.0.5") -> MagicMock:
    device = MagicMock()
    device.name = name
    device.address = address
    return device


def test_find_device_uses_cached_address_for_a_fast_unicast_scan():
    ctx.discovered["airplay"] = [{"name": "HomePod", "address": "10.0.0.5"}]
    found = _fake_pyatv_device("HomePod", "10.0.0.5")
    scan_calls = []

    async def fake_scan(loop, timeout, protocol, hosts):
        scan_calls.append(hosts)
        return [found] if hosts == ["10.0.0.5"] else []

    d = AirPlayDelivery("HomePod")
    with (
        patch("delivery.airplay.creds_store.get", return_value=None),
        patch("pyatv.scan", new=fake_scan),
    ):
        result = asyncio.run(d._find_device())

    assert result is found
    assert scan_calls == [["10.0.0.5"]]  # only the fast unicast scan ran


def test_find_device_falls_back_to_a_full_scan_when_the_cached_address_is_stale():
    ctx.discovered["airplay"] = [{"name": "HomePod", "address": "10.0.0.5"}]
    found = _fake_pyatv_device("HomePod", "10.0.0.9")  # moved to a new IP since

    async def fake_scan(loop, timeout, protocol, hosts):
        return [found] if hosts is None else []

    d = AirPlayDelivery("HomePod")
    with (
        patch("delivery.airplay.creds_store.get", return_value=None),
        patch("pyatv.scan", new=fake_scan),
    ):
        result = asyncio.run(d._find_device())

    assert result is found


def test_find_device_scans_fully_when_nothing_cached():
    ctx.discovered["airplay"] = []
    found = _fake_pyatv_device("HomePod")
    scan_calls = []

    async def fake_scan(loop, timeout, protocol, hosts):
        scan_calls.append(hosts)
        return [found]

    d = AirPlayDelivery("HomePod")
    with (
        patch("delivery.airplay.creds_store.get", return_value=None),
        patch("pyatv.scan", new=fake_scan),
    ):
        result = asyncio.run(d._find_device())

    assert result is found
    assert scan_calls == [None]  # no cached address, went straight to a full scan


def test_find_device_raises_when_not_found_in_either_scan():
    ctx.discovered["airplay"] = []
    other = _fake_pyatv_device("Kitchen Speaker")

    async def fake_scan(loop, timeout, protocol, hosts):
        return [other]

    d = AirPlayDelivery("HomePod")
    with (
        patch("delivery.airplay.creds_store.get", return_value=None),
        patch("pyatv.scan", new=fake_scan),
        pytest.raises(DeviceNotFoundError, match="Kitchen Speaker"),
    ):
        asyncio.run(d._find_device())


def test_find_device_applies_stored_credentials_to_both_protocols():
    """A paired AirPlay 2 device needs its RAOP service to carry the same
    HAP credentials the pairing yielded too — otherwise pyatv sets up an
    unencrypted RAOP session and the device refuses the audio port."""
    ctx.discovered["airplay"] = []
    found = _fake_pyatv_device("HomePod")
    protocols_used = []

    async def fake_scan(loop, timeout, protocol, hosts):
        protocols_used.append(protocol)
        return [found]

    d = AirPlayDelivery("HomePod")
    with (
        patch("delivery.airplay.creds_store.get", return_value="stored-hap-creds"),
        patch("pyatv.scan", new=fake_scan),
    ):
        result = asyncio.run(d._find_device())

    assert result is found
    # A full-protocol scan (not RAOP-only) — a paired device's AirPlay (HAP)
    # service needs to actually be exposed to receive the credentials below.
    assert protocols_used == [None]
    found.set_credentials.assert_any_call(Protocol.AirPlay, "stored-hap-creds")
    found.set_credentials.assert_any_call(Protocol.RAOP, "stored-hap-creds")


def test_find_device_uses_raop_only_scan_when_unpaired():
    ctx.discovered["airplay"] = []
    found = _fake_pyatv_device("HomePod")
    protocols_used = []

    async def fake_scan(loop, timeout, protocol, hosts):
        protocols_used.append(protocol)
        return [found]

    d = AirPlayDelivery("HomePod")
    with (
        patch("delivery.airplay.creds_store.get", return_value=None),
        patch("pyatv.scan", new=fake_scan),
    ):
        asyncio.run(d._find_device())

    assert protocols_used == [Protocol.RAOP]
    found.set_credentials.assert_not_called()


# ── AirPlayDelivery.play()'s _stream() task ──────────────────────────────────


def test_airplay_play_with_no_stream_url_logs_and_does_nothing():
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()
    atv.close.return_value = []

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
        ):
            await d.play("", "Title")
            await d._stream_task

    asyncio.run(run())
    atv.stream.stream_file.assert_not_called()


def test_airplay_stream_task_cancellation_is_logged_and_swallowed(caplog):
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(side_effect=asyncio.CancelledError())
    atv.close.return_value = []

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            caplog.at_level(logging.INFO, logger="delivery"),
        ):
            await d.play("http://host/radio.mp3", "Title")
            await d._stream_task  # swallowed inside _stream() — must not raise

    asyncio.run(run())
    assert "Stream cancelled" in caplog.text


def test_airplay_stream_logs_a_device_failure_without_a_traceback(caplog):
    """A device refusing or dropping the stream is not a bug here, and pyatv
    has already logged the cause itself — no traceback of our own wanted."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(side_effect=RuntimeError("not connected to remote"))
    atv.close.return_value = []

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            caplog.at_level(logging.WARNING, logger="delivery"),
        ):
            await d.play("http://host/radio.mp3", "Title")
            await d._stream_task

    asyncio.run(run())
    assert "not connected to remote" in caplog.text
    assert all(record.exc_info is None for record in caplog.records)


def test_airplay_stream_logs_an_unexpected_error(caplog):
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock(side_effect=RuntimeError("decoder crashed"))
    atv.close.return_value = []

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            caplog.at_level(logging.ERROR, logger="delivery"),
        ):
            await d.play("http://host/radio.mp3", "Title")
            await d._stream_task

    asyncio.run(run())
    assert "decoder crashed" in caplog.text


def test_airplay_stream_swallows_cancellation_during_shielded_teardown():
    """finally's own close (shielded so an outer cancellation of _stream()
    itself can't cut it short) can still raise CancelledError on its own —
    e.g. the whole app shutting down mid-close — and must be swallowed the
    same way the rest of _stream() already handles cancellation, not
    propagate out of the finally block."""
    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.stream.stream_file = AsyncMock()

    async def run():
        with (
            patch.object(AirPlayDelivery, "_find_device", new=AsyncMock(return_value=MagicMock())),
            patch("pyatv.connect", new=AsyncMock(return_value=atv)),
            patch.object(
                AirPlayDelivery,
                "_close_atv",
                new=AsyncMock(side_effect=asyncio.CancelledError()),
            ),
        ):
            await d.play("http://host/radio.mp3", "Title")
            await d._stream_task  # must not raise

    asyncio.run(run())


# ── AirPlayDelivery.stop() / _stop_locked() ──────────────────────────────────


def test_airplay_stop_awaits_close_tasks_when_present():
    """_close_atv() must await whatever tasks atv.close() itself returns
    (aiohttp session teardown) rather than firing and forgetting them."""

    async def _noop():
        return None

    d = AirPlayDelivery("HomePod")
    atv = MagicMock()
    atv.close.return_value = [_noop(), _noop()]
    d._atv = atv

    asyncio.run(d.stop())  # must not raise/warn about un-awaited coroutines

    atv.close.assert_called_once()


def test_airplay_stop_cancels_an_active_stream_task():
    d = AirPlayDelivery("HomePod")

    async def _never_ending():
        await asyncio.sleep(1000)

    async def run():
        d._stream_task = asyncio.create_task(_never_ending())
        await asyncio.sleep(0)  # let it actually start before stopping it
        await d.stop()

    asyncio.run(run())
    assert d._stream_task.cancelled()


# ── ChromecastDelivery cache ──────────────────────────────────────────────────


@pytest.fixture(autouse=True)
def _clear_chromecast_cache():
    _chromecast_mod._chromecast_cache.clear()
    yield
    _chromecast_mod._chromecast_cache.clear()


def test_chromecast_cache_returns_connected_device():
    cast = MagicMock()
    cast.socket_client.is_connected = True
    _chromecast_mod._chromecast_cache["tv"] = cast
    assert _chromecast_mod._get_cached_chromecast("TV") is cast


def test_chromecast_cache_evicts_disconnected_device():
    cast = MagicMock()
    cast.socket_client.is_connected = False
    _chromecast_mod._chromecast_cache["tv"] = cast
    assert _chromecast_mod._get_cached_chromecast("TV") is None
    assert "tv" not in _chromecast_mod._chromecast_cache


def test_chromecast_cache_ends_the_connection_it_drops():
    cast = MagicMock()
    cast.socket_client.is_connected = False
    # What pychromecast does when the thread has not ended within the 0 s.
    cast.disconnect.side_effect = TimeoutError("join", 0)
    _chromecast_mod._chromecast_cache["tv"] = cast
    assert _chromecast_mod._get_cached_chromecast("TV") is None
    cast.disconnect.assert_called_once_with(timeout=0)


def test_chromecast_cache_evicts_on_socket_exception():
    cast = MagicMock()
    type(cast.socket_client).is_connected = property(
        lambda self: (_ for _ in ()).throw(RuntimeError("dead"))
    )
    _chromecast_mod._chromecast_cache["tv"] = cast
    assert _chromecast_mod._get_cached_chromecast("TV") is None
    assert "tv" not in _chromecast_mod._chromecast_cache


def test_chromecast_cache_miss_returns_none():
    assert _chromecast_mod._get_cached_chromecast("nope") is None


# ── ChromecastDelivery._get_device ───────────────────────────────────────────


def test_chromecast_get_device_uses_cache_when_available():
    cast = _mock_cast()
    cast.socket_client.is_connected = True
    _chromecast_mod._chromecast_cache["tv"] = cast

    assert ChromecastDelivery("TV")._get_device() is cast


def test_chromecast_get_device_discovers_and_caches_a_new_device():
    cast_info = MagicMock()
    cast_info.friendly_name = "TV"
    browser = MagicMock()
    browser.devices = {"uuid-1": cast_info}
    new_cast = _mock_cast()

    with (
        patch("delivery.chromecast._ensure_cast_browser", return_value=(browser, MagicMock())),
        patch("delivery.chromecast._wait_for_discovery"),
        patch("pychromecast.get_chromecast_from_cast_info", return_value=new_cast),
    ):
        result = ChromecastDelivery("TV")._get_device()

    assert result is new_cast
    new_cast.wait.assert_called_once_with(timeout=10)
    assert _chromecast_mod._chromecast_cache["tv"] is new_cast


def test_chromecast_get_device_raises_with_available_names_when_not_found():
    other = MagicMock()
    other.friendly_name = "Bedroom"
    browser = MagicMock()
    browser.devices = {"uuid-1": other}

    with (
        patch("delivery.chromecast._ensure_cast_browser", return_value=(browser, MagicMock())),
        patch("delivery.chromecast._wait_for_discovery"),
        pytest.raises(DeviceNotFoundError, match="Bedroom"),
    ):
        ChromecastDelivery("TV")._get_device()


def test_chromecast_get_device_disconnects_a_device_that_never_answers():
    """wait() has already started the connection's own thread, which would
    otherwise go on trying to reach an unreachable device indefinitely."""
    info = MagicMock()
    info.friendly_name = "TV"
    browser = MagicMock()
    browser.devices = {"uuid-1": info}
    cast = MagicMock()
    cast.wait.side_effect = RequestTimeout("wait", 10)

    with (
        patch("delivery.chromecast._ensure_cast_browser", return_value=(browser, MagicMock())),
        patch("delivery.chromecast._wait_for_discovery"),
        patch("pychromecast.get_chromecast_from_cast_info", return_value=cast),
        pytest.raises(RequestTimeout),
    ):
        ChromecastDelivery("TV")._get_device()

    cast.disconnect.assert_called_once()
    assert _chromecast_mod._chromecast_cache == {}


def _discovered(cast):
    info = MagicMock()
    info.friendly_name = "TV"
    browser = MagicMock()
    browser.devices = {"uuid-1": info}
    return (
        patch("delivery.chromecast._ensure_cast_browser", return_value=(browser, MagicMock())),
        patch("delivery.chromecast._wait_for_discovery"),
        patch("pychromecast.get_chromecast_from_cast_info", return_value=cast),
    )


def _fresh_cast():
    """A just-connected device: no listeners of Beacon's on it yet."""
    cast = MagicMock()
    cast._beacon_volume_listener = None
    cast._beacon_media_listener = None
    return cast


def test_a_newly_connected_chromecast_pushes_its_volume_and_reports(monkeypatch):
    from core import device_volume

    monkeypatch.setattr(device_volume, "_pushing", set())
    cast = _fresh_cast()
    with contextlib.ExitStack() as stack:
        for p in _discovered(cast):
            stack.enter_context(p)
        ChromecastDelivery("TV")._get_device()
    volume = cast.register_status_listener.call_args.args[0]
    media = cast.media_controller.register_status_listener.call_args.args[0]
    assert isinstance(volume, _chromecast_mod._VolumeListener)
    assert isinstance(media, _chromecast_mod._MediaReportListener)
    assert device_volume.pushes_volume("chromecast", "TV")


def test_a_chromecast_refusing_listeners_still_plays_and_stays_on_the_poll(monkeypatch):
    from core import device_volume

    monkeypatch.setattr(device_volume, "_pushing", set())
    cast = _fresh_cast()
    cast.register_status_listener.side_effect = RuntimeError("not supported")
    cast.media_controller.register_status_listener.side_effect = RuntimeError("not supported")
    with contextlib.ExitStack() as stack:
        for p in _discovered(cast):
            stack.enter_context(p)
        assert ChromecastDelivery("TV")._get_device() is cast
    assert not device_volume.pushes_volume("chromecast", "TV")


_real_ensure_cast_browser = _chromecast_mod._ensure_cast_browser
_real_wait_for_discovery = _chromecast_mod._wait_for_discovery


def test_one_cast_browser_is_started_and_shared(monkeypatch):
    import pychromecast
    import zeroconf

    started = []
    browser = MagicMock()
    browser.start_discovery.side_effect = lambda: started.append(1)
    monkeypatch.setattr(pychromecast.discovery, "CastBrowser", lambda *a: browser)
    monkeypatch.setattr(zeroconf, "Zeroconf", MagicMock)
    monkeypatch.setattr(_chromecast_mod, "_cast_browser", None)
    monkeypatch.setattr(_chromecast_mod, "_zconf", None)
    first = _real_ensure_cast_browser()
    second = _real_ensure_cast_browser()
    assert first[0] is browser and second[0] is browser
    assert started == [1]


@pytest.mark.parametrize(("since_start", "slept"), [(0.5, 2.5), (5.0, None)])
def test_discovery_waits_only_until_the_browser_has_had_its_time(monkeypatch, since_start, slept):
    sleeps = []
    monkeypatch.setattr(_chromecast_mod.time, "time", lambda: 1000.0)
    monkeypatch.setattr(_chromecast_mod.time, "sleep", sleeps.append)
    monkeypatch.setattr(_chromecast_mod, "_browser_started_at", 1000.0 - since_start)
    _real_wait_for_discovery(min_seconds=3.0)
    assert sleeps == ([] if slept is None else [pytest.approx(slept)])


@pytest.mark.parametrize(
    ("state", "expected"),
    [("PLAYING", "http://beacon/stream"), ("PAUSED", "http://beacon/stream"), ("IDLE", None)],
)
async def test_chromecast_current_uri_is_what_it_plays(state, expected):
    cast = MagicMock()
    cast.media_controller.status.player_state = state
    cast.media_controller.status.content_id = "http://beacon/stream"
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        assert await ChromecastDelivery("TV").current_uri() == expected


# ── ChromecastDelivery playback ───────────────────────────────────────────────


def _mock_cast(load_answer: dict | None = None):
    """A cast whose device answers LOAD at once - by taking the media, unless
    `load_answer` says otherwise."""
    cast = MagicMock()
    cast.media_controller = MagicMock()

    def play_media(*args, callback_function, **kwargs):
        callback_function(True, load_answer or {"type": "MEDIA_STATUS"})

    cast.media_controller.play_media.side_effect = play_media
    return cast


def _cast_answering_later():
    """A cast whose device does not answer LOAD before play() stops waiting,
    and the callbacks it was handed, to answer through afterwards."""
    cast = MagicMock()
    answers: list = []
    cast.media_controller.play_media.side_effect = lambda *args, callback_function, **kw: (
        answers.append(callback_function)
    )
    return cast, answers


def test_chromecast_play_calls_media_controller():
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title"))
    cast.media_controller.play_media.assert_called_once_with(
        "http://stream",
        "audio/mpeg",
        title="Title",
        thumb=None,
        metadata={"metadataType": 3, "title": "Title", "artist": ""},
        callback_function=ANY,
    )


def test_chromecast_play_fails_when_the_device_refuses_the_stream():
    """play() used to wait for a media session and carry on when none came,
    so a refused LOAD read as success: the app showed "playing" and the
    device never asked for the stream."""
    cast = _mock_cast({"type": "LOAD_FAILED", "detailedErrorCode": 104})
    d = ChromecastDelivery("TV")
    with (
        patch.object(ChromecastDelivery, "_get_device", return_value=cast),
        pytest.raises(MediaRejectedError, match="LOAD_FAILED"),
    ):
        asyncio.run(d.play("http://stream", "Title"))


def test_chromecast_play_waits_for_a_refusal_that_takes_a_moment():
    """The answer comes over the network, so play() has to wait for it."""
    cast = MagicMock()

    def refuse_shortly(*args, callback_function, **kwargs):
        threading.Timer(0.05, callback_function, (True, {"type": "LOAD_FAILED"})).start()

    cast.media_controller.play_media.side_effect = refuse_shortly
    with (
        patch.object(ChromecastDelivery, "_get_device", return_value=cast),
        pytest.raises(MediaRejectedError, match="LOAD_FAILED"),
    ):
        asyncio.run(ChromecastDelivery("TV").play("http://stream", "Title"))


def test_chromecast_play_fails_when_the_connection_goes_before_the_answer():
    cast = MagicMock()
    cast.media_controller.play_media.side_effect = lambda *args, callback_function, **kw: (
        callback_function(False, None)
    )
    d = ChromecastDelivery("TV")
    with (
        patch.object(ChromecastDelivery, "_get_device", return_value=cast),
        pytest.raises(ConnectionError),
    ):
        asyncio.run(d.play("http://stream", "Title"))


def test_chromecast_play_carries_on_when_the_device_is_slow_to_answer():
    """A live station can take about ten seconds to start on a Chromecast.
    No answer yet is not a failure."""
    cast, _ = _cast_answering_later()
    d = ChromecastDelivery("TV")
    with (
        patch.object(ChromecastDelivery, "_get_device", return_value=cast),
        patch("delivery.chromecast._LOAD_ANSWER_SECONDS", 0.01),
    ):
        asyncio.run(d.play("http://stream", "Title"))  # must not raise


def _refuse_late(d: ChromecastDelivery, cast, answers: list, plays: int, refused: int) -> list:
    """play() `plays` times against a device that answers none of them in
    time, then have it refuse LOAD number `refused`. Returns what got
    reported."""
    reported: list[PlaybackFailure] = []

    async def on_error(failure: PlaybackFailure) -> None:
        reported.append(failure)

    d.on_playback_error = on_error

    async def run():
        with (
            patch.object(ChromecastDelivery, "_get_device", return_value=cast),
            patch("delivery.chromecast._LOAD_ANSWER_SECONDS", 0.01),
        ):
            for _ in range(plays):
                await d.play("http://stream", "Title")
        await asyncio.to_thread(answers[refused], True, {"type": "LOAD_FAILED"})
        await asyncio.sleep(0.05)

    asyncio.run(run())
    return reported


def test_chromecast_reports_a_refusal_that_arrives_after_play_returned():
    cast, answers = _cast_answering_later()
    d = ChromecastDelivery("TV")

    reported = _refuse_late(d, cast, answers, plays=1, refused=0)

    assert len(reported) == 1
    assert reported[0].interrupted is False
    assert isinstance(reported[0].error, MediaRejectedError)


def test_chromecast_ignores_a_late_refusal_for_a_load_since_replaced():
    """The track that was refused is no longer what is playing, so its
    refusal must not stop the one that replaced it."""
    cast, answers = _cast_answering_later()
    d = ChromecastDelivery("TV")

    assert _refuse_late(d, cast, answers, plays=2, refused=0) == []


def test_chromecast_play_switches_to_default_media_receiver_before_loading():
    """Regression test: some receivers (e.g. Google TV's own home-screen
    "Media Player") stay running and silently swallow LOAD instead of
    playing, because they also declare support for the media namespace so
    pychromecast never switches away from them on its own. play() must
    force the switch itself before calling play_media()."""
    import pychromecast

    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title"))

    cast.start_app.assert_called_once_with(pychromecast.APP_MEDIA_RECEIVER)
    call_names = [c[0] for c in cast.mock_calls]
    assert call_names.index("start_app") < call_names.index("media_controller.play_media")


def test_chromecast_play_uses_passed_content_type():
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title", "", None, None, "", "audio/aac"))
    cast.media_controller.play_media.assert_called_once_with(
        "http://stream",
        "audio/aac",
        title="Title",
        thumb=None,
        metadata={"metadataType": 3, "title": "Title", "artist": ""},
        callback_function=ANY,
    )


# ── ChromecastDelivery.get_position ───────────────────────────────────────────
# A Chromecast's position comes out of the status it last *pushed*, not out
# of a request — see get_position()'s own comment, and the 2026-09-07 case it
# records: 48s of "nothing usable" from a device that had been playing the
# whole time.


def test_chromecast_position_comes_from_the_pushed_status_while_it_is_playing():
    cast = _mock_cast()
    cast.media_controller.status.player_state = "PLAYING"
    cast.media_controller.status.adjusted_current_time = 42.5
    d = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        assert asyncio.run(d.get_position()) == 42.5

    # Nothing to ask about: the cached status answered.
    cast.media_controller.update_status.assert_not_called()


def test_chromecast_asks_for_a_fresh_status_when_the_cached_one_says_nothing():
    """The pushed status can be stale rather than true — a Chromecast object
    is reused across dispatches, so this can be the previous session's. The
    device is asked, and the answer it pushes back is read by the next
    poll."""
    cast = _mock_cast()
    cast.media_controller.status.player_state = "BUFFERING"
    d = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        assert asyncio.run(d.get_position()) is None

    cast.media_controller.update_status.assert_called_once()


def test_chromecast_does_not_ask_twice_within_the_refresh_window():
    """core/radio_position.py polls every 0.5s while waiting for a device to
    start, and a device that really is buffering would otherwise be asked on
    every one of them for as long as that lasts."""
    cast = _mock_cast()
    cast.media_controller.status.player_state = "BUFFERING"
    d = ChromecastDelivery("TV")

    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        for _ in range(4):
            asyncio.run(d.get_position())

    cast.media_controller.update_status.assert_called_once()

    # And again once the window has passed.
    with (
        patch.object(ChromecastDelivery, "_get_device", return_value=cast),
        patch(
            "delivery.chromecast.time.monotonic",
            return_value=time.monotonic() + _chromecast_mod._STATUS_REFRESH_SECONDS + 1,
        ),
    ):
        asyncio.run(d.get_position())

    assert cast.media_controller.update_status.call_count == 2


def test_chromecast_pause_resume_stop_delegate_to_controller():
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.pause())
        asyncio.run(d.resume())
        asyncio.run(d.stop())
    cast.media_controller.pause.assert_called_once()
    cast.media_controller.play.assert_called_once()
    cast.media_controller.stop.assert_called_once()


def test_chromecast_pause_and_stop_with_nothing_loaded_are_not_errors():
    """pychromecast raises RequestFailed for either without a media session,
    seen live as a stop failing on a TV that had nothing of ours loaded."""
    cast = _mock_cast()
    cast.media_controller.status.media_session_id = None
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.pause())
        asyncio.run(d.stop())
    cast.media_controller.pause.assert_not_called()
    cast.media_controller.stop.assert_not_called()


def test_chromecast_play_includes_album_art_and_album_in_metadata():
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title", "Artist", "http://art.jpg", None, "The Album"))
    call_kwargs = cast.media_controller.play_media.call_args.kwargs
    assert call_kwargs["thumb"] == "http://art.jpg"
    assert call_kwargs["metadata"]["images"] == [{"url": "http://art.jpg"}]
    assert call_kwargs["metadata"]["albumName"] == "The Album"


def test_chromecast_play_announces_the_track_length():
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title", "", None, 215.4))
    call_kwargs = cast.media_controller.play_media.call_args.kwargs
    assert call_kwargs["media_info"] == {"duration": 215.4}


def test_chromecast_play_announces_no_length_for_a_stream_without_one():
    """Radio and a transitions mix go on: a length would tell the device
    where to stop."""
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title"))
    assert "media_info" not in cast.media_controller.play_media.call_args.kwargs


def test_chromecast_play_omits_album_art_and_album_when_not_given():
    cast = _mock_cast()
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(d.play("http://stream", "Title"))
    metadata = cast.media_controller.play_media.call_args.kwargs["metadata"]
    assert "images" not in metadata
    assert "albumName" not in metadata


def test_chromecast_get_position_while_playing():
    cast = _mock_cast()
    cast.media_controller.status.player_state = "PLAYING"
    cast.media_controller.status.adjusted_current_time = 42.5
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        assert asyncio.run(d.get_position()) == 42.5


def test_chromecast_get_position_returns_none_when_idle():
    cast = _mock_cast()
    cast.media_controller.status.player_state = "IDLE"
    d = ChromecastDelivery("TV")
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        assert asyncio.run(d.get_position()) is None


# ── DlnaDelivery ──────────────────────────────────────────────────────────────


@pytest.fixture(autouse=True)
def _clear_dlna_caches():
    _dlna_mod._device_cache.clear()
    _dlna_mod._location_cache.clear()
    yield
    _dlna_mod._device_cache.clear()
    _dlna_mod._location_cache.clear()


def _mock_dmr_device(media_position=None, volume_level=None):
    device = MagicMock()
    device.async_set_transport_uri = AsyncMock()
    device.async_wait_for_can_play = AsyncMock()
    device.async_play = AsyncMock()
    device.async_pause = AsyncMock()
    device.async_stop = AsyncMock()
    device.async_update = AsyncMock()
    device.async_set_volume_level = AsyncMock()
    device.media_position = media_position
    device.volume_level = volume_level
    device.profile_device.device_url = "http://10.0.0.9:49152/description.xml"
    device.has_pause = device.can_pause = True
    device.has_stop = device.can_stop = True
    # The AVTransport Play action, reached by service id (see _send_play()).
    device.play_action = MagicMock()
    device.play_action.async_call = AsyncMock()
    service = MagicMock()
    service.has_action.return_value = True
    service.action.return_value = device.play_action
    device.profile_device.service_id.return_value = service
    return device


def test_dlna_play_sets_transport_uri_then_plays():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title", "Artist"))
    call_args = device.async_set_transport_uri.call_args.args
    assert call_args[0] == "http://stream"
    assert call_args[1] == "Title"
    assert "<upnp:artist>Artist</upnp:artist>" in call_args[2]
    device.play_action.async_call.assert_awaited_once_with(InstanceID=0, Speed="1")


def test_dlna_play_waits_for_the_renderer_to_allow_play_and_then_sends_it():
    """async_play() goes by the allowed actions from the last poll, and a
    renderer that was playing typically lists Pause and Stop but not Play -
    so a track change could send the new URI and never the Play, while
    play() reported success."""
    device = _mock_dmr_device()
    order: list[str] = []
    device.async_set_transport_uri.side_effect = lambda *args: order.append("uri")
    device.async_wait_for_can_play.side_effect = lambda *args, **kwargs: order.append("wait")
    device.play_action.async_call.side_effect = lambda **kwargs: order.append("play")
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title"))
    assert order == ["uri", "wait", "play"]
    device.async_play.assert_not_called()


def test_dlna_play_raises_when_the_renderer_refuses_to_play():
    device = _mock_dmr_device()
    device.play_action.async_call.side_effect = upnp_exceptions.UpnpActionError(
        error_code=701, error_desc="Transition not available"
    )
    d = DlnaDelivery("Receiver")
    with (
        patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)),
        pytest.raises(upnp_exceptions.UpnpActionError),
    ):
        asyncio.run(d.play("http://stream", "Title"))


def test_dlna_play_raises_for_a_renderer_without_a_play_action():
    device = _mock_dmr_device()
    device.profile_device.service_id.return_value.has_action.return_value = False
    d = DlnaDelivery("Receiver")
    with (
        patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)),
        pytest.raises(MediaRejectedError),
    ):
        asyncio.run(d.play("http://stream", "Title"))


def test_dlna_play_defaults_protocol_info_to_audio_mpeg():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title"))
    xml = device.async_set_transport_uri.call_args.args[2]
    assert 'protocolInfo="http-get:*:audio/mpeg:*"' in xml


def test_dlna_play_uses_passed_content_type_in_protocol_info():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title", "", None, None, "", "audio/flac"))
    xml = device.async_set_transport_uri.call_args.args[2]
    assert 'protocolInfo="http-get:*:audio/flac:*"' in xml


def test_dlna_play_without_artist_sends_no_artist_or_album_art():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title"))
    xml = device.async_set_transport_uri.call_args.args[2]
    assert "<upnp:artist>" not in xml
    assert "<dc:creator>" not in xml
    assert "<upnp:albumArtURI>" not in xml
    assert "<upnp:album>" not in xml


def test_dlna_play_includes_album_in_metadata():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title", "Artist", None, None, "The Album"))
    xml = device.async_set_transport_uri.call_args.args[2]
    assert "<upnp:album>The Album</upnp:album>" in xml


def test_dlna_play_includes_album_art_url_and_duration_in_metadata():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.play("http://stream", "Title", "Artist", "http://nav/cover.jpg", 185.0))
    xml = device.async_set_transport_uri.call_args.args[2]
    assert "<upnp:albumArtURI>http://nav/cover.jpg</upnp:albumArtURI>" in xml
    assert 'duration="0:03:05"' in xml


# ── covers of a server behind a login page ──────────────────────────────────


@pytest.fixture
def gated_cover():
    """A cover only connect itself could load (core/media_gate.py)."""
    access = {"kind": "basic", "username": "a", "password": "b"}
    return media_gate.address_for("https://music.example", access) + "/cover"


def _is_for_speakers(text: str) -> bool:
    return "/media-cover/" in text and "media-gate" not in text


def test_sonos_gets_a_cover_address_it_can_load(gated_cover):
    dev = _mock_sonos_device()
    with patch.object(SonosDelivery, "_get_device", return_value=dev):
        asyncio.run(SonosDelivery("Küche").play("http://stream", "T", "A", gated_cover))
    sent = dict(dev.avTransport.SetAVTransportURI.call_args.args[0])
    assert _is_for_speakers(sent["CurrentURIMetaData"])


def test_chromecast_gets_a_cover_address_it_can_load(gated_cover):
    cast = _mock_cast()
    with patch.object(ChromecastDelivery, "_get_device", return_value=cast):
        asyncio.run(ChromecastDelivery("TV").play("http://stream", "T", "A", gated_cover))
    assert _is_for_speakers(str(cast.media_controller.play_media.call_args))


def test_dlna_gets_a_cover_address_it_can_load(gated_cover):
    device = _mock_dmr_device()
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(DlnaDelivery("Receiver").play("http://stream", "T", "A", gated_cover))
    assert _is_for_speakers(device.async_set_transport_uri.call_args.args[2])


# ── _build_metadata / _format_didl_duration ────────────────────────────────────


def test_build_metadata_includes_title_artist_creator_and_forces_music_track():
    xml = _dlna_mod._build_metadata("http://stream", "My Title", "My Artist")
    assert "<dc:title>My Title</dc:title>" in xml
    assert "<upnp:class>object.item.audioItem.musicTrack</upnp:class>" in xml
    assert "<upnp:artist>My Artist</upnp:artist>" in xml
    # Both set — upnp:artist is DLNA-preferred, but some renderers only read
    # the older dc:creator (this was reported as "{Artist} | null" showing on
    # a real renderer before dc:creator was added).
    assert "<dc:creator>My Artist</dc:creator>" in xml


def test_build_metadata_defaults_protocol_info_to_audio_mpeg():
    xml = _dlna_mod._build_metadata("http://stream", "Title")
    assert 'protocolInfo="http-get:*:audio/mpeg:*"' in xml


def test_build_metadata_uses_passed_content_type():
    xml = _dlna_mod._build_metadata("http://stream", "Title", content_type="audio/ogg")
    assert 'protocolInfo="http-get:*:audio/ogg:*"' in xml


def test_build_metadata_omits_optional_fields_when_not_given():
    xml = _dlna_mod._build_metadata("http://stream", "Title")
    assert "<upnp:artist>" not in xml
    assert "<dc:creator>" not in xml
    assert "<upnp:albumArtURI>" not in xml
    assert "duration=" not in xml


def test_format_didl_duration_rounds_and_zero_pads():
    assert _dlna_mod._format_didl_duration(0) == "0:00:00"
    assert _dlna_mod._format_didl_duration(65) == "0:01:05"
    assert _dlna_mod._format_didl_duration(3725) == "1:02:05"
    assert _dlna_mod._format_didl_duration(3725.6) == "1:02:06"


def test_dlna_music_track_didl_class_declares_album_art_uri():
    """Regression guard for one of two upstream didl_lite gaps this module
    patches around: MusicTrack (unlike MusicAlbum) doesn't declare
    upnp:albumArtURI by default, so DidlObject.to_xml() silently drops it —
    meaning any album_art_url we pass never reaches the device at all, not
    even as a dropped/invalid value. See dlna.py's module-level patch."""
    from didl_lite.didl_lite import MusicTrack

    assert any(p[1] == "albumArtURI" for p in MusicTrack.didl_properties_defs)


def test_resource_to_xml_serializes_duration():
    """Regression guard for the second upstream didl_lite gap: Resource.to_xml()
    only ever wrote protocolInfo, silently dropping duration/size/bitrate/etc.
    even though they're accepted (and round-tripped by from_xml()). This is
    what caused tracks to show with no playback duration on the device."""
    from didl_lite.didl_lite import Resource

    resource = Resource(
        uri="http://stream", protocol_info="http-get:*:audio/mpeg:*", duration="0:03:05"
    )
    el = resource.to_xml()
    assert el.attrib["duration"] == "0:03:05"
    assert el.attrib["protocolInfo"] == "http-get:*:audio/mpeg:*"


def test_dlna_pause_resume_stop_delegate_to_device():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.pause())
        asyncio.run(d.resume())
        asyncio.run(d.stop())
    device.async_pause.assert_called_once()
    device.play_action.async_call.assert_awaited_once_with(InstanceID=0, Speed="1")
    device.async_stop.assert_called_once()


def test_dlna_resume_sends_play_whatever_the_cached_actions_say():
    """pause() refreshes the allowed actions while the renderer is still
    playing, and a playing renderer lists Pause and Stop, not Play. Judged
    on that, async_play() sent nothing and the renderer stayed paused while
    resume() reported success."""
    device = _mock_dmr_device()
    device.can_play = False
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.resume())
    device.play_action.async_call.assert_awaited_once_with(InstanceID=0, Speed="1")
    device.async_play.assert_not_called()


def test_dlna_pause_and_stop_are_sent_while_a_just_started_renderer_lists_neither():
    """A LinkPlay renderer that has just started a track allows neither
    Pause nor Stop for a while, though it plays and accepts both. Taken at
    its word, a pause sent nothing and the speaker played on while Beacon
    showed it paused (#94)."""
    device = _mock_dmr_device()
    device.transport_state = "TRANSITIONING"
    device.can_pause = device.can_stop = False
    service = device.profile_device.service_id.return_value
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.pause())
        asyncio.run(d.stop())
    assert [c.args[0] for c in service.action.call_args_list] == ["Pause", "Stop"]
    device.play_action.async_call.assert_has_awaits([call(InstanceID=0), call(InstanceID=0)])
    device.async_update.assert_awaited_with(do_ping=False)


@pytest.mark.parametrize(
    ("state", "paused", "stopped"),
    [
        ("STOPPED", False, False),
        ("NO_MEDIA_PRESENT", False, False),
        ("PAUSED_PLAYBACK", False, True),
    ],
)
def test_dlna_pause_and_stop_with_nothing_to_act_on_are_not_errors(state, paused, stopped):
    device = _mock_dmr_device()
    device.transport_state = state
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.pause())
        asyncio.run(d.stop())
    assert device.async_pause.called is paused
    assert device.async_stop.called is stopped


def test_dlna_pause_on_a_renderer_without_a_pause_action_still_fails():
    """Not the same as nothing to pause: this renderer cannot pause at all,
    and saying nothing would leave it playing with the app showing paused."""
    device = _mock_dmr_device()
    device.has_pause = device.can_pause = False
    device.profile_device.service_id.return_value.has_action.side_effect = lambda name: (
        name != "Pause"
    )
    device.async_pause.side_effect = upnp_exceptions.UpnpError("Missing action AVT/Pause")
    d = DlnaDelivery("Receiver")
    with (
        patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)),
        pytest.raises(upnp_exceptions.UpnpError),
    ):
        asyncio.run(d.pause())


def test_dlna_get_position_returns_seconds():
    device = _mock_dmr_device(media_position=93)
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        position = asyncio.run(d.get_position())
    assert position == 93.0
    device.async_update.assert_called_once_with(do_ping=False)


def test_dlna_get_position_returns_none_when_unavailable():
    device = _mock_dmr_device(media_position=None)
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        assert asyncio.run(d.get_position()) is None


def test_dlna_get_volume_maps_0_to_1_to_percent():
    device = _mock_dmr_device(volume_level=0.42)
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        assert asyncio.run(d.get_volume()) == 42


def test_dlna_get_volume_returns_none_when_unavailable():
    device = _mock_dmr_device(volume_level=None)
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        assert asyncio.run(d.get_volume()) is None


def test_dlna_set_volume_scales_to_0_to_1():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.set_volume(70))
    device.async_set_volume_level.assert_called_once_with(0.7)


def test_dlna_set_volume_clamps_to_valid_range():
    device = _mock_dmr_device()
    d = DlnaDelivery("Receiver")
    with patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)):
        asyncio.run(d.set_volume(250))
        asyncio.run(d.set_volume(-10))
    device.async_set_volume_level.assert_any_call(1.0)
    device.async_set_volume_level.assert_any_call(0.0)


def test_create_dmr_device_wraps_non_media_renderer_with_friendly_name():
    """Regression test for the raw, unhelpful "could not find device of type"
    warning some non-renderer UPnP devices (routers, NAS boxes, a Philips Hue
    bridge, ...) produce when they answer our MediaRenderer SSDP search but
    their own XML doesn't declare one."""
    from async_upnp_client.exceptions import UpnpError

    fake_upnp_device = MagicMock()
    fake_upnp_device.friendly_name = "Philips Hue Bridge"

    async def fake_async_create_device(self, location):
        return fake_upnp_device

    def fake_dmr_init(self, device, event_handler=None):
        raise UpnpError("Could not find device of type: [...]")

    with (
        patch(
            "async_upnp_client.client_factory.UpnpFactory.async_create_device",
            new=fake_async_create_device,
        ),
        patch("async_upnp_client.profiles.dlna.DmrDevice.__init__", new=fake_dmr_init),
    ):
        with pytest.raises(_dlna_mod.UnsupportedDlnaDevice) as exc_info:
            asyncio.run(_dlna_mod._create_dmr_device("http://10.2.2.139/desc.xml"))

    assert exc_info.value.friendly_name == "Philips Hue Bridge"


def test_dlna_get_device_uses_cached_location(monkeypatch):
    _dlna_mod._location_cache["receiver"] = "http://10.0.0.4:1400/desc.xml"
    created = _mock_dmr_device()

    async def _fake_create(location):
        assert location == "http://10.0.0.4:1400/desc.xml"
        return created

    monkeypatch.setattr(_dlna_mod, "_create_dmr_device", _fake_create)

    d = DlnaDelivery("Receiver")
    device = asyncio.run(d._get_device())
    assert device is created
    assert _dlna_mod._device_cache["receiver"] is created


def test_dlna_get_device_raises_when_not_found(monkeypatch):
    async def _fake_discover_dlna():
        return []

    import delivery.manager as _manager_mod

    monkeypatch.setattr(_manager_mod, "discover_dlna", _fake_discover_dlna)

    d = DlnaDelivery("Nonexistent")
    with pytest.raises(DeviceNotFoundError, match="not found"):
        asyncio.run(d._get_device())


def test_dlna_play_evicts_cache_on_error():
    device = _mock_dmr_device()
    device.play_action.async_call.side_effect = RuntimeError("device went away")
    _dlna_mod._device_cache["receiver"] = device

    d = DlnaDelivery("Receiver")
    with pytest.raises(RuntimeError):
        asyncio.run(d.play("http://stream", "Title"))
    assert "receiver" not in _dlna_mod._device_cache


def test_dlna_get_device_resolves_location_via_a_fresh_scan(monkeypatch):
    """No cached location at all (e.g. built directly from a (type, name)
    pair — see core/state.py's resolve_target()) — falls back to a live
    scan and picks the matching device out of it, distinct from
    test_dlna_get_device_raises_when_not_found's empty-scan case."""
    created = _mock_dmr_device()

    async def _fake_discover_dlna():
        return [
            {"name": "Other Receiver", "location": "http://10.0.0.9/desc.xml"},
            {"name": "Receiver", "location": "http://10.0.0.4:1400/desc.xml"},
        ]

    async def _fake_create(location):
        assert location == "http://10.0.0.4:1400/desc.xml"
        return created

    import delivery.manager as _manager_mod

    monkeypatch.setattr(_manager_mod, "discover_dlna", _fake_discover_dlna)
    monkeypatch.setattr(_dlna_mod, "_create_dmr_device", _fake_create)

    d = DlnaDelivery("Receiver")
    device = asyncio.run(d._get_device())

    assert device is created
    assert _dlna_mod._device_cache["receiver"] is created


def test_dlna_get_device_or_evict_reraises_the_lookup_failure(monkeypatch):
    """pause()/resume()/stop()/get_position()/get_volume()/set_volume() all
    go through this instead of _get_device() directly — a lookup failure
    (device renamed, taken offline, ...) must still propagate, same
    contract play()'s own _get_device() call has."""

    async def _fake_discover_dlna():
        return []  # the device is genuinely gone

    import delivery.manager as _manager_mod

    monkeypatch.setattr(_manager_mod, "discover_dlna", _fake_discover_dlna)

    d = DlnaDelivery("Receiver")
    with pytest.raises(DeviceNotFoundError, match="not found"):
        asyncio.run(d.pause())
    assert "receiver" not in _dlna_mod._device_cache


def test_dlna_poll_gives_up_on_a_device_that_stops_answering():
    """A renderer can block its control port for a long time (upmpdcli does
    while seeking). A reading that arrives after the next one was due is
    worthless, so the poll bounds itself rather than parking the caller."""
    device = _mock_dmr_device(media_position=93)

    async def _never_answers(*args, **kwargs):
        await asyncio.sleep(30)

    device.async_update = AsyncMock(side_effect=_never_answers)
    d = DlnaDelivery("Receiver")

    with (
        patch.object(DlnaDelivery, "_get_device", new=AsyncMock(return_value=device)),
        patch.object(_dlna_mod, "_POLL_TIMEOUT", 0.05),
        pytest.raises(TimeoutError),
    ):
        asyncio.run(d.get_position())


def test_dlna_commands_get_a_longer_deadline_than_polls():
    """A renderer taking several seconds to answer a transport switch is
    still accepting it; giving up there loses a track that was about to
    play, and evicts a working device from the cache with it."""
    assert _dlna_mod._COMMAND_TIMEOUT > _dlna_mod._POLL_TIMEOUT

    with (
        patch("async_upnp_client.aiohttp.AiohttpRequester") as requester,
        patch("async_upnp_client.client_factory.UpnpFactory") as factory,
        patch("async_upnp_client.profiles.dlna.DmrDevice"),
    ):
        factory.return_value.async_create_device = AsyncMock()
        asyncio.run(_dlna_mod._create_dmr_device("http://10.0.0.2/desc.xml"))

    assert requester.call_args.kwargs["timeout"] == _dlna_mod._COMMAND_TIMEOUT


# ── DLNA: what a renderer lists in GetProtocolInfo (#115) ────────────────────

_ALL = DlnaDelivery.PLAYABLE_CODECS


@pytest.mark.parametrize(
    ("sink", "expected"),
    [
        # AAC in MP4 files is not the ADTS stream connect sends.
        (["http-get:*:audio/mpeg:*", "http-get:*:audio/mp4:*"], {"mp3"}),
        (["http-get:*:audio/vnd.dlna.adts:*", "http-get:*:audio/mpeg:*"], {"mp3", "aac"}),
        (["http-get:*:audio/x-flac:*", "http-get:*:application/ogg:*"], {"mp3", "flac", "vorbis"}),
        # Nothing known, or anything accepted: the class's own assumption.
        ([], _ALL),
        (["http-get:*:*:*"], _ALL),
        (["http-get:*:audio/*:*"], _ALL),
        # Only http-get entries count; an RTSP-only listing says nothing about it.
        (["rtsp-rtp-udp:*:audio/flac:*"], _ALL),
        # MP3 stays as the fallback even when the renderer leaves it out.
        (["http-get:*:audio/flac:*"], {"mp3", "flac"}),
    ],
)
def test_dlna_codecs_follow_the_renderers_sink_list(sink, expected):
    declared = _dlna_mod.sink_types(sink)

    assert _dlna_mod.codecs_from_sink(declared, _ALL) == frozenset(expected)


def test_dlna_sink_types_strip_parameters_and_case():
    assert _dlna_mod.sink_types(["HTTP-GET:*:Audio/L16;rate=44100;channels=2:*"]) == {"audio/l16"}


@pytest.mark.parametrize(
    ("content_type", "declared", "expected"),
    [
        ("audio/flac", {"audio/x-flac"}, "audio/x-flac"),
        ("audio/aac", {"audio/vnd.dlna.adts"}, "audio/vnd.dlna.adts"),
        ("audio/flac", {"audio/flac", "audio/x-flac"}, "audio/flac"),
        ("audio/mpeg", set(), "audio/mpeg"),
    ],
)
def test_dlna_announces_the_renderers_own_spelling(content_type, declared, expected):
    assert _dlna_mod.announced_type(content_type, frozenset(declared)) == expected


def test_confirming_a_cached_speaker_does_not_wait_forever():
    """SoCo's own default is no timeout, and the caller holds play_lock."""
    kitchen = _fake_sonos("Küche")
    d = SonosDelivery("Küche")
    with patch("delivery.sonos_discovery.discover_zones", return_value=[kitchen]):
        d._get_device()
        d._get_device()
    assert kitchen.get_speaker_info.call_args.kwargs["timeout"]
