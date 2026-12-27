"""Tests for core/apple_music.py and routes/apple_music.py - reading Apple's
chart feed, and its failures as status codes."""

from unittest.mock import AsyncMock, patch

import httpx
import pytest

from core import apple_music


def _answer(payload: object, status: int = 200):
    request = httpx.Request("GET", apple_music._BASE_URL)
    return patch.object(
        apple_music._client,
        "get",
        AsyncMock(return_value=httpx.Response(status, json=payload, request=request)),
    )


def _feed(*songs: object) -> dict:
    return {"feed": {"results": list(songs)}}


def test_the_chart_of_the_country_comes_in_order(client):
    songs = [{"name": f"Song {n}", "artistName": "Sia", "artworkUrl100": "x"} for n in range(5)]
    with _answer(_feed(*songs)) as get:
        resp = client.get("/apple-music/songs", params={"country": "DE", "limit": 3})
    assert resp.status_code == 200
    assert [t["title"] for t in resp.json()["tracks"]] == ["Song 0", "Song 1", "Song 2"]
    assert resp.json()["tracks"][0]["artist"] == "Sia"
    assert "/de/music/most-played/" in get.await_args.args[0]


async def test_an_entry_without_a_name_or_artist_is_left_out():
    with _answer(_feed({"name": "Snowman"}, {"artistName": "Sia"}, None)):
        assert await apple_music.get_chart("de", 10) == []


@pytest.mark.parametrize("country", ["", "d", "deu", "..", "d/"])
def test_only_two_letters_reach_apples_address(client, country):
    with _answer(_feed()) as get:
        resp = client.get("/apple-music/songs", params={"country": country})
    assert resp.status_code == 422
    get.assert_not_awaited()


@pytest.mark.parametrize(
    ("payload", "status"), [({}, 500), ({}, 200), ([], 200), ({"feed": {"results": None}}, 200)]
)
def test_an_answer_without_a_chart_is_a_502(client, payload, status):
    with _answer(payload, status):
        assert client.get("/apple-music/songs", params={"country": "de"}).status_code == 502


def test_apple_out_of_reach_is_a_502(client):
    with patch.object(apple_music._client, "get", AsyncMock(side_effect=httpx.ConnectError("x"))):
        assert client.get("/apple-music/songs", params={"country": "de"}).status_code == 502
