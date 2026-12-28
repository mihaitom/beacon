"""Tests for core/radio_stations.py - the stations connect keeps for an
account on Jellyfin or Plex (media/base.py), and whose list each way in gets."""

import json
from concurrent.futures import ThreadPoolExecutor
from unittest.mock import AsyncMock, patch

import pytest

from core import account_settings, accounts, linked_servers, radio_stations
from core.linked_servers import LinkedServer
from core.session import DEFAULT_SESSION_ID
from core.session import registry as session_registry
from core.store import installation
from media import JellyfinClient, PlexClient, ResolvedAccount, linked_bridge
from media.dispatch import subsonic_call

ALICE = ("jellyfin", "http://jf:8096", "alice")
BOB = ("jellyfin", "http://jf:8096", "bob")
OLD = [
    {"id": "1", "name": "KEXP", "streamUrl": "https://kexp", "homePageUrl": ""},
    {"id": "2", "name": "FM4", "streamUrl": "https://fm4", "homePageUrl": ""},
]


@pytest.fixture
def common():
    installation().update(lambda data: data.update(radio_stations=OLD), must_save=True)


def _names(account) -> list[str]:
    return [s["name"] for s in radio_stations.list_stations(account)]


def test_nothing_stored_is_an_empty_list():
    assert radio_stations.list_stations(ALICE) == []


def test_create_and_list_roundtrip():
    station = radio_stations.create(ALICE, "KEXP", "https://stream.kexp.org", "https://kexp.org")
    assert radio_stations.list_stations(ALICE) == [station]
    assert station == {
        "id": station["id"],
        "name": "KEXP",
        "streamUrl": "https://stream.kexp.org",
        "homePageUrl": "https://kexp.org",
    }
    assert radio_stations.create(ALICE, "B", "https://b")["id"] != station["id"]


def test_update_and_delete_only_touch_the_station_named(common):
    assert radio_stations.update(ALICE, "1", "New", "https://new", "https://home")
    assert radio_stations.list_stations(ALICE) == [
        {"id": "1", "name": "New", "streamUrl": "https://new", "homePageUrl": "https://home"},
        OLD[1],
    ]
    assert radio_stations.delete(ALICE, "1")
    assert radio_stations.list_stations(ALICE) == [OLD[1]]


def test_an_unknown_station_changes_nothing(common):
    assert not radio_stations.update(ALICE, "no", "X", "https://x")
    assert not radio_stations.delete(ALICE, "no")
    assert accounts.settings(*ALICE).read() == {}


# ── from one list for everybody to one each ─────────────────────────────────


def test_every_account_starts_with_the_common_list_and_goes_its_own_way(common):
    assert radio_stations.list_stations(ALICE) == OLD
    radio_stations.create(ALICE, "Mine", "https://mine")
    radio_stations.delete(BOB, "1")
    assert _names(ALICE) == ["KEXP", "FM4", "Mine"]
    assert _names(BOB) == ["FM4"]
    # The same name on another server is somebody else.
    assert radio_stations.list_stations(("plex", "plex://m1", "alice")) == OLD
    assert radio_stations.common_list() == OLD


def test_deleting_every_station_does_not_bring_the_common_ones_back(common):
    radio_stations.delete(ALICE, "1")
    radio_stations.delete(ALICE, "2")
    assert radio_stations.list_stations(ALICE) == []
    radio_stations.create(ALICE, "New", "https://new")
    assert _names(ALICE) == ["New"]


def test_changes_at_the_same_time_all_arrive(common):
    with ThreadPoolExecutor(8) as pool:
        list(pool.map(lambda n: radio_stations.create(ALICE, f"S{n}", f"https://{n}"), range(20)))
    assert sorted(_names(ALICE)) == sorted(["KEXP", "FM4", *(f"S{n}" for n in range(20))])


def test_stations_and_settings_leave_each_other_alone(common):
    account_settings.save(*ALICE, {"locale": "de"})
    radio_stations.delete(ALICE, "1")
    account_settings.save(*ALICE, {"locale": "fr"})
    assert _names(ALICE) == ["FM4"]
    # Not among the settings, which a paired desktop app would get.
    assert account_settings.load(*ALICE) == {"locale": "fr"}


def test_what_cannot_be_stored_is_not_taken_for_saved(common):
    with patch("core.store.Document.replace", side_effect=OSError("full")):
        with pytest.raises(OSError):
            radio_stations.create(ALICE, "New", "https://new")
    assert radio_stations.list_stations(ALICE) == OLD


def test_a_damaged_list_falls_back_to_the_common_one(common):
    accounts.settings(*ALICE).replace({"radio_stations": "broken"})
    assert radio_stations.list_stations(ALICE) == OLD


# ── whose list a request gets ───────────────────────────────────────────────


def _sign_in(client, resolved, **changes):
    body = {
        "url": "http://jf:8096",
        "credential": "tok",
        "server_type": "jellyfin",
        "user_id": "u1",
        **changes,
    }
    with patch("routes.devices.resolve_account", AsyncMock(return_value=resolved)):
        assert client.post("/config", json=body).status_code == 200


def _add(client, name):
    r = client.get(f"/rest/createInternetRadioStation.view?name={name}&streamUrl=https://x")
    assert r.json()["subsonic-response"]["status"] == "ok"


def _listed(client) -> list[str]:
    answer = client.get("/rest/getInternetRadioStations.view").json()["subsonic-response"]
    return [s["name"] for s in answer["internetRadioStations"]["internetRadioStation"]]


def test_two_accounts_signed_in_one_after_the_other(client, default_session, common):
    _sign_in(client, ResolvedAccount("alice", False, True), username="whatever")
    _add(client, "Mine")
    _sign_in(client, ResolvedAccount("bob", False, True))
    assert _listed(client) == ["KEXP", "FM4"]
    assert _names(ALICE) == ["KEXP", "FM4", "Mine"]


def test_a_plex_account_keeps_its_list_whichever_address_it_comes_by(
    client, default_session, common
):
    who = ResolvedAccount("carol", False, True, "plex://m1")
    with patch("routes.devices._resolve_plex_name", AsyncMock(return_value=who)):
        _sign_in(client, who, server_type="plex", url="http://plex:32400")
        _add(client, "Mine")
        _sign_in(client, who, server_type="plex", url="https://relay.example")
    assert _listed(client) == ["KEXP", "FM4", "Mine"]


@pytest.mark.parametrize("claimed", ["alice", ""])
def test_a_login_the_server_gives_no_name_for_has_a_list_too(
    client, default_session, common, claimed
):
    _sign_in(client, None, username=claimed)
    _add(client, "Mine")
    assert _listed(client) == ["KEXP", "FM4", "Mine"]
    assert _names(("jellyfin", "http://jf:8096", claimed)) == ["KEXP", "FM4", "Mine"]
    # Good for the stations only: linked servers stay with a confirmed name.
    media = session_registry._sessions[DEFAULT_SESSION_ID].media
    assert not getattr(media, "linked", {})


async def test_a_client_an_app_key_or_a_player_uses_gets_the_accounts(common):
    """Both hand their client to attach() (routes/device_link.py,
    routes/player_server.py)."""
    radio_stations.create(ALICE, "Mine", "https://mine")
    media = JellyfinClient("http://jf:8096", token="t", user_id="u")
    linked_servers.attach(media, ALICE)
    data = await subsonic_call(media, "getInternetRadioStations.view")
    assert len(data["internetRadioStations"]["internetRadioStation"]) == 3


@pytest.mark.parametrize(
    ("server", "account", "kind"),
    [
        ({"server_type": "jellyfin", "url": "http://jf:8096"}, ALICE, JellyfinClient),
        (
            {"server_type": "plex", "url": "http://plex:32400", "machine_identifier": "m1"},
            ("plex", "plex://m1", "alice"),
            PlexClient,
        ),
    ],
)
async def test_moving_in_reads_the_list_of_the_account_there(server, account, kind, common):
    """Not that of the account doing the moving (core/move_in.py)."""
    radio_stations.create(account, "Mine", "https://mine")
    linked = linked_servers.build(
        LinkedServer(key="k", name="Old", credential="t", username="alice", **server)
    )
    assert isinstance(linked, kind)
    data = await linked_bridge.ask(linked, "getInternetRadioStations", [])
    stations = data["internetRadioStations"]["internetRadioStation"]
    assert [s["name"] for s in stations] == ["KEXP", "FM4", "Mine"]


def test_the_file_says_whose_it_is(common):
    radio_stations.create(ALICE, "Mine", "https://mine")
    with open(accounts.settings(*ALICE).path) as f:
        assert json.load(f)["identity"] == accounts.identity(*ALICE)
