"""A renderer that implements UPnP AV version 2 (MediaRenderer:2,
AVTransport:2, RenderingControl:2), driven through the real async-upnp-client
parser - only HTTP and SSDP are faked.

A client that matches service types exactly against ":1" finds no such
renderer at all. Beacon looks services up by id, which carries no version."""

import asyncio
from unittest.mock import AsyncMock, patch

import pytest
from async_upnp_client.client import UpnpRequester
from async_upnp_client.const import HttpRequest, HttpResponse

import delivery.dlna as _dlna_mod
from core.state import playable_codecs
from core.streamer import resolve_mix_format
from delivery.dlna import DlnaDelivery
from delivery.errors import DeviceNotFoundError
from delivery.manager import discover_dlna

_HOST = "http://10.0.0.7:16500"
_LOCATION = f"{_HOST}/desc.xml"
_NAME = "Living Room Speaker"

_DESCRIPTION = f"""<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:2</deviceType>
    <friendlyName>{_NAME}</friendlyName>
    <manufacturer>Example Audio</manufacturer>
    <modelName>Network Speaker</modelName>
    <UDN>uuid:00000000-0000-0000-0000-000000000001</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ConnectionManager:2</serviceType>
        <serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>
        <SCPDURL>/cm.xml</SCPDURL>
        <controlURL>/Control/ConnectionManager</controlURL>
        <eventSubURL>/Event/ConnectionManager</eventSubURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:2</serviceType>
        <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
        <SCPDURL>/avt.xml</SCPDURL>
        <controlURL>/Control/AVTransport</controlURL>
        <eventSubURL>/Event/AVTransport</eventSubURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:RenderingControl:2</serviceType>
        <serviceId>urn:upnp-org:serviceId:RenderingControl</serviceId>
        <SCPDURL>/rc.xml</SCPDURL>
        <controlURL>/Control/RenderingControl</controlURL>
        <eventSubURL>/Event/RenderingControl</eventSubURL>
      </service>
    </serviceList>
  </device>
</root>"""


def _scpd(actions: dict[str, list[tuple[str, str]]], variables: list[str]) -> str:
    action_xml = "".join(
        f"<action><name>{name}</name><argumentList>"
        + "".join(
            f"<argument><name>{arg}</name><direction>in</direction>"
            f"<relatedStateVariable>{var}</relatedStateVariable></argument>"
            for arg, var in args
        )
        + "</argumentList></action>"
        for name, args in actions.items()
    )
    variable_xml = "".join(
        f'<stateVariable sendEvents="no"><name>{v}</name>'
        f"<dataType>{'ui4' if v.endswith('InstanceID') else 'string'}</dataType></stateVariable>"
        for v in variables
    )
    return (
        '<?xml version="1.0"?><scpd xmlns="urn:schemas-upnp-org:service-1-0">'
        "<specVersion><major>1</major><minor>0</minor></specVersion>"
        f"<actionList>{action_xml}</actionList>"
        f"<serviceStateTable>{variable_xml}</serviceStateTable></scpd>"
    )


_SCPDS = {
    "/cm.xml": _scpd({}, []),
    "/avt.xml": _scpd(
        {"Play": [("InstanceID", "A_ARG_TYPE_InstanceID"), ("Speed", "TransportPlaySpeed")]},
        ["A_ARG_TYPE_InstanceID", "TransportPlaySpeed", "TransportState"],
    ),
    "/rc.xml": _scpd({}, ["Volume"]),
}

_PLAY_RESPONSE = (
    '<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">'
    '<s:Body><u:PlayResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:2"/>'
    "</s:Body></s:Envelope>"
)


class _FakeRenderer(UpnpRequester):
    """Serves the description and SCPDs, and records every SOAP call."""

    def __init__(self, *args, **kwargs) -> None:
        self.soap_calls: list[HttpRequest] = []

    async def async_http_request(self, http_request: HttpRequest) -> HttpResponse:
        path = http_request.url.removeprefix(_HOST)
        if http_request.method == "GET" and path == "/desc.xml":
            return HttpResponse(200, {}, _DESCRIPTION)
        if http_request.method == "GET" and path in _SCPDS:
            return HttpResponse(200, {}, _SCPDS[path])
        if http_request.method == "POST":
            self.soap_calls.append(http_request)
            return HttpResponse(200, {}, _PLAY_RESPONSE)
        return HttpResponse(404, {}, "")


@pytest.fixture
def renderer():
    fake = _FakeRenderer()
    _dlna_mod._device_cache.clear()
    _dlna_mod._location_cache.clear()
    _dlna_mod._scan_missed_at.clear()
    with patch("async_upnp_client.aiohttp.AiohttpRequester", return_value=fake):
        yield fake
    _dlna_mod._device_cache.clear()
    _dlna_mod._location_cache.clear()
    _dlna_mod._scan_missed_at.clear()


def test_discovery_lists_a_version_2_renderer(renderer):
    async def answer_search(async_callback, **kwargs):
        # Such renderers answer the MediaRenderer:1 search, as the UPnP
        # spec requires, and declare :2 only in their description.
        await async_callback({"location": _LOCATION, "usn": "uuid:renderer"})

    with patch("async_upnp_client.search.async_search", new=answer_search):
        result = asyncio.run(discover_dlna())

    assert result == [
        {"location": _LOCATION, "name": _NAME, "model": "Example Audio Network Speaker"}
    ]


def test_play_reaches_the_avtransport_2_service(renderer):
    _dlna_mod._location_cache[_NAME.lower()] = _LOCATION

    asyncio.run(DlnaDelivery(_NAME).resume())

    [call] = renderer.soap_calls
    assert call.url == f"{_HOST}/Control/AVTransport"
    assert "AVTransport:2#Play" in call.headers["SOAPAction"]


def test_a_renderer_with_a_new_address_is_found_again(renderer):
    _dlna_mod._location_cache[_NAME.lower()] = f"{_HOST}/moved.xml"
    found = [{"name": _NAME, "location": _LOCATION}]

    with patch("delivery.manager.discover_dlna", new=AsyncMock(return_value=found)) as scan:
        asyncio.run(DlnaDelivery(_NAME).resume())

    scan.assert_awaited_once()
    assert len(renderer.soap_calls) == 1


def test_polling_a_renderer_that_is_off_searches_the_network_once(renderer):
    _dlna_mod._location_cache[_NAME.lower()] = f"{_HOST}/moved.xml"

    async def ask(method, *args):
        with pytest.raises(DeviceNotFoundError):
            await getattr(DlnaDelivery(_NAME), method)(*args)

    async def scenario(scan):
        for _ in range(3):
            await ask("get_volume")
            await ask("has_stopped")
        scan.assert_awaited_once()
        # Somebody pressing a button is worth a search.
        await ask("resume")
        assert scan.await_count == 2

    with patch("delivery.manager.discover_dlna", new=AsyncMock(return_value=[])) as scan:
        asyncio.run(scenario(scan))


def test_volume_events_subscribe_on_the_renderingcontrol_2_service(renderer):
    _dlna_mod._location_cache[_NAME.lower()] = _LOCATION
    delivery = DlnaDelivery(_NAME)
    device = asyncio.run(delivery._get_device())

    with patch("core.upnp_events.subscribe", new=AsyncMock(return_value=None)) as subscribe:
        asyncio.run(delivery._subscribe_to_volume_events(device))

    assert subscribe.await_args.args[2] == f"{_HOST}/Event/RenderingControl"


# ── What the renderer says it plays (#115) ────────────────────────────────────

# A receiver that decodes AAC only in MP4 files and lists FLAC under its old
# name - the shape that took a mix's ADTS stream and played silence.
_SINK = (
    "http-get:*:audio/mpeg:DLNA.ORG_PN=MP3,"
    "http-get:*:audio/mp4:DLNA.ORG_PN=AAC_ISO_320,"
    "http-get:*:audio/x-flac:*,"
    "http-get:*:audio/L16;rate=44100;channels=2:DLNA.ORG_PN=LPCM"
)

_CM_SCPD = (
    '<?xml version="1.0"?><scpd xmlns="urn:schemas-upnp-org:service-1-0">'
    "<specVersion><major>1</major><minor>0</minor></specVersion><actionList>"
    "<action><name>GetProtocolInfo</name><argumentList>"
    "<argument><name>Source</name><direction>out</direction>"
    "<relatedStateVariable>SourceProtocolInfo</relatedStateVariable></argument>"
    "<argument><name>Sink</name><direction>out</direction>"
    "<relatedStateVariable>SinkProtocolInfo</relatedStateVariable></argument>"
    "</argumentList></action></actionList><serviceStateTable>"
    '<stateVariable sendEvents="yes"><name>SourceProtocolInfo</name><dataType>string</dataType></stateVariable>'
    '<stateVariable sendEvents="yes"><name>SinkProtocolInfo</name><dataType>string</dataType></stateVariable>'
    "</serviceStateTable></scpd>"
)


def _protocol_info_response(sink: str) -> str:
    return (
        '<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">'
        '<s:Body><u:GetProtocolInfoResponse xmlns:u="urn:schemas-upnp-org:service:ConnectionManager:2">'
        f"<Source></Source><Sink>{sink}</Sink>"
        "</u:GetProtocolInfoResponse></s:Body></s:Envelope>"
    )


class _ListingRenderer(_FakeRenderer):
    """A renderer whose ConnectionManager answers GetProtocolInfo."""

    def __init__(self, sink: str = _SINK) -> None:
        super().__init__()
        self.sink = sink

    async def async_http_request(self, http_request: HttpRequest) -> HttpResponse:
        path = http_request.url.removeprefix(_HOST)
        if http_request.method == "GET" and path == "/cm.xml":
            return HttpResponse(200, {}, _CM_SCPD)
        if http_request.method == "POST" and path == "/Control/ConnectionManager":
            self.soap_calls.append(http_request)
            return HttpResponse(200, {}, _protocol_info_response(self.sink))
        return await super().async_http_request(http_request)


@pytest.fixture
def listing_renderer():
    fake = _ListingRenderer()
    _dlna_mod._device_cache.clear()
    _dlna_mod._location_cache.clear()
    _dlna_mod._scan_missed_at.clear()
    _dlna_mod._sink_types.clear()
    _dlna_mod._location_cache[_NAME.lower()] = _LOCATION
    with patch("async_upnp_client.aiohttp.AiohttpRequester", return_value=fake):
        yield fake
    _dlna_mod._device_cache.clear()
    _dlna_mod._location_cache.clear()
    _dlna_mod._scan_missed_at.clear()
    _dlna_mod._sink_types.clear()


def test_a_mix_for_a_renderer_without_adts_goes_out_as_mp3(listing_renderer):
    delivery = DlnaDelivery(_NAME)
    asyncio.run(delivery.prepare())

    fmt = resolve_mix_format(None, playable_codecs(delivery), continuous_flac=False)

    assert fmt.content_type == "audio/mpeg"


def test_a_renderer_listing_adts_keeps_the_aac_mix():
    fake = _ListingRenderer(sink="http-get:*:audio/mpeg:*,http-get:*:audio/vnd.dlna.adts:*")
    _dlna_mod._location_cache[_NAME.lower()] = _LOCATION
    try:
        with patch("async_upnp_client.aiohttp.AiohttpRequester", return_value=fake):
            delivery = DlnaDelivery(_NAME)
            asyncio.run(delivery.prepare())
        fmt = resolve_mix_format(None, playable_codecs(delivery), continuous_flac=False)
        assert fmt.content_type == "audio/aac"
    finally:
        _dlna_mod._device_cache.clear()
        _dlna_mod._location_cache.clear()
        _dlna_mod._scan_missed_at.clear()
        _dlna_mod._sink_types.clear()


def test_a_second_delivery_for_the_same_renderer_knows_its_codecs(listing_renderer):
    asyncio.run(DlnaDelivery(_NAME).prepare())

    # Built fresh, as resolve_target() does for every /play, and served
    # from the device cache without asking the renderer again.
    second = DlnaDelivery(_NAME)
    asyncio.run(second.prepare())

    assert "aac" not in second.PLAYABLE_CODECS
    asked = [c for c in listing_renderer.soap_calls if "GetProtocolInfo" in c.headers["SOAPAction"]]
    assert len(asked) == 1


def test_the_didl_names_flac_the_way_the_renderer_lists_it(listing_renderer):
    delivery = DlnaDelivery(_NAME)
    device = asyncio.run(delivery._get_device())
    with (
        patch.object(device, "async_set_transport_uri", new=AsyncMock()) as set_uri,
        patch.object(device, "async_wait_for_can_play", new=AsyncMock()),
        patch.object(_dlna_mod, "_send_play", new=AsyncMock()),
    ):
        asyncio.run(
            delivery.play("http://10.0.0.2:9181/stream/s.flac", "T", content_type="audio/flac")
        )

    assert 'protocolInfo="http-get:*:audio/x-flac:*"' in set_uri.await_args.args[2]


def test_a_renderer_that_cannot_list_keeps_the_class_codecs(renderer):
    _dlna_mod._sink_types.clear()
    _dlna_mod._location_cache[_NAME.lower()] = _LOCATION
    delivery = DlnaDelivery(_NAME)

    asyncio.run(delivery.prepare())

    assert delivery.PLAYABLE_CODECS == DlnaDelivery.PLAYABLE_CODECS
