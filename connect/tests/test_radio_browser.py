"""Tests for core/radio_browser.py — Radio Browser station search."""

import socket
import time
from unittest.mock import AsyncMock, MagicMock, patch

import httpx
import pytest

from core import radio_browser


@pytest.fixture(autouse=True)
def _clear_server_cache():
    radio_browser._cached_servers = []
    radio_browser._cached_servers_at = 0.0
    radio_browser._cached_countries = None
    radio_browser._cached_countries_at = 0.0
    yield
    radio_browser._cached_servers = []
    radio_browser._cached_servers_at = 0.0
    radio_browser._cached_countries = None
    radio_browser._cached_countries_at = 0.0


def _raw_station(**overrides) -> dict:
    station = {
        "stationuuid": "abc-123",
        "name": "Example FM",
        "url": "http://example.com/stream",
        "url_resolved": "http://example.com/stream-resolved",
        "homepage": "https://example.com",
        "favicon": "https://example.com/favicon.ico",
        "country": "Germany",
        "state": "Bavaria",
        "languagecodes": "en,de",
        "tags": "pop,rock",
        "codec": "MP3",
        "bitrate": 128,
        "votes": 42,
        "clickcount": 7,
        "clicktrend": -2,
        "lastcheckok": 1,
    }
    station.update(overrides)
    return station


def _search_response(stations: list[dict]) -> MagicMock:
    resp = MagicMock()
    resp.raise_for_status = MagicMock()
    resp.json = MagicMock(return_value=stations)
    return resp


class TestDiscoverServers:
    async def test_resolves_and_reverse_resolves_every_ip(self):
        with (
            patch.object(socket, "gethostbyname_ex", return_value=("x", [], ["1.1.1.1"])),
            patch.object(
                socket, "gethostbyaddr", return_value=("de1.api.radio-browser.info", [], [])
            ),
        ):
            servers = await radio_browser._discover_servers()

        assert servers == ["de1.api.radio-browser.info"]

    async def test_skips_an_ip_with_no_reverse_dns_entry(self):
        with (
            patch.object(
                socket, "gethostbyname_ex", return_value=("x", [], ["1.1.1.1", "2.2.2.2"])
            ),
            patch.object(
                socket,
                "gethostbyaddr",
                side_effect=[socket.herror("no ptr"), ("de2.api.radio-browser.info", [], [])],
            ),
        ):
            servers = await radio_browser._discover_servers()

        assert servers == ["de2.api.radio-browser.info"]

    async def test_caches_within_the_ttl(self):
        with (
            patch.object(socket, "gethostbyname_ex", return_value=("x", [], ["1.1.1.1"])) as dns,
            patch.object(
                socket, "gethostbyaddr", return_value=("de1.api.radio-browser.info", [], [])
            ),
        ):
            await radio_browser._discover_servers()
            await radio_browser._discover_servers()

        dns.assert_called_once()

    async def test_falls_back_to_the_stale_cache_when_a_later_lookup_fails(self):
        with (
            patch.object(socket, "gethostbyname_ex", return_value=("x", [], ["1.1.1.1"])),
            patch.object(
                socket, "gethostbyaddr", return_value=("de1.api.radio-browser.info", [], [])
            ),
        ):
            first = await radio_browser._discover_servers()
        radio_browser._cached_servers_at = 0.0  # force the TTL to have expired

        with patch.object(socket, "gethostbyname_ex", side_effect=socket.gaierror("dns down")):
            second = await radio_browser._discover_servers()

        assert second == first

    async def test_returns_empty_when_nothing_is_cached_and_lookup_fails(self):
        with patch.object(socket, "gethostbyname_ex", side_effect=socket.gaierror("dns down")):
            servers = await radio_browser._discover_servers()

        assert servers == []


class TestSearchStations:
    async def test_returns_none_when_no_server_could_be_discovered(self):
        with patch.object(socket, "gethostbyname_ex", side_effect=socket.gaierror("dns down")):
            result = await radio_browser.search_stations("jazz")

        assert result is None

    async def test_maps_and_prefers_the_resolved_url(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station()]))
            result = await radio_browser.search_stations("example")

        assert result == [
            {
                "stationuuid": "abc-123",
                "name": "Example FM",
                "url": "http://example.com/stream-resolved",
                "homepage": "https://example.com",
                "favicon": "https://example.com/favicon.ico",
                "country": "Germany",
                "state": "Bavaria",
                "languagecodes": "en,de",
                "tags": "pop,rock",
                "codec": "MP3",
                "bitrate": 128,
                "votes": 42,
                "clickcount": 7,
                "clicktrend": -2,
                "lastcheckok": True,
            }
        ]
        called_url = client.get.call_args.args[0]
        assert called_url == "https://de1.api.radio-browser.info/json/stations/search"
        assert client.get.call_args.kwargs["params"]["name"] == "example"

    async def test_falls_back_to_the_raw_url_when_nothing_was_resolved(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station(url_resolved="")]))
            result = await radio_browser.search_stations("example")

        assert result[0]["url"] == "http://example.com/stream"

    async def test_drops_a_station_with_no_usable_url_at_all(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(
                return_value=_search_response([_raw_station(url="", url_resolved="")])
            )
            result = await radio_browser.search_stations("example")

        assert result == []

    async def test_tries_the_next_server_when_the_first_is_unreachable(self):
        radio_browser._cached_servers = ["dead.example", "de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(
                side_effect=[httpx.ConnectError("down"), _search_response([_raw_station()])]
            )
            result = await radio_browser.search_stations("example")

        assert len(result) == 1
        assert client.get.call_count == 2

    async def test_returns_none_when_every_server_fails(self):
        radio_browser._cached_servers = ["dead1.example", "dead2.example"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=httpx.ConnectError("down"))
            result = await radio_browser.search_stations("example")

        assert result is None

    async def test_browses_with_no_name_at_all_when_none_is_given(self):
        # The dialog's initial "top stations" view before anyone has typed
        # anything — see search_stations()'s own docstring for why this is
        # a real, intended call shape rather than something to special-case
        # away in the route.
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station()]))
            await radio_browser.search_stations()

        assert "name" not in client.get.call_args.kwargs["params"]

    async def test_passes_a_single_country_filter_through(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station()]))
            await radio_browser.search_stations(countrycodes=["DE"])

        params = client.get.call_args.kwargs["params"]
        assert params["countrycode"] == "DE"
        assert "name" not in params

    async def test_fans_out_one_request_per_country_and_merges_by_votes(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        de_station = _raw_station(stationuuid="de-1", name="DE Station", votes=10)
        fr_station = _raw_station(stationuuid="fr-1", name="FR Station", votes=99)

        async def fake_get(url, params=None):
            if params["countrycode"] == "DE":
                return _search_response([de_station])
            return _search_response([fr_station])

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=fake_get)
            result = await radio_browser.search_stations(countrycodes=["DE", "FR"])

        assert client.get.call_count == 2
        assert [s["stationuuid"] for s in result] == ["fr-1", "de-1"]  # ranked by votes

    async def test_deduplicates_a_station_shared_across_selected_countries(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()
        shared = _raw_station()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([shared]))
            result = await radio_browser.search_stations(countrycodes=["DE", "FR"])

        assert len(result) == 1

    async def test_multi_country_search_survives_one_country_failing(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        async def fake_get(url, params=None):
            if params["countrycode"] == "DE":
                raise httpx.ConnectError("down")
            return _search_response([_raw_station()])

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=fake_get)
            result = await radio_browser.search_stations(countrycodes=["DE", "FR"])

        assert len(result) == 1

    async def test_multi_country_search_returns_none_when_every_country_fails(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=httpx.ConnectError("down"))
            result = await radio_browser.search_stations(countrycodes=["DE", "FR"])

        assert result is None

    async def test_accepts_clickcount_as_an_order(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station()]))
            await radio_browser.search_stations(order="clickcount")

        params = client.get.call_args.kwargs["params"]
        assert params["order"] == "clickcount"
        assert params["reverse"] == "true"

    async def test_falls_back_to_votes_for_an_unrecognized_order(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station()]))
            await radio_browser.search_stations(order="name")

        assert client.get.call_args.kwargs["params"]["order"] == "votes"


class TestRegisterClick:
    async def test_hits_the_first_server_s_click_endpoint(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=MagicMock())
            await radio_browser.register_click("abc-123")

        client.get.assert_called_once_with("https://de1.api.radio-browser.info/json/url/abc-123")

    async def test_is_a_silent_no_op_when_no_server_is_available(self):
        with patch.object(socket, "gethostbyname_ex", side_effect=socket.gaierror("dns down")):
            await radio_browser.register_click("abc-123")  # must not raise

    async def test_swallows_a_request_failure(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=httpx.ConnectError("down"))
            await radio_browser.register_click("abc-123")  # must not raise


def _vote_response(payload) -> MagicMock:
    resp = MagicMock()
    resp.raise_for_status = MagicMock()
    resp.json = MagicMock(return_value=payload)
    return resp


class TestVoteForStation:
    async def test_reports_ok_when_the_vote_counted(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.post = AsyncMock(
                return_value=_vote_response({"ok": True, "message": "voted for station"})
            )
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "ok"
        client.post.assert_called_once_with("https://de1.api.radio-browser.info/json/vote/abc-123")

    async def test_accepts_the_string_spelling_of_ok(self):
        # /json/url answers with the string "true" for the same field - see
        # vote_for_station()'s own comment on not trusting one mirror
        # version's JSON types.
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.post = AsyncMock(return_value=_vote_response({"ok": "true"}))
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "ok"

    async def test_reports_a_refused_vote_rather_than_treating_the_200_as_success(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.post = AsyncMock(
                return_value=_vote_response(
                    {"ok": False, "message": "you are voting for the same station too often"}
                )
            )
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "rejected"

    async def test_never_retries_a_refusal_against_another_mirror(self):
        # Retrying here would be exactly the vote farming the 24h limit
        # exists to stop - see vote_for_station()'s own docstring.
        radio_browser._cached_servers = ["de1.api.radio-browser.info", "de2.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.post = AsyncMock(return_value=_vote_response({"ok": False, "message": "nope"}))
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "rejected"
        assert client.post.await_count == 1

    async def test_tries_the_next_mirror_when_one_is_unreachable(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info", "de2.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.post = AsyncMock(
                side_effect=[httpx.ConnectError("down"), _vote_response({"ok": True})]
            )
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "ok"
        assert client.post.await_count == 2

    async def test_reports_unreachable_when_every_mirror_fails(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.post = AsyncMock(side_effect=httpx.ConnectError("down"))
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "unreachable"

    async def test_reports_unreachable_when_no_server_could_be_discovered(self):
        with patch.object(socket, "gethostbyname_ex", side_effect=socket.gaierror("dns down")):
            assert await radio_browser.vote_for_station("abc-123") == "unreachable"

    async def test_reports_unreachable_when_the_answer_is_not_json(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            resp = MagicMock()
            resp.raise_for_status = MagicMock()
            resp.json = MagicMock(side_effect=ValueError("not json"))
            client.post = AsyncMock(return_value=resp)
            status = await radio_browser.vote_for_station("abc-123")

        assert status == "unreachable"


def _list_response(entries: list[dict]) -> MagicMock:
    resp = MagicMock()
    resp.raise_for_status = MagicMock()
    resp.json = MagicMock(return_value=entries)
    return resp


class TestListCountries:
    async def test_filters_out_entries_with_no_stations_and_sorts_by_name(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()
        raw = [
            {"name": "Germany", "iso_3166_1": "DE", "stationcount": 500},
            {"name": "Atlantis", "iso_3166_1": "AT", "stationcount": 0},
            {"name": "Austria", "iso_3166_1": "AT", "stationcount": 50},
        ]

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_list_response(raw))
            result = await radio_browser.list_countries()

        assert result == [
            {"name": "Austria", "code": "AT"},
            {"name": "Germany", "code": "DE"},
        ]
        called_url = client.get.call_args.args[0]
        assert called_url == "https://de1.api.radio-browser.info/json/countries"

    async def test_keeps_one_row_per_country_when_a_mirror_lists_it_twice(self):
        # Which mirror answers is decided per request by DNS, and some of
        # them file the same country under two spellings of the same ISO
        # code - two rows a person can't tell apart in the dropdown. The
        # weaker spellings are listed first here on purpose: the entry
        # stations are actually filed under has to win, not whichever one
        # the mirror happened to put at the top.
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()
        raw = [
            {"name": "Deutschland", "iso_3166_1": "DE", "stationcount": 12},
            {"name": "germany", "iso_3166_1": "XD", "stationcount": 3},
            {"name": "Germany", "iso_3166_1": "DE", "stationcount": 6000},
        ]

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_list_response(raw))
            result = await radio_browser.list_countries()

        assert result == [{"name": "Germany", "code": "DE"}]

    async def test_drops_a_country_with_no_iso_code_rather_than_offering_a_dead_filter(self):
        # `countrycode=""` is no filter at all, so such a row silently
        # behaves as "any country" while claiming to be a specific one -
        # and sits directly under the real entry as an apparent duplicate.
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()
        raw = [
            {"name": "Germany", "iso_3166_1": "DE", "stationcount": 6000},
            {"name": "Germany", "iso_3166_1": "", "stationcount": 4},
            {"name": "Narnia", "stationcount": 9},
        ]

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_list_response(raw))
            result = await radio_browser.list_countries()

        assert result == [{"name": "Germany", "code": "DE"}]

    async def test_caches_within_the_ttl(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(
                return_value=_list_response(
                    [{"name": "Germany", "iso_3166_1": "DE", "stationcount": 1}]
                )
            )
            await radio_browser.list_countries()
            await radio_browser.list_countries()

        client.get.assert_called_once()

    async def test_falls_back_to_stale_cache_when_every_server_fails(self):
        radio_browser._cached_servers = ["de1.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()
        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(
                return_value=_list_response(
                    [{"name": "Germany", "iso_3166_1": "DE", "stationcount": 1}]
                )
            )
            first = await radio_browser.list_countries()
        radio_browser._cached_countries_at = 0.0  # force the TTL to have expired

        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=httpx.ConnectError("down"))
            second = await radio_browser.list_countries()

        assert second == first

    async def test_returns_none_when_nothing_is_cached_and_every_server_fails(self):
        with patch.object(socket, "gethostbyname_ex", side_effect=socket.gaierror("dns down")):
            result = await radio_browser.list_countries()

        assert result is None


class TestStationLookups:
    @pytest.fixture(autouse=True)
    def _two_mirrors(self):
        radio_browser._cached_servers = ["a.api.radio-browser.info", "b.api.radio-browser.info"]
        radio_browser._cached_servers_at = time.monotonic()

    async def test_asks_for_every_id_in_one_request(self):
        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(return_value=_search_response([_raw_station()]))
            result = await radio_browser.stations_by_uuid(["u1", "u2"])

        url = client.get.await_args.args[0]
        assert url == "https://a.api.radio-browser.info/json/stations/byuuid"
        assert client.get.await_args.kwargs["params"] == {"uuids": "u1,u2"}
        assert result[0]["stationuuid"] == "abc-123"

    async def test_asks_nothing_for_no_ids(self):
        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock()
            assert await radio_browser.stations_by_uuid([]) == []

        client.get.assert_not_awaited()

    async def test_moves_on_to_the_next_mirror_when_one_fails(self):
        failing = httpx.ConnectError("down")
        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=[failing, _search_response([_raw_station()])])
            result = await radio_browser.stations_by_url("http://example.com/stream")

        assert [c.args[0] for c in client.get.await_args_list] == [
            "https://a.api.radio-browser.info/json/stations/byurl",
            "https://b.api.radio-browser.info/json/stations/byurl",
        ]
        assert result[0]["name"] == "Example FM"

    async def test_is_none_when_every_mirror_failed(self):
        with patch.object(radio_browser, "_client") as client:
            client.get = AsyncMock(side_effect=httpx.ConnectError("down"))
            assert await radio_browser.stations_by_url("http://example.com/stream") is None


@pytest.mark.parametrize(
    ("ask", "answer"),
    [
        (lambda: radio_browser.search_stations("x"), [_raw_station()]),
        (lambda: radio_browser.stations_by_uuid(["abc-123"]), [_raw_station()]),
        (radio_browser.list_countries, [{"name": "G", "iso_3166_1": "DE", "stationcount": 1}]),
    ],
)
async def test_a_mirror_answering_with_a_web_page_is_passed_over(ask, answer):
    request = httpx.Request("GET", "https://mirror")
    page = httpx.Response(200, text="<html>Maintenance</html>", request=request)
    good = httpx.Response(200, json=answer, request=request)
    with (
        patch.object(radio_browser, "_discover_servers", AsyncMock(return_value=["a", "b"])),
        patch.object(radio_browser._client, "get", AsyncMock(side_effect=[page, good])) as get,
    ):
        assert await ask()
    assert get.await_count == 2
