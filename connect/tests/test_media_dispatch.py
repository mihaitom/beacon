"""Tests for media/dispatch.py and the internal addresses in core/media_login.py."""

import asyncio
from unittest.mock import AsyncMock, MagicMock

import pytest

from core import login_addresses, media_login
from media import JellyfinClient, PlexClient, SubsonicClient, dispatch, jellyfin_bridge, plex_bridge


@pytest.mark.parametrize(
    ("media", "bridge"),
    [
        (SubsonicClient("http://nd"), None),
        (JellyfinClient("http://jf", token="t", user_id="u"), jellyfin_bridge),
        (PlexClient("http://plex", token="t"), plex_bridge),
    ],
)
def test_each_server_type_has_its_bridge(media, bridge):
    assert dispatch.bridge_for(media) is bridge


def test_a_server_type_without_an_entry_is_not_taken_for_subsonic(monkeypatch):
    monkeypatch.setattr(dispatch, "server_type_name", lambda _media: "new-type")
    with pytest.raises(KeyError):
        dispatch.bridge_for(SubsonicClient("http://nd"))


def test_a_call_goes_through_the_bridge(monkeypatch):
    call = AsyncMock(return_value={"song": {}})
    monkeypatch.setattr(jellyfin_bridge, "call", call)
    media = JellyfinClient("http://jf", token="t", user_id="u")
    assert asyncio.run(dispatch.subsonic_call(media, "getSong.view", id="1")) == {"song": {}}
    call.assert_awaited_once_with("getSong.view", {"id": "1"}, media)


def test_a_call_to_a_subsonic_server_goes_straight_to_it(monkeypatch):
    media = SubsonicClient("http://nd")
    get = MagicMock(return_value={"song": {}})
    monkeypatch.setattr(media, "_get", get)
    assert asyncio.run(dispatch.subsonic_call(media, "getSong.view", id="1")) == {"song": {}}
    get.assert_called_once_with("getSong.view", id="1")


@pytest.mark.parametrize("server_type", ["subsonic", "jellyfin"])
def test_the_internal_address_is_only_for_the_server_signed_in_to(monkeypatch, server_type):
    login_addresses.choose(server_type, "https://main.example", "alice", "http://inside")
    assert media_login.internal_url_for(server_type, "https://other.example", "alice") == ""
    other = media_login.build_client(server_type, "https://other.example", "login")
    assert other.internal_url == "https://other.example"

    # An app's key carries the login of a signed-in session.
    inside = media_login.internal_url_for(server_type, "https://main.example", "alice")
    login = {"server_type": server_type, "url": "https://main.example", "credential": "login"}
    assert media_login.client_for(login, inside).internal_url == "http://inside"
